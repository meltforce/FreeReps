package whoop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{httpClient: srv.Client(), baseURL: srv.URL, wait: func(context.Context, time.Duration) error { return nil }}
}

// TestGetSleepsFollowsPages catches a sync that stops after the first 25
// sleeps, or that drops the start of the range on the second page and reads
// the whole history every half hour.
func TestGetSleepsFollowsPages(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if r.URL.Path != "/v2/activity/sleep" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("request %s with %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		if q.Get("start") != "2026-03-01T00:00:00Z" || q.Get("limit") != "25" {
			t.Errorf("call %d: query %v", calls, q)
		}
		if calls == 1 {
			_, _ = fmt.Fprint(w, `{"records":[{"start":"2026-03-01T22:00:00Z","end":"2026-03-02T06:00:00Z","score_state":"SCORED"}],"next_token":"n2"}`)
			return
		}
		if q.Get("nextToken") != "n2" {
			t.Errorf("nextToken = %q, want n2", q.Get("nextToken"))
		}
		_, _ = fmt.Fprint(w, `{"records":[{"start":"2026-03-01T22:00:00Z","end":"2026-03-02T06:00:00Z","score_state":"SCORED"}],"next_token":""}`)
	})
	got, err := c.GetSleeps(context.Background(), "tok", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || calls != 2 {
		t.Errorf("%d sleeps in %d calls, want 2 in 2", len(got), calls)
	}
}

// TestGetSleepsRefusesAMalformedPage catches a malformed second page being
// read as the end: the sync would count as complete and never fetch the older
// nights. A sleep without times would also date the cleanup of moved nights in
// year 1 and delete all of them.
func TestGetSleepsRefusesAMalformedPage(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `{"records":null}`, `{"records":[{}]}`,
		`{"records":[{"start":"2026-03-01T22:00:00Z"}]}`, `{"records":[{"end":"2026-03-02T06:00:00Z"}]}`,
		`{"records":[{"start":"2026-03-02T06:00:00Z","end":"2026-03-01T22:00:00Z"}]}`} {
		calls := 0
		c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			if calls++; calls == 1 {
				_, _ = fmt.Fprint(w, `{"records":[{"start":"2026-03-01T22:00:00Z","end":"2026-03-02T06:00:00Z","score_state":"SCORED"}],"next_token":"n2"}`)
				return
			}
			_, _ = fmt.Fprint(w, body)
		})
		if got, err := c.GetSleeps(context.Background(), "tok", time.Time{}); err == nil {
			t.Errorf("%s: %d sleeps and no error", body, len(got))
		}
	}
}

// TestGetSleepsWithoutStart catches a first sync that asks for a range instead
// of the whole history.
func TestGetSleepsWithoutStart(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("start") {
			t.Errorf("start sent: %v", r.URL.Query())
		}
		_, _ = fmt.Fprint(w, `{"records":[]}`)
	})
	if _, err := c.GetSleeps(context.Background(), "tok", time.Time{}); err != nil {
		t.Fatal(err)
	}
}

// TestThrottledRequestIsRepeated catches a first sync of a long history that
// fails at the rate limit every time and so never completes.
func TestThrottledRequestIsRepeated(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("X-RateLimit-Reset", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = fmt.Fprint(w, `{"records":[]}`)
	})
	var waited time.Duration
	c.wait = func(_ context.Context, d time.Duration) error { waited = d; return nil }
	if _, err := c.GetSleeps(context.Background(), "tok", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || waited != 7*time.Second {
		t.Errorf("%d calls after waiting %s, want 2 after 7s", calls, waited)
	}
}

// TestErrorsCarryNoResponseBody catches health data or tokens reaching the
// import log, which users paste into public issues.
func TestErrorsCarryNoResponseBody(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"detail":"private"}`)
	})
	_, err := c.GetSleeps(context.Background(), "tok", time.Time{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
		t.Fatalf("error = %v, want an APIError with status 401", err)
	}
	if strings.Contains(err.Error(), "private") {
		t.Errorf("error carries the response body: %v", err)
	}
}
