//go:build integration

package whoop

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/claude/freereps/internal/config"
	"github.com/claude/freereps/internal/storage"
)

const syncTestUser = 4252

// TestSyncUser runs a sync from the stored credentials to the stored night. It
// catches the parts not fitting together, a second sync that reads the whole
// history again, and a failed one that moves the window past nights it never
// stored. It also catches a night staying on its old date after WHOOP moved it,
// and an empty answer deleting nights. Reconnecting while a sync reads must
// leave the new connection its full history, and a second sync started then
// must not read next to the first. A reconnect that is under way when the sync
// wants to write must keep the old account's nights out, and a malformed answer
// must not delete nights.
func TestSyncUser(t *testing.T) {
	dsn := os.Getenv("FREEREPS_TEST_DSN")
	if dsn == "" {
		t.Skip("FREEREPS_TEST_DSN not set")
	}
	migrations, err := filepath.Abs("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.RunMigrations(dsn, migrations); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := storage.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	var name string
	if err := db.Pool.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil || name == "freereps" {
		t.Fatalf("refusing database %q (%v)", name, err)
	}
	clear := func() {
		for _, table := range []string{"whoop_tokens", "sleep_sessions", "health_metrics", "import_logs"} {
			if _, err := db.Pool.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1`, syncTestUser); err != nil {
				t.Fatal(err)
			}
		}
	}
	clear()
	t.Cleanup(clear)
	// import_logs references users.
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO users (id, login) VALUES ($1, 'whoop-sync-test') ON CONFLICT DO NOTHING`, syncTestUser); err != nil {
		t.Fatal(err)
	}

	end := time.Now().UTC().Truncate(24 * time.Hour).Add(-18 * time.Hour)
	var starts []string
	fail, empty, malformed := false, false, false
	var during func() // runs once, while WHOOP answers
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if f := during; f != nil {
			during = nil
			f()
		}
		starts = append(starts, r.URL.Query().Get("start"))
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if malformed {
			_, _ = fmt.Fprint(w, `{"records":[{}]}`)
			return
		}
		if empty {
			_, _ = fmt.Fprint(w, `{"records":[]}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"records":[{"start":%q,"end":%q,"score_state":"SCORED","score":{"stage_summary":{
			"total_in_bed_time_milli":28800000,"total_light_sleep_time_milli":14400000,
			"total_slow_wave_sleep_time_milli":5400000,"total_rem_sleep_time_milli":7200000}}}]}`,
			end.Add(-8*time.Hour).Format(time.RFC3339), end.Format(time.RFC3339))
	})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewSyncer(client, NewTokenManager(db, client), db, config.WhoopConfig{}, log)

	if err := db.UpsertWhoopCredentials(ctx, syncTestUser, "cid", "sec"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateWhoopToken(ctx, storage.WhoopToken{
		UserID: syncTestUser, AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	lastSync := func() *time.Time {
		tok, err := db.GetWhoopToken(ctx, syncTestUser)
		if err != nil {
			t.Fatal(err)
		}
		return tok.LastSync
	}
	fail = true
	s.SyncUser(ctx, syncTestUser)
	if lastSync() != nil {
		t.Error("a failed sync recorded itself as complete")
	}
	fail = false
	s.SyncUser(ctx, syncTestUser)
	s.SyncUser(ctx, syncTestUser)
	if len(starts) != 3 || starts[0] != "" || starts[1] != "" || starts[2] == "" {
		t.Errorf("start parameters %q, want the whole history until one sync succeeded", starts)
	}

	var deep float64
	if err := db.Pool.QueryRow(ctx, `SELECT deep FROM sleep_sessions WHERE user_id = $1`, syncTestUser).Scan(&deep); err != nil {
		t.Fatal(err)
	}
	if !near(deep, 1.5) {
		t.Errorf("deep = %.2f, want 1.5", deep)
	}

	dates := func() string {
		var s string
		if err := db.Pool.QueryRow(ctx,
			`SELECT COALESCE(string_agg(date::text, ','), '') FROM sleep_sessions WHERE user_id = $1`, syncTestUser).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	empty = true
	s.SyncUser(ctx, syncTestUser)
	if got, want := dates(), end.Format(time.DateOnly); got != want {
		t.Errorf("nights %q after an empty answer, want %s", got, want)
	}
	empty = false
	end = end.AddDate(0, 0, -1)
	s.SyncUser(ctx, syncTestUser)
	if got, want := dates(), end.Format(time.DateOnly); got != want {
		t.Errorf("nights %q after the sleep moved, want only %s", got, want)
	}

	requests := len(starts)
	during = func() {
		s.SyncUser(ctx, syncTestUser)
		if err := db.ConnectWhoop(ctx, storage.WhoopToken{
			UserID: syncTestUser, AccessToken: "b", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Error(err)
		}
	}
	s.SyncUser(ctx, syncTestUser)
	if len(starts) != requests+1 {
		t.Errorf("%d requests, want one: a second sync ran next to the first", len(starts)-requests)
	}
	if lastSync() != nil {
		t.Error("a sync of the previous connection marked the new one as complete")
	}

	// The full history is due again, so the malformed sleep would set the range
	// to clean up.
	stored := dates()
	malformed = true
	s.SyncUser(ctx, syncTestUser)
	malformed = false
	if got := dates(); got != stored || lastSync() != nil {
		t.Errorf("nights %q after a malformed answer, want %s; last sync %v", got, stored, lastSync())
	}

	var connected sync.WaitGroup
	during = func() {
		unlock := s.tokenMgr.lock(syncTestUser)
		connected.Go(func() {
			defer unlock()
			time.Sleep(200 * time.Millisecond) // ample for the sync to write if it did not wait
			if err := db.ConnectWhoop(ctx, storage.WhoopToken{
				UserID: syncTestUser, AccessToken: "c", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour),
			}); err != nil {
				t.Error(err)
			}
		})
	}
	end = end.AddDate(0, 0, -1)
	s.SyncUser(ctx, syncTestUser)
	connected.Wait()
	if got := dates(); got != stored {
		t.Errorf("nights %q, want %s: a sync wrote for a connection being replaced", got, stored)
	}

	rows, err := db.Pool.Query(ctx,
		`SELECT status || ' ' || sleep_sessions FROM import_logs WHERE user_id = $1 AND source = 'whoop_sync' ORDER BY id`, syncTestUser)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var runs []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, r)
	}
	if fmt.Sprint(runs) != "[error 0 success 1 success 0 success 0 success 1 error 0 error 0 error 0]" {
		t.Errorf("import log %v", runs)
	}
}
