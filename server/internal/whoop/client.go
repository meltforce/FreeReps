// Package whoop reads the hours per sleep stage from the WHOOP API. WHOOP
// writes sleep into Apple Health without stages, so they arrive no other way.
package whoop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	defaultBaseURL = "https://api.prod.whoop.com/developer"

	// pageSize is the largest page the API serves.
	pageSize = 25

	// maxPages stops a pagination that never ends: 25,000 sleeps.
	maxPages = 1000

	// maxThrottled is how often one request is repeated after a 429. The
	// limit is 100 requests a minute, which the first sync of a long history
	// can reach.
	maxThrottled = 3
)

// APIError is a request WHOOP refused. It carries no response body: the
// message ends up in import logs, which users paste into public issues.
type APIError struct {
	Op     string
	Status int
	Code   string // OAuth error code such as invalid_grant, if any
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("whoop %s returned status %d (%s)", e.Op, e.Status, e.Code)
	}
	return fmt.Sprintf("whoop %s returned status %d", e.Op, e.Status)
}

// Client wraps the WHOOP API.
type Client struct {
	httpClient *http.Client
	baseURL    string
	// wait is replaced in tests.
	wait func(ctx context.Context, d time.Duration) error
}

// NewClient creates a WHOOP API client.
func NewClient() *Client {
	return &Client{httpClient: &http.Client{Timeout: 30 * time.Second}, baseURL: defaultBaseURL, wait: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// GetSleeps returns every sleep that started at or after from, naps included,
// newest first. A zero from returns the whole history.
func (c *Client) GetSleeps(ctx context.Context, token string, from time.Time) ([]Sleep, error) {
	params := url.Values{"limit": {strconv.Itoa(pageSize)}}
	if !from.IsZero() {
		params.Set("start", from.UTC().Format(time.RFC3339))
	}

	var sleeps []Sleep
	for range maxPages {
		body, err := c.do(ctx, http.MethodGet, "/v2/activity/sleep?"+params.Encode(), token)
		if err != nil {
			return nil, err
		}
		var page sleepPage
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("decoding whoop sleeps: %w", err)
		}
		// null, {} and other shapes decode without an error and would end the
		// history here, for good once the sync counts as complete.
		if page.Records == nil {
			return nil, fmt.Errorf("whoop sleeps response has no records")
		}
		// A sleep without times would be dated in year 1, and removeMoved takes
		// the oldest date as the start of the range it cleans up.
		for _, s := range page.Records {
			if s.Start.IsZero() || s.End.Before(s.Start) {
				return nil, fmt.Errorf("whoop sleeps response has a sleep without a valid time range")
			}
		}
		sleeps = append(sleeps, page.Records...)
		if page.NextToken == "" {
			return sleeps, nil
		}
		params.Set("nextToken", page.NextToken)
	}
	return nil, fmt.Errorf("whoop sleep pagination exceeded %d pages", maxPages)
}

// RevokeAccess withdraws the access the user granted the app.
func (c *Client) RevokeAccess(ctx context.Context, token string) error {
	_, err := c.do(ctx, http.MethodDelete, "/v2/user/access", token)
	return err
}

func (c *Client) do(ctx context.Context, method, path, token string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		body, retryAfter, err := c.once(ctx, method, path, token)
		if err == nil || retryAfter == 0 || attempt == maxThrottled {
			return body, err
		}
		if err := c.wait(ctx, retryAfter); err != nil {
			return nil, err
		}
	}
}

// once sends one request. retryAfter is set only for a 429.
func (c *Client) once(ctx context.Context, method, path, token string) (body []byte, retryAfter time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("creating whoop request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("executing whoop request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, fmt.Errorf("reading whoop response: %w", err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter = throttleDelay(resp.Header.Get("X-RateLimit-Reset"))
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, retryAfter, &APIError{Op: method + " " + req.URL.Path, Status: resp.StatusCode}
	}
	return body, 0, nil
}

// throttleDelay reads X-RateLimit-Reset, the seconds until the limit resets. It
// is capped at a minute: the daily limit resets hours later, and the next sync
// covers that case.
func throttleDelay(reset string) time.Duration {
	secs, err := strconv.Atoi(reset)
	if err != nil || secs < 1 || secs > 60 {
		secs = 60
	}
	return time.Duration(secs) * time.Second
}
