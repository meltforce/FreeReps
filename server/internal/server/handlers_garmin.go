package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/claude/freereps/internal/garmin"
)

// garminMaxKeyLifetime is the longest expiry Garmin offers, one year, with a day
// for the time zone of the browser.
const garminMaxKeyLifetime = 367 * 24 * time.Hour

// handleGarminStatus reports whether a key is stored and how far the import is.
// The key itself is never returned.
func (s *Server) handleGarminStatus(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	creds, err := s.db.GetGarminCredentials(r.Context(), uid)
	if err != nil {
		s.log.Error("getting garmin credentials", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read credentials"})
		return
	}

	resp := map[string]any{"configured": creds != nil}
	if creds != nil {
		resp["key_expires_on"] = creds.KeyExpiresOn.Format(time.DateOnly)
		resp["running"] = s.garminSyncer != nil && s.garminSyncer.Running(uid)

		state, err := s.db.GetGarminSyncState(r.Context(), uid)
		if err != nil {
			s.log.Warn("getting garmin sync state", "error", err)
		} else if state != nil {
			resp["backfill_done"] = state.BackfillDone
			resp["last_sync"] = state.LastSyncAt.Format(time.RFC3339)
		}

		activities, err := s.db.GarminActivityStates(r.Context(), uid)
		if err != nil {
			s.log.Warn("getting garmin activities", "error", err)
		} else {
			counts := map[string]int{}
			for _, status := range activities {
				counts[status]++
			}
			resp["counts"] = counts
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGarminCredentials stores a key after exchanging it for a token once, so
// that a mistyped key fails in the form and not hours later in a sync log. It
// starts the first sync right away.
func (s *Server) handleGarminCredentials(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	if s.garminSyncer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "garmin sync not configured"})
		return
	}

	var body struct {
		APIKey       string `json:"api_key"`
		KeyExpiresOn string `json:"key_expires_on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	key := strings.TrimSpace(body.APIKey)
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "api_key is required"})
		return
	}
	expires, err := time.Parse(time.DateOnly, body.KeyExpiresOn)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "key_expires_on must be YYYY-MM-DD"})
		return
	}
	if left := time.Until(expires); left < -24*time.Hour || left > garminMaxKeyLifetime {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "key_expires_on must lie between today and one year from now",
		})
		return
	}

	if err := s.garminSyncer.VerifyKey(r.Context(), key); err != nil {
		s.log.Warn("verifying garmin api key", "error", err)
		if errors.Is(err, garmin.ErrKeyRejected) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Garmin rejected this API key."})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "Garmin could not verify the key right now. Nothing was saved; try again later.",
		})
		return
	}
	if err := s.db.UpsertGarminCredentials(r.Context(), uid, key, expires); err != nil {
		s.log.Error("saving garmin credentials", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save credentials"})
		return
	}
	// Detached context: the sync outlives the request it was started from.
	go s.garminSyncer.SyncUser(context.Background(), uid)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

// handleGarminSync starts a sync in the background and returns immediately.
func (s *Server) handleGarminSync(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	if s.garminSyncer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "garmin sync not configured"})
		return
	}
	go s.garminSyncer.SyncUser(context.Background(), uid)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sync_started"})
}

// handleGarminDisconnect removes the stored key and sync state. Runs already
// imported stay.
func (s *Server) handleGarminDisconnect(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteGarminCredentials(r.Context(), uid); err != nil {
		s.log.Error("deleting garmin credentials", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to disconnect"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "disconnected"})
}
