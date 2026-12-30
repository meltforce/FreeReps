package garmin

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func jwt(expires time.Time, n int64) string {
	claims := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d,"n":%d}`, expires.Unix(), n))
	return "h." + claims + ".s"
}

// tokenHandler issues a new token per call and counts the calls.
func tokenHandler(t *testing.T, mux *http.ServeMux, expires time.Duration) *atomic.Int64 {
	t.Helper()
	var issued atomic.Int64
	mux.HandleFunc("POST "+tokenPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "ApiKey good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprintln(w, jwt(time.Now().Add(expires), issued.Add(1)))
	})
	return &issued
}

func testServer(t *testing.T) (*http.ServeMux, *Client) {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return mux, newTestClient(srv.URL)
}

// TestListRunsPagesToTheEnd catches a list cut off at a short page, and a filter
// that is not sent: without activityType every ride would be downloaded.
func TestListRunsPagesToTheEnd(t *testing.T) {
	mux, c := testServer(t)
	issued := tokenHandler(t, mux, 24*time.Hour)
	mux.HandleFunc("GET /activitylist-service/activities/search/activities", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("activityType") != "running" || q.Get("startDate") != "2026-12-01" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		start, _ := strconv.Atoi(q.Get("start"))
		var items []string
		for i := start; i < min(start+15, 40); i++ { // the server caps the page below the limit
			items = append(items, fmt.Sprintf(`{"activityId":%d,"activityName":"x"}`, 1000-i))
		}
		_, _ = fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
	})
	ids, err := c.ListRuns(context.Background(), "good", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 40 || ids[0] != 1000 || ids[39] != 961 {
		t.Errorf("%d ids", len(ids))
	}
	if issued.Load() != 1 {
		t.Errorf("%d tokens issued, want one for the whole walk", issued.Load())
	}
}

// TestListRunsStopsOnRepeatedPages catches an endless walk when the server
// ignores the offset.
func TestListRunsStopsOnRepeatedPages(t *testing.T) {
	mux, c := testServer(t)
	tokenHandler(t, mux, 24*time.Hour)
	mux.HandleFunc("GET /activitylist-service/activities/search/activities", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[{"activityId":1}]`)
	})
	if _, err := c.ListRuns(context.Background(), "good", time.Time{}); err == nil {
		t.Error("no error for a list that never ends")
	}
}

// TestTokenRenewal catches a revoked or nearly expired token that keeps being
// used, and a loop of renewals when Garmin refuses every token.
func TestTokenRenewal(t *testing.T) {
	mux, c := testServer(t)
	issued := tokenHandler(t, mux, 24*time.Hour)
	var refuse atomic.Int64
	refuse.Store(1)
	mux.HandleFunc("GET /x", func(w http.ResponseWriter, _ *http.Request) {
		if refuse.Add(-1) >= 0 {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); err != nil {
		t.Errorf("after one refused token: %v", err)
	}
	if issued.Load() != 2 {
		t.Errorf("%d tokens issued, want 2", issued.Load())
	}
	refuse.Store(100)
	if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); !errors.Is(err, ErrKeyRejected) {
		t.Errorf("error %v, want ErrKeyRejected", err)
	}
	if issued.Load() != 3 {
		t.Errorf("%d tokens issued, want 3", issued.Load())
	}

	mux, c = testServer(t)
	issued = tokenHandler(t, mux, time.Minute)
	mux.HandleFunc("GET /x", func(http.ResponseWriter, *http.Request) {})
	for range 2 {
		if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); err != nil {
			t.Fatal(err)
		}
	}
	if issued.Load() != 2 {
		t.Errorf("%d tokens issued, want a new one inside the expiry margin", issued.Load())
	}
}

// TestRejectedKeyDoesNotLeak catches a key or token quoted in an error, which
// would reach the import log and the server log.
func TestRejectedKeyDoesNotLeak(t *testing.T) {
	mux, c := testServer(t)
	tokenHandler(t, mux, time.Hour)
	err := c.VerifyKey(context.Background(), "secret-key")
	if !errors.Is(err, ErrKeyRejected) || strings.Contains(err.Error(), "secret-key") {
		t.Errorf("error %v", err)
	}
}

// TestErrorsDoNotQuoteTheResponse catches a key or token that Garmin echoes in an
// error body and that reaches a log with the error.
func TestErrorsDoNotQuoteTheResponse(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusInternalServerError} {
		mux, c := testServer(t)
		echo := func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, "bad request: %s", r.Header.Get("Authorization"))
		}
		mux.HandleFunc("POST "+tokenPath, echo)
		if err := c.VerifyKey(context.Background(), "secret-key"); err == nil || strings.Contains(err.Error(), "secret-key") {
			t.Errorf("token endpoint, status %d: error %v", status, err)
		}

		mux, c = testServer(t)
		tokenHandler(t, mux, time.Hour)
		mux.HandleFunc("GET /x", echo)
		if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); err == nil || strings.Contains(err.Error(), "Bearer") {
			t.Errorf("data endpoint, status %d: error %v", status, err)
		}
	}
}

// TestRateLimitIsWaitedOut catches a 429 treated as a defect of the activity, and
// retries without an end.
func TestRateLimitIsWaitedOut(t *testing.T) {
	mux, c := testServer(t)
	tokenHandler(t, mux, time.Hour)
	var calls, limited atomic.Int64
	limited.Store(2)
	mux.HandleFunc("GET /x", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if limited.Add(-1) >= 0 {
			w.WriteHeader(http.StatusTooManyRequests)
		}
	})
	if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); err != nil || calls.Load() != 3 {
		t.Errorf("error %v after %d calls, want success on the third", err, calls.Load())
	}
	limited.Store(100)
	calls.Store(0)
	if _, err := c.get(context.Background(), "/x", "good", nil, "*/*"); !errors.Is(err, ErrRateLimited) || calls.Load() != rateLimitTries {
		t.Errorf("error %v after %d calls, want ErrRateLimited after %d", err, calls.Load(), rateLimitTries)
	}
}

// TestPacing catches requests sent faster than one per slot.
func TestPacing(t *testing.T) {
	_, c := testServer(t)
	c.spacing = 30 * time.Millisecond
	began := time.Now()
	for range 4 {
		if err := c.pace(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(began); d < 90*time.Millisecond {
		t.Errorf("four requests in %s, want at least 90ms", d)
	}
}

// TestExtractFIT catches an activity without a FIT file, such as an uploaded GPX,
// counted as a failure and retried.
func TestExtractFIT(t *testing.T) {
	if data, err := extractFIT(zipped(t, "123_ACTIVITY.FIT", []byte("fit"))); err != nil || string(data) != "fit" {
		t.Errorf("data %q error %v", data, err)
	}
	if _, err := extractFIT(zipped(t, "123.gpx", []byte("<gpx/>"))); !errors.Is(err, ErrNoFIT) {
		t.Errorf("gpx: error %v, want ErrNoFIT", err)
	}
	var fileErr *fileError
	if _, err := extractFIT([]byte("<html>")); !errors.As(err, &fileErr) {
		t.Errorf("html: error %v, want a file error", err)
	}
}
