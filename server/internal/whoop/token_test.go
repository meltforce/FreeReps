package whoop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/claude/freereps/internal/storage"
)

type fakeStore struct {
	mu  sync.Mutex
	tok *storage.WhoopToken

	connected int // calls of ConnectWhoop
}

func (f *fakeStore) GetWhoopToken(context.Context, int) (*storage.WhoopToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tok == nil {
		return nil, nil
	}
	c := *f.tok
	return &c, nil
}

func (f *fakeStore) UpdateWhoopToken(_ context.Context, t storage.WhoopToken) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tok.AccessToken, f.tok.RefreshToken, f.tok.ExpiresAt = t.AccessToken, t.RefreshToken, t.ExpiresAt
	return nil
}

func (f *fakeStore) ConnectWhoop(ctx context.Context, t storage.WhoopToken) error {
	f.connected++
	return f.UpdateWhoopToken(ctx, t)
}

func (f *fakeStore) DeleteWhoopToken(context.Context, int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tok = nil
	return nil
}

// fakeWhoop answers like the token endpoint: each refresh token works once.
func fakeWhoop(t *testing.T, store *fakeStore) (*TokenManager, *[]string) {
	t.Helper()
	var mu sync.Mutex
	n, valid, revoked := 1, "r1", []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodDelete {
			revoked = append(revoked, r.URL.Path+" "+r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = r.ParseForm()
		if r.FormValue("client_id") != "cid" || r.FormValue("client_secret") != "sec" {
			t.Errorf("credentials missing: %v", r.Form)
		}
		switch r.FormValue("grant_type") {
		case "refresh_token":
			if r.FormValue("refresh_token") != valid || r.FormValue("scope") != "offline" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, `{"error":"invalid_grant","error_description":"private"}`)
				return
			}
		case "authorization_code":
			if r.FormValue("code") != "code" || r.FormValue("redirect_uri") != "https://h/whoop/callback" {
				t.Errorf("exchange form: %v", r.Form)
			}
		}
		n++
		valid = fmt.Sprintf("r%d", n)
		_, _ = fmt.Fprintf(w, `{"access_token":"a%d","refresh_token":"%s","expires_in":3600,"token_type":"bearer"}`, n, valid)
	}))
	t.Cleanup(srv.Close)
	return &TokenManager{store: store, client: &Client{httpClient: srv.Client(), baseURL: srv.URL, wait: sleepCtx},
		httpClient: srv.Client(), authorizeURL: "https://whoop.example/auth", tokenURL: srv.URL}, &revoked
}

func expired() *fakeStore {
	return &fakeStore{tok: &storage.WhoopToken{UserID: 1, ClientID: "cid", ClientSecret: "sec", AccessToken: "a1", RefreshToken: "r1"}}
}

// TestConcurrentRefresh catches a manual sync refreshing next to the scheduled
// one: WHOOP rejects the second refresh, and that sync fails.
func TestConcurrentRefresh(t *testing.T) {
	store := expired()
	tm, _ := fakeWhoop(t, store)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if tok, err := tm.GetValidToken(context.Background(), 1); err != nil || tok != "a2" {
				t.Errorf("token %q, error %v; want a2 from a single refresh", tok, err)
			}
		})
	}
	wg.Wait()
	if store.tok.RefreshToken != "r2" {
		t.Errorf("stored refresh token %q, want r2", store.tok.RefreshToken)
	}
}

// TestRejectedRefresh catches the response text reaching the import log, and
// the error losing the code that tells a dead token from an outage.
func TestRejectedRefresh(t *testing.T) {
	store := expired()
	store.tok.RefreshToken = "stale"
	tm, _ := fakeWhoop(t, store)
	_, err := tm.GetValidToken(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), "private") {
		t.Errorf("error = %v, want invalid_grant without the description", err)
	}
}

// TestUnknownErrorCode catches free text in the error field reaching the import
// log, which users paste into public issues.
func TestUnknownErrorCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":"private text"}`)
	}))
	t.Cleanup(srv.Close)
	tm := &TokenManager{store: expired(), httpClient: srv.Client(), tokenURL: srv.URL}
	_, err := tm.GetValidToken(context.Background(), 1)
	if err == nil || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "private") {
		t.Errorf("error = %v, want the status alone", err)
	}
}

// TestAuthorizeAndExchange catches a new authorization stored like a refresh,
// which would skip the history of another WHOOP account. It also catches a consent request without the offline scope,
// after which WHOOP sends no refresh token and the sync ends after an hour.
func TestAuthorizeAndExchange(t *testing.T) {
	store := &fakeStore{tok: &storage.WhoopToken{UserID: 1, ClientID: "cid", ClientSecret: "sec"}}
	tm, _ := fakeWhoop(t, store)
	const redirect = "https://h/whoop/callback"
	raw, err := tm.AuthorizeURL(context.Background(), 1, redirect, "12345678")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if q.Get("scope") != "offline read:sleep" || q.Get("redirect_uri") != redirect || q.Get("state") != "12345678" {
		t.Errorf("authorize query: %v", q)
	}
	if err := tm.ExchangeCode(context.Background(), "code", redirect, 1); err != nil {
		t.Fatal(err)
	}
	if store.connected != 1 || store.tok.AccessToken != "a2" || time.Until(store.tok.ExpiresAt) < 50*time.Minute {
		t.Errorf("stored %+v", store.tok)
	}
}

// TestDisconnect catches a connection that stays authorized at WHOOP, and a
// dead token that keeps the user from disconnecting.
func TestDisconnect(t *testing.T) {
	store := expired()
	tm, revoked := fakeWhoop(t, store)
	if revokeErr, err := tm.Disconnect(context.Background(), 1); revokeErr != nil || err != nil {
		t.Fatalf("revoke error %v, error %v", revokeErr, err)
	}
	if len(*revoked) != 1 || (*revoked)[0] != "/v2/user/access Bearer a2" || store.tok != nil {
		t.Errorf("revoked %v, stored %v", *revoked, store.tok)
	}

	store = expired()
	store.tok.RefreshToken = "stale"
	tm, _ = fakeWhoop(t, store)
	if revokeErr, err := tm.Disconnect(context.Background(), 1); revokeErr == nil || err != nil {
		t.Errorf("revoke error %v, error %v; want the first only", revokeErr, err)
	}
	if store.tok != nil {
		t.Error("credentials still stored")
	}
}
