package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

const (
	whoopStateCookieName = "whoop_state"
	whoopCallbackPath    = "/whoop/callback"
)

// handleWhoopStatus returns the WHOOP connection status for the current user.
func (s *Server) handleWhoopStatus(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	token, err := s.db.GetWhoopToken(r.Context(), uid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if token == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"configured": false,
			"connected":  false,
			// Reported even with nothing configured: this is the value the
			// provider needs registered before the first authorization, and
			// guessing it is what the setup step gets wrong.
			"redirect_uri": s.callbackURL(r, whoopCallbackPath),
		})
		return
	}

	connected := token.AccessToken != ""

	result := map[string]any{
		"configured":   true,
		"connected":    connected,
		"redirect_uri": s.callbackURL(r, whoopCallbackPath),
		"client_id":    token.ClientID,
	}

	if connected {
		result["expires_at"] = token.ExpiresAt.Format(time.RFC3339)
		if token.LastSync != nil {
			result["last_sync"] = token.LastSync.UTC().Format(time.RFC3339)
		}
	}

	writeJSON(w, http.StatusOK, result)
}

// handleWhoopCredentials saves the user's WHOOP app credentials.
func (s *Server) handleWhoopCredentials(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	var body struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if body.ClientID == "" || body.ClientSecret == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "client_id and client_secret are required"})
		return
	}

	if err := s.db.UpsertWhoopCredentials(r.Context(), uid, body.ClientID, body.ClientSecret); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

// newWhoopState returns a CSRF token of eight characters, the length WHOOP
// requires. crypto/rand.Read never returns an error.
func newWhoopState() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// handleWhoopAuthorize returns the OAuth2 authorization URL for the user to visit.
func (s *Server) handleWhoopAuthorize(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	state := newWhoopState()

	http.SetCookie(w, &http.Cookie{
		Name:     whoopStateCookieName,
		Value:    state,
		Path:     "/",
		MaxAge:   600, // 10 minutes
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	authorizeURL, err := s.whoopTokenMgr.AuthorizeURL(r.Context(), uid, s.callbackURL(r, whoopCallbackPath), state)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorize_url": authorizeURL})
}

// handleWhoopCallback handles the OAuth2 redirect after user authorization.
func (s *Server) handleWhoopCallback(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	// Verify CSRF state.
	cookie, err := r.Cookie(whoopStateCookieName)
	if err != nil || cookie.Value == "" {
		http.Error(w, "missing state cookie", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("state") != cookie.Value {
		http.Error(w, "state mismatch", http.StatusBadRequest)
		return
	}

	// Clear the state cookie.
	http.SetCookie(w, &http.Cookie{
		Name:   whoopStateCookieName,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})

	// Check for error from Whoop.
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		http.Redirect(w, r, "/settings?tab=whoop&error="+url.QueryEscape(errParam), http.StatusFound)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing authorization code", http.StatusBadRequest)
		return
	}

	if err := s.whoopTokenMgr.ExchangeCode(r.Context(), code, s.callbackURL(r, whoopCallbackPath), uid); err != nil {
		s.log.Error("whoop code exchange failed", "error", err)
		http.Redirect(w, r, "/settings?tab=whoop&error=exchange_failed", http.StatusFound)
		return
	}

	http.Redirect(w, r, "/settings?tab=whoop", http.StatusFound)
}

// handleWhoopSync triggers an immediate sync for the current user.
func (s *Server) handleWhoopSync(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	go s.whoopSyncer.SyncUser(context.Background(), uid)

	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sync_started"})
}

// handleWhoopDisconnect revokes the access and removes the credentials.
func (s *Server) handleWhoopDisconnect(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}

	revokeErr, err := s.whoopTokenMgr.Disconnect(r.Context(), uid)
	if revokeErr != nil {
		s.log.Warn("revoking whoop access failed", "user_id", uid, "error", revokeErr)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "disconnected"})
}
