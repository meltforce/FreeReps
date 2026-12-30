package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/claude/freereps/internal/storage"
)

const (
	// lookback is what a cycle lists once the history is in: a watch that
	// uploads days later is still caught.
	lookback = 7 * 24 * time.Hour

	// A defective file is given up after maxFileAttempts cycles. A server error
	// says little about the activity, so it gets two days of hourly cycles.
	maxFileAttempts   = 3
	maxServerAttempts = 48

	// abortAfter ends a cycle after this many server errors in a row: Garmin is
	// down, and going on would count an attempt against every activity.
	abortAfter = 3
)

// errSuperseded ends a cycle whose credentials were removed or replaced.
var errSuperseded = errors.New("the garmin credentials changed during the sync")

// syncStats accumulates counts across one cycle for the import log.
type syncStats struct {
	listed   int
	imported int
	merged   int
	skipped  int
	paused   bool
	errors   []string
}

func (s *syncStats) fail(id int64, err error) {
	if len(s.errors) < 20 {
		s.errors = append(s.errors, fmt.Sprintf("activity %d: %v", id, err))
	}
}

// Syncer polls the Personal API and stores runs in FreeReps.
type Syncer struct {
	client   *Client
	db       *storage.DB
	interval time.Duration
	log      *slog.Logger

	mu      sync.Mutex
	running map[int]bool
}

// NewSyncer creates a Garmin sync orchestrator.
func NewSyncer(client *Client, db *storage.DB, interval time.Duration, log *slog.Logger) *Syncer {
	return &Syncer{client: client, db: db, interval: interval, log: log, running: map[int]bool{}}
}

// VerifyKey exchanges the key for a token.
func (s *Syncer) VerifyKey(ctx context.Context, apiKey string) error {
	return s.client.VerifyKey(ctx, apiKey)
}

// Running reports whether a cycle of this user is under way.
func (s *Syncer) Running(userID int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[userID]
}

// Run starts the polling loop. Blocks until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		users, err := s.db.GarminKeyExpiries(ctx)
		if err != nil {
			s.log.Error("garmin sync cycle failed", "error", err)
		}
		for uid := range users {
			s.SyncUser(ctx, uid)
		}
		select {
		case <-ctx.Done():
			s.log.Info("garmin sync stopped")
			return
		case <-ticker.C:
		}
	}
}

// SyncUser runs one cycle and writes an import log. The first backfill takes
// longer than the interval on a large history, so a cycle that is already
// running makes this call a no-op.
func (s *Syncer) SyncUser(ctx context.Context, userID int) {
	s.mu.Lock()
	if s.running[userID] {
		s.mu.Unlock()
		return
	}
	s.running[userID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, userID)
		s.mu.Unlock()
	}()

	// A key saved during a cycle starts no second one, so the cycle that notices
	// it runs again with the new key.
	for s.cycle(ctx, userID) {
	}
}

// cycle runs one sync and reports whether the credentials changed under it.
func (s *Syncer) cycle(ctx context.Context, userID int) (superseded bool) {
	creds, err := s.db.GetGarminCredentials(ctx, userID)
	if err == nil && creds == nil {
		return false
	}
	start := time.Now()
	stats := &syncStats{}
	if err == nil {
		err = s.sync(ctx, creds, stats)
	}
	if ctx.Err() != nil {
		return false // shutting down; the next start resumes
	}
	if errors.Is(err, errSuperseded) {
		superseded, err = true, nil
	}
	// A rate limit that ends a cycle which stored runs is the normal course of a
	// long backfill and not a failure to alert on.
	if errors.Is(err, ErrRateLimited) && stats.imported+stats.merged > 0 {
		stats.paused, err = true, nil
	}
	s.logImport(ctx, userID, start, stats, err)
	return superseded
}

func (s *Syncer) sync(ctx context.Context, creds *storage.GarminCredentials, stats *syncStats) error {
	uid := creds.UserID
	state, err := s.db.GetGarminSyncState(ctx, uid)
	if err != nil {
		return err
	}
	began := time.Now()
	var since time.Time
	if state != nil && state.BackfillDone {
		since = began.Add(-lookback)
	}

	// The ids are listed before the first download: a deletion in Garmin Connect
	// during the walk would shift the pages, and the listing is the short part.
	ids, err := s.client.ListRuns(ctx, creds.APIKey, since)
	if err != nil {
		return fmt.Errorf("listing runs: %w", err)
	}
	stats.listed = len(ids)

	known, err := s.db.GarminActivityStates(ctx, uid)
	if err != nil {
		return err
	}
	var todo []int64
	for _, id := range ids {
		if _, ok := known[id]; !ok {
			todo = append(todo, id)
		}
	}
	for id, status := range known {
		if status == storage.GarminPending {
			todo = append(todo, id)
		}
	}

	serverErrors := 0
	for _, id := range todo {
		// Disconnecting or replacing the key ends a running backfill.
		current, err := s.db.GetGarminCredentials(ctx, uid)
		if err != nil {
			return err
		}
		if current == nil || !current.Generation.Equal(creds.Generation) {
			return errSuperseded
		}

		serverError, err := s.syncRun(ctx, creds, id, stats)
		if err != nil {
			return err
		}
		if !serverError {
			serverErrors = 0
			continue
		}
		if serverErrors++; serverErrors == abortAfter {
			return fmt.Errorf("%d server errors in a row, last: %s", abortAfter, stats.errors[len(stats.errors)-1])
		}
	}
	completed, err := s.db.CompleteGarminSync(ctx, creds, began)
	if err == nil && !completed {
		return errSuperseded
	}
	return err
}

// syncRun handles one activity. A returned error ends the cycle; a defect of the
// activity is recorded and does not.
func (s *Syncer) syncRun(ctx context.Context, creds *storage.GarminCredentials, id int64, stats *syncStats) (serverError bool, err error) {
	data, err := s.client.DownloadFIT(ctx, creds.APIKey, id)
	if errors.Is(err, ErrNoFIT) {
		stats.skipped++
		return false, s.db.SkipGarminActivity(ctx, creds.UserID, id, err.Error())
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrKeyRejected) || errors.Is(err, ErrRateLimited) {
			return false, err
		}
		attempts := maxFileAttempts
		var apiErr *APIError
		var fileErr *fileError
		if errors.As(err, &apiErr) {
			serverError = apiErr.StatusCode >= http.StatusInternalServerError
		} else {
			serverError = !errors.As(err, &fileErr)
		}
		if serverError {
			attempts = maxServerAttempts
		}
		stats.fail(id, err)
		return serverError, s.db.FailGarminActivity(ctx, creds.UserID, id, err.Error(), attempts)
	}

	run, err := ParseRun(data, creds.UserID, id)
	if errors.Is(err, errNotARun) {
		stats.skipped++
		return false, s.db.SkipGarminActivity(ctx, creds.UserID, id, err.Error())
	}
	if err != nil {
		stats.fail(id, err)
		return false, s.db.FailGarminActivity(ctx, creds.UserID, id, err.Error(), maxFileAttempts)
	}

	status, err := s.db.StoreGarminRun(ctx, creds.UserID, run)
	if err != nil {
		return false, err
	}
	if status == storage.GarminMerged {
		stats.merged++
	} else {
		stats.imported++
	}
	return false, nil
}

func (s *Syncer) logImport(ctx context.Context, userID int, start time.Time, stats *syncStats, syncErr error) {
	durationMs := int(time.Since(start).Milliseconds())
	entry := storage.ImportLog{
		UserID:           userID,
		Source:           "garmin_sync",
		Status:           "success",
		WorkoutsReceived: stats.listed,
		WorkoutsInserted: stats.imported,
		DurationMs:       &durationMs,
	}
	if syncErr != nil {
		s.log.Error("garmin sync failed", "user_id", userID, "error", syncErr)
		msg := syncErr.Error()
		entry.Status, entry.ErrorMessage = "error", &msg
	}

	payload := map[string]any{}
	if stats.merged > 0 {
		payload["merged_into_existing"] = stats.merged
	}
	if stats.skipped > 0 {
		payload["skipped"] = stats.skipped
	}
	if stats.paused {
		payload["paused_by_rate_limit"] = true
	}
	if len(stats.errors) > 0 {
		payload["activity_errors"] = stats.errors
	}
	if len(payload) > 0 {
		raw, _ := json.Marshal(payload)
		rm := json.RawMessage(raw)
		entry.Metadata = &rm
	}
	if _, err := s.db.InsertImportLog(ctx, entry); err != nil {
		s.log.Error("failed to log garmin import", "error", err)
	}
}
