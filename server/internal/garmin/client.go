// Package garmin syncs runs from Garmin Connect over the Personal API: the
// activity list names the runs, the original FIT file of each carries the data.
package garmin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBaseURL = "https://personal.connectapi.garmin.com"
	tokenPath      = "/personalapitoken-service/personal-api/personal-api-key/token"

	// requestSpacing paces every request of the process. Garmin limits requests
	// without publishing a figure.
	requestSpacing = time.Second

	// tokenMargin renews a token ahead of its expiry, so that none runs out
	// between the check and the request.
	tokenMargin = 5 * time.Minute

	// A 429 is waited out rateLimitTries times; then the cycle ends and the next
	// one resumes.
	rateLimitTries = 3
	rateLimitWait  = time.Minute
	maxRetryAfter  = 15 * time.Minute

	// Responses are held in memory on a host with 2 GB. A FIT file of a run is
	// well below one megabyte per hour.
	maxResponseSize = 32 << 20
	maxFITSize      = 32 << 20

	// pageSize is the default of Garmin's own client; the maximum is undocumented.
	pageSize = 20
)

// APIError is a response from the Personal API outside 2xx. It leaves the body
// out: errors reach the server log and the import log, and a body may echo the
// key or the token of the request.
type APIError struct {
	Path       string
	StatusCode int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("garmin API %s returned %d", e.Path, e.StatusCode)
}

var (
	// ErrKeyRejected means the token endpoint refused the key, or a token issued
	// a moment ago is refused.
	ErrKeyRejected = errors.New("garmin rejected the API key")
	// ErrRateLimited means Garmin kept answering 429.
	ErrRateLimited = errors.New("garmin rate limit reached")
	// ErrNoFIT means the activity's original file is not a FIT file.
	ErrNoFIT = errors.New("the original file is not a FIT file")
)

type token struct {
	value   string
	expires time.Time
}

// Client reads the Personal API. Tokens are held in memory, one per key.
type Client struct {
	httpClient *http.Client
	baseURL    string
	spacing    time.Duration
	retryWait  time.Duration

	mu     sync.Mutex // guards the fields below
	next   time.Time
	tokens map[string]token
}

// NewClient creates a client against the production API.
func NewClient() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: time.Minute},
		baseURL:    defaultBaseURL,
		spacing:    requestSpacing,
		retryWait:  rateLimitWait,
		tokens:     map[string]token{},
	}
}

// newTestClient points the client at a test server and drops the pacing.
func newTestClient(baseURL string) *Client {
	c := NewClient()
	c.baseURL, c.spacing, c.retryWait = baseURL, 0, time.Millisecond
	return c
}

// VerifyKey exchanges the key for a token.
func (c *Client) VerifyKey(ctx context.Context, apiKey string) error {
	_, err := c.token(ctx, apiKey, true)
	return err
}

// ListRuns returns the ids of all runs since a day, newest first; a zero since
// lists the whole history.
//
// It pages until an empty page. A short page does not end the list, because the
// server may cap the page size below what was asked for.
func (c *Client) ListRuns(ctx context.Context, apiKey string, since time.Time) ([]int64, error) {
	const path = "/activitylist-service/activities/search/activities"
	var ids []int64
	seen := map[int64]bool{}
	for start := 0; ; {
		params := url.Values{}
		params.Set("start", strconv.Itoa(start))
		params.Set("limit", strconv.Itoa(pageSize))
		params.Set("activityType", "running")
		if !since.IsZero() {
			params.Set("startDate", since.Format(time.DateOnly))
		}
		body, err := c.get(ctx, path, apiKey, params, "application/json")
		if err != nil {
			return nil, err
		}
		var page []struct {
			ActivityID int64 `json:"activityId"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("decoding the activity list: %w", err)
		}
		// Only [] ends the list. Taking null or an empty body for the end would
		// complete the import with part of the history.
		if page == nil {
			return nil, errors.New("decoding the activity list: null instead of a list")
		}
		if len(page) == 0 {
			return ids, nil
		}
		fresh := false
		for _, a := range page {
			if a.ActivityID <= 0 {
				return nil, errors.New("decoding the activity list: entry without activityId")
			}
			if !seen[a.ActivityID] {
				seen[a.ActivityID] = true
				fresh = true
				ids = append(ids, a.ActivityID)
			}
		}
		if !fresh {
			// The server ignores the offset; paging on would never end.
			return nil, fmt.Errorf("the activity list repeats at offset %d", start)
		}
		start += len(page)
	}
}

// DownloadFIT returns the original FIT file of an activity, which Garmin sends
// inside a ZIP archive.
func (c *Client) DownloadFIT(ctx context.Context, apiKey string, activityID int64) ([]byte, error) {
	path := "/download-service/files/activity/" + strconv.FormatInt(activityID, 10)
	body, err := c.get(ctx, path, apiKey, nil, "application/zip, application/x-zip-compressed, application/octet-stream")
	if err != nil {
		return nil, err
	}
	return extractFIT(body)
}

func extractFIT(archive []byte) ([]byte, error) {
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, &fileError{fmt.Errorf("opening the archive: %w", err)}
	}
	for _, f := range r.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".fit") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, &fileError{fmt.Errorf("opening the FIT file: %w", err)}
		}
		// The declared size is not trusted; the limit applies to what comes out.
		data, err := io.ReadAll(io.LimitReader(rc, maxFITSize+1))
		_ = rc.Close()
		if err != nil {
			return nil, &fileError{fmt.Errorf("extracting the FIT file: %w", err)}
		}
		if len(data) > maxFITSize {
			return nil, &fileError{fmt.Errorf("the FIT file exceeds %d bytes", maxFITSize)}
		}
		return data, nil
	}
	return nil, ErrNoFIT
}

// fileError is a defect of one activity's file, as opposed to one of the
// connection.
type fileError struct{ err error }

func (e *fileError) Error() string { return e.err.Error() }
func (e *fileError) Unwrap() error { return e.err }

func (c *Client) get(ctx context.Context, path, apiKey string, params url.Values, accept string) ([]byte, error) {
	for renewed := false; ; renewed = true {
		tok, err := c.token(ctx, apiKey, renewed)
		if err != nil {
			return nil, err
		}
		body, err := c.do(ctx, http.MethodGet, path, params, "Bearer "+tok, accept)
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized {
			if !renewed {
				continue
			}
			return nil, fmt.Errorf("%w: a new token was refused", ErrKeyRejected)
		}
		return body, err
	}
}

func (c *Client) token(ctx context.Context, apiKey string, renew bool) (string, error) {
	c.mu.Lock()
	tok := c.tokens[apiKey]
	c.mu.Unlock()
	if !renew && time.Until(tok.expires) > tokenMargin {
		return tok.value, nil
	}

	body, err := c.do(ctx, http.MethodPost, tokenPath, nil, "ApiKey "+apiKey, "*/*")
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
			return "", fmt.Errorf("%w (status %d)", ErrKeyRejected, apiErr.StatusCode)
		}
		return "", err
	}
	value := strings.TrimSpace(string(body))
	expires, err := jwtExpiry(value)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.tokens[apiKey] = token{value: value, expires: expires}
	c.mu.Unlock()
	return value, nil
}

// jwtExpiry reads the exp claim. The endpoint answers with the bare token, so
// this is the only place its lifetime is stated. The error never quotes the token.
func jwtExpiry(tok string) (time.Time, error) {
	bad := errors.New("the garmin token endpoint did not return a token with an expiry")
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return time.Time{}, bad
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, bad
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Exp <= 0 {
		return time.Time{}, bad
	}
	return time.Unix(int64(claims.Exp), 0), nil
}

// do sends one request and waits out rate limits.
func (c *Client) do(ctx context.Context, method, path string, params url.Values, authorization, accept string) ([]byte, error) {
	for try := 1; ; try++ {
		body, retryAfter, err := c.send(ctx, method, path, params, authorization, accept)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
			return body, err
		}
		if try == rateLimitTries {
			return nil, ErrRateLimited
		}
		if retryAfter <= 0 {
			retryAfter = c.retryWait
		}
		if err := sleep(ctx, min(retryAfter, maxRetryAfter)); err != nil {
			return nil, err
		}
	}
}

func (c *Client) send(ctx context.Context, method, path string, params url.Values, authorization, accept string) ([]byte, time.Duration, error) {
	if err := c.pace(ctx); err != nil {
		return nil, 0, err
	}
	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Accept", accept)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("requesting %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, parseRetryAfter(resp.Header.Get("Retry-After")),
			&APIError{Path: path, StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, 0, fmt.Errorf("reading response from %s: %w", path, err)
	}
	if len(body) > maxResponseSize {
		return nil, 0, &fileError{fmt.Errorf("response from %s exceeds %d bytes", path, maxResponseSize)}
	}
	return body, 0, nil
}

// pace reserves the next free slot and waits for it.
func (c *Client) pace(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	slot := c.next
	if slot.Before(now) {
		slot = now
	}
	c.next = slot.Add(c.spacing)
	c.mu.Unlock()
	return sleep(ctx, slot.Sub(now))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// parseRetryAfter reads both forms of the header; 0 when it is absent or invalid.
func parseRetryAfter(v string) time.Duration {
	if s, err := strconv.Atoi(v); err == nil && s > 0 {
		return min(time.Duration(s), maxRetryAfter/time.Second) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}
