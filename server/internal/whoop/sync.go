package whoop

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/claude/freereps/internal/config"
	"github.com/claude/freereps/internal/storage"
)

// overlapDays is how many days before the last sync are read again. WHOOP
// scores a sleep some time after it ended and lets the user correct its times.
const overlapDays = 3

// Syncer polls the WHOOP API and stores sleep.
type Syncer struct {
	client   *Client
	tokenMgr *TokenManager
	db       *storage.DB
	cfg      config.WhoopConfig
	log      *slog.Logger
}

// NewSyncer creates a WHOOP sync.
func NewSyncer(client *Client, tokenMgr *TokenManager, db *storage.DB, cfg config.WhoopConfig, log *slog.Logger) *Syncer {
	return &Syncer{client: client, tokenMgr: tokenMgr, db: db, cfg: cfg, log: log}
}

// Run syncs every authorized user on start and then at the configured
// interval. Blocks until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.SyncInterval)
	defer ticker.Stop()
	for {
		users, err := s.db.ListWhoopAuthorizedUsers(ctx)
		if err != nil {
			s.log.Error("whoop sync cycle failed", "error", err)
		}
		for _, uid := range users {
			s.SyncUser(ctx, uid)
		}
		select {
		case <-ctx.Done():
			s.log.Info("whoop sync stopped")
			return
		case <-ticker.C:
		}
	}
}

// syncStats is what the import log records. The counts are all a tester has to
// report when a night is missing, so they hold no health value.
type syncStats struct {
	nightCounts
	stored    int
	unchanged int
	yielded   int // another source has the night's stages
}

// SyncUser syncs one user and writes an import log.
func (s *Syncer) SyncUser(ctx context.Context, userID int) {
	start := time.Now()
	stats, err := s.syncSleep(ctx, userID, start)
	if err != nil {
		s.log.Error("whoop sync failed", "user_id", userID, "error", err)
	}
	if stats.stored > 0 {
		s.db.InvalidateAvailableMetrics(userID)
	}
	s.logImport(ctx, userID, start, stats, err)
}

// syncWindow returns the start of the range to fetch and the first date whose
// session is complete in it. Sleeps ending on the first day of the range may
// have started before it and are missing, which would store a shorter night
// over the whole one.
func syncWindow(lastSync *time.Time, loc *time.Location) (from, firstDate time.Time) {
	if lastSync == nil {
		return time.Time{}, time.Time{}
	}
	l := lastSync.In(loc)
	from = time.Date(l.Year(), l.Month(), l.Day()-overlapDays-1, 0, 0, 0, 0, loc)
	return from, time.Date(l.Year(), l.Month(), l.Day()-overlapDays, 0, 0, 0, 0, time.UTC)
}

func (s *Syncer) syncSleep(ctx context.Context, userID int, now time.Time) (syncStats, error) {
	var stats syncStats
	token, err := s.tokenMgr.GetValidToken(ctx, userID)
	if err != nil {
		return stats, err
	}
	stored, err := s.db.GetWhoopToken(ctx, userID)
	if err != nil {
		return stats, err
	}
	if stored == nil {
		return stats, fmt.Errorf("whoop was disconnected during the sync")
	}

	loc := s.db.Location()
	from, firstDate := syncWindow(stored.LastSync, loc)
	sleeps, err := s.client.GetSleeps(ctx, token, from)
	if err != nil {
		return stats, err
	}
	nights, counts := MapNights(sleeps, userID, loc)
	stats.nightCounts = counts

	for _, night := range nights {
		if night.Date.Before(firstDate) {
			continue
		}
		result, err := s.db.UpsertSummarySleepSession(ctx, night, SourceName)
		if err != nil {
			return stats, err
		}
		switch result {
		case storage.SummaryStored:
			stats.stored++
		case storage.SummaryUnchanged:
			stats.unchanged++
		case storage.SummaryYielded:
			stats.yielded++
		}
	}
	return stats, s.db.SetWhoopLastSync(ctx, userID, now)
}

func (s *Syncer) logImport(ctx context.Context, userID int, start time.Time, stats syncStats, syncErr error) {
	durationMs := int(time.Since(start).Milliseconds())
	entry := storage.ImportLog{
		UserID:        userID,
		Source:        "whoop_sync",
		Status:        "success",
		SleepSessions: stats.stored,
		DurationMs:    &durationMs,
	}
	if syncErr != nil {
		msg := syncErr.Error()
		entry.Status, entry.ErrorMessage = "error", &msg
	}
	raw, err := json.Marshal(map[string]int{
		"sleeps_fetched":       stats.fetched,
		"sleeps_pending":       stats.pending,
		"sleeps_unscorable":    stats.unscorable,
		"nights_stored":        stats.stored,
		"nights_unchanged":     stats.unchanged,
		"nights_other_sources": stats.yielded,
	})
	if err == nil {
		meta := json.RawMessage(raw)
		entry.Metadata = &meta
	}
	if _, err := s.db.InsertImportLog(ctx, entry); err != nil {
		s.log.Error("failed to log whoop import", "error", err)
	}
}
