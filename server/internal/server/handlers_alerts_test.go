package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meltforce/meltkit/pkg/auth"
)

// TestValidateAlertSettings covers the inputs the Settings form can produce. The
// topic path is the case worth a test: a subscriber listens on one topic, so a
// URL saved without it (`https://ntfy…/`) posts where nobody listens, and the
// channel then looks configured while reporting nowhere.
func TestValidateAlertSettings(t *testing.T) {
	valid := alertSettingsBody{
		Enabled:          true,
		NtfyURL:          "https://ntfy.example.com/freereps-alerts",
		Format:           "ntfy",
		Hostname:         "freereps",
		CheckIntervalSec: 300,
		FailureThreshold: 3,
		AppleSilenceSec:  129600,
	}

	if msg := validateAlertSettings(valid); msg != "" {
		t.Errorf("valid settings rejected: %s", msg)
	}

	tests := []struct {
		name  string
		mutit func(b *alertSettingsBody)
	}{
		{"no topic in the url", func(b *alertSettingsBody) { b.NtfyURL = "https://ntfy.coydog-fence.ts.net/" }},
		{"no url while enabled", func(b *alertSettingsBody) { b.NtfyURL = "" }},
		{"not an http url", func(b *alertSettingsBody) { b.NtfyURL = "ntfy://host/topic" }},
		{"no format", func(b *alertSettingsBody) { b.Format = "" }},
		{"unknown format", func(b *alertSettingsBody) { b.Format = "json" }},
		{"threshold below one", func(b *alertSettingsBody) { b.FailureThreshold = 0 }},
		{"interval below the floor", func(b *alertSettingsBody) { b.CheckIntervalSec = 30 }},
		{"silence between off and an hour", func(b *alertSettingsBody) { b.AppleSilenceSec = 600 }},
	}
	for _, tt := range tests {
		b := valid
		tt.mutit(&b)
		if msg := validateAlertSettings(b); msg == "" {
			t.Errorf("%s: accepted", tt.name)
		}
	}

	// A disabled channel is only checked for storable numbers: the URL field may
	// be empty while reporting is off.
	off := valid
	off.Enabled = false
	off.NtfyURL = ""
	if msg := validateAlertSettings(off); msg != "" {
		t.Errorf("disabled settings without a url rejected: %s", msg)
	}

	// Zero turns the Apple Health rule off and has to pass.
	noSilence := valid
	noSilence.AppleSilenceSec = 0
	if msg := validateAlertSettings(noSilence); msg != "" {
		t.Errorf("apple_silence_sec = 0 rejected: %s", msg)
	}
}

// TestAlertRoutesNeedAdmin would catch an alert route that a non-admin can
// call: the channel is one row for the whole instance, so reading it shows the
// other users' sync errors, and writing it decides where the server posts.
// Without application login there is no admin flag and the routes stay open.
func TestAlertRoutesNeedAdmin(t *testing.T) {
	routes := []struct {
		method string
		call   func(*Server) http.HandlerFunc
	}{
		{http.MethodGet, func(s *Server) http.HandlerFunc { return s.handleAlertSettings }},
		{http.MethodPut, func(s *Server) http.HandlerFunc { return s.handleSaveAlertSettings }},
		{http.MethodPost, func(s *Server) http.HandlerFunc { return s.handleTestAlert }},
	}
	request := func(method string, admin bool) *http.Request {
		r := httptest.NewRequest(method, "/", strings.NewReader("not json"))
		ctx := context.WithValue(r.Context(), userIDKey, 3)
		return r.WithContext(context.WithValue(ctx, userInfoKey, UserInfo{Login: "u", IsAdmin: admin}))
	}

	for _, rt := range routes {
		rec := httptest.NewRecorder()
		rt.call(&Server{auth: &auth.Auth{}})(rec, request(rt.method, false))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s as non-admin = %d, want 404", rt.method, rec.Code)
		}
	}

	// Past the gate the two writing handlers stop at the bad body and at the
	// missing watcher, before they need a database.
	for name, s := range map[string]*Server{"admin": {auth: &auth.Auth{}}, "no application login": {}} {
		admin := name == "admin"
		rec := httptest.NewRecorder()
		s.handleSaveAlertSettings(rec, request(http.MethodPut, admin))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: PUT = %d, want 400", name, rec.Code)
		}
		rec = httptest.NewRecorder()
		s.handleTestAlert(rec, request(http.MethodPost, admin))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: test = %d, want 503", name, rec.Code)
		}
	}
}
