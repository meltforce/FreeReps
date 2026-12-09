package storage

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/claude/freereps/internal/models"
)

// InsertSleepSession upserts a sleep session a source delivered as a whole (one
// per date per user). It replaces a session derived from stages and clears the
// derived mark, so BackfillSleepSessions leaves the row alone from then on.
func (db *DB) InsertSleepSession(ctx context.Context, row models.SleepSessionRow) error {
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO sleep_sessions (user_id, date, total_sleep, asleep, core, deep, rem, in_bed, sleep_start, sleep_end, in_bed_start, in_bed_end)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 ON CONFLICT (user_id, date) DO UPDATE SET
		   total_sleep = EXCLUDED.total_sleep,
		   asleep = EXCLUDED.asleep,
		   core = EXCLUDED.core,
		   deep = EXCLUDED.deep,
		   rem = EXCLUDED.rem,
		   in_bed = EXCLUDED.in_bed,
		   sleep_start = EXCLUDED.sleep_start,
		   sleep_end = EXCLUDED.sleep_end,
		   in_bed_start = EXCLUDED.in_bed_start,
		   in_bed_end = EXCLUDED.in_bed_end,
		   derived = false`,
		row.UserID, row.Date, row.TotalSleep, row.Asleep, row.Core, row.Deep, row.REM,
		row.InBed, row.SleepStart, row.SleepEnd, row.InBedStart, row.InBedEnd)
	if err != nil {
		return fmt.Errorf("inserting sleep session: %w", err)
	}
	return nil
}

// InsertSleepStages batch-inserts sleep stage rows. Returns count inserted.
func (db *DB) InsertSleepStages(ctx context.Context, rows []models.SleepStageRow) (int64, error) {
	if len(rows) == 0 {
		return 0, nil
	}

	query := `INSERT INTO sleep_stages (start_time, end_time, user_id, stage, duration_hr, source, source_bundle) VALUES `
	args := make([]any, 0, len(rows)*7)
	valueStrings := make([]string, 0, len(rows))

	for i, r := range rows {
		base := i * 7
		valueStrings = append(valueStrings, fmt.Sprintf(
			"($%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base+1, base+2, base+3, base+4, base+5, base+6, base+7,
		))
		args = append(args, r.StartTime, r.EndTime, r.UserID, r.Stage, r.DurationHr, r.Source, r.SourceBundle)
	}

	query += strings.Join(valueStrings, ",") + " ON CONFLICT DO NOTHING"

	tag, err := db.Pool.Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("inserting sleep stages: %w", err)
	}
	return tag.RowsAffected(), nil
}

// SleepSessionResult is a sleep session with optional stage data.
type SleepSessionResult struct {
	models.SleepSessionRow
	ID int64
}

// QuerySleepSessions retrieves sleep sessions in a date range.
func (db *DB) QuerySleepSessions(ctx context.Context, start, end time.Time, userID int) ([]SleepSessionResult, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT id, user_id, date, total_sleep, asleep, core, deep, rem, in_bed, sleep_start, sleep_end, in_bed_start, in_bed_end
		 FROM sleep_sessions
		 WHERE date >= $1 AND date < $2 AND user_id = $3
		 ORDER BY date DESC`,
		start, end, userID)
	if err != nil {
		return nil, fmt.Errorf("querying sleep sessions: %w", err)
	}
	defer rows.Close()

	var result []SleepSessionResult
	for rows.Next() {
		var r SleepSessionResult
		if err := rows.Scan(&r.ID, &r.UserID, &r.Date, &r.TotalSleep, &r.Asleep,
			&r.Core, &r.Deep, &r.REM, &r.InBed, &r.SleepStart, &r.SleepEnd,
			&r.InBedStart, &r.InBedEnd); err != nil {
			return nil, fmt.Errorf("scanning sleep session: %w", err)
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// QuerySleepStages retrieves individual sleep stages in a time range.
func (db *DB) QuerySleepStages(ctx context.Context, start, end time.Time, userID int) ([]models.SleepStageRow, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT start_time, end_time, user_id, stage, duration_hr, source
		 FROM sleep_stages
		 WHERE start_time >= $1 AND start_time < $2 AND user_id = $3
		 ORDER BY start_time ASC`,
		start, end, userID)
	if err != nil {
		return nil, fmt.Errorf("querying sleep stages: %w", err)
	}
	defer rows.Close()

	var result []models.SleepStageRow
	for rows.Next() {
		var r models.SleepStageRow
		if err := rows.Scan(&r.StartTime, &r.EndTime, &r.UserID, &r.Stage, &r.DurationHr, &r.Source); err != nil {
			return nil, fmt.Errorf("scanning sleep stage: %w", err)
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// SleepStageUserIDs returns distinct user IDs that have sleep stage data.
func (db *DB) SleepStageUserIDs(ctx context.Context) ([]int, error) {
	rows, err := db.Pool.Query(ctx, `SELECT DISTINCT user_id FROM sleep_stages ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("querying sleep stage user IDs: %w", err)
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning user ID: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BackfillSleepSessions derives every user's sleep sessions from the stored
// sleep stages. Called at server startup and after a Health Auto Export import.
//
// A derived session is recomputed on every call and rewritten when its figures
// changed: the iOS app delivers a night across several requests, and a session
// written after the first of them would otherwise keep that part of the night
// for good. A session a source delivered as a whole (Oura, Health Auto Export
// aggregated) is never overwritten.
func (db *DB) BackfillSleepSessions(ctx context.Context, log *slog.Logger) error {
	userIDs, err := db.SleepStageUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("getting user IDs for backfill: %w", err)
	}
	if len(userIDs) == 0 {
		return nil
	}

	var totalWritten int
	for _, userID := range userIDs {
		written, err := db.backfillUserSleepSessions(ctx, log, userID, nil)
		if err != nil {
			return fmt.Errorf("backfilling user %d: %w", userID, err)
		}
		totalWritten += written
	}

	log.Info("sleep session backfill complete", "users", len(userIDs), "sessions_written", totalWritten)
	return nil
}

// sleepRebuildMargin is how far around newly stored stages the stages are read
// to derive the sessions those stages belong to. A session holds every sleep
// period ending on its date, and a period reaches across nightGap-sized gaps,
// so reading only the new stages' own days would cut a night in two.
const sleepRebuildMargin = 72 * time.Hour

// BackfillSleepSessionsBetween derives one user's sessions for the nights that
// stages between from and to belong to. Called after each ingest request that
// stored stages.
//
// The iOS app sends a backlog in requests of 50 samples. Deriving every night
// of every user after each of them took 6 to 9 seconds per request on a
// history of a few years, against 0.1 to 0.5 seconds for the ingest itself.
func (db *DB) BackfillSleepSessionsBetween(ctx context.Context, log *slog.Logger, userID int, from, to time.Time) error {
	_, err := db.backfillUserSleepSessions(ctx, log, userID, &timeSpan{from, to})
	return err
}

// backfillUserSleepSessions writes the derived sessions of one user, limited
// to the nights around changed when it is set.
func (db *DB) backfillUserSleepSessions(ctx context.Context, log *slog.Logger, userID int, changed *timeSpan) (int, error) {
	readFrom := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	readTo := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	if changed != nil {
		readFrom = changed.start.Add(-sleepRebuildMargin)
		readTo = changed.end.Add(sleepRebuildMargin)
	}
	stages, err := db.QuerySleepStages(ctx, readFrom, readTo, userID)
	if err != nil {
		return 0, fmt.Errorf("querying stages: %w", err)
	}

	sessions := buildSleepSessions(stages, userID, db.ResolveSourcePriority(ctx, userID, "sleep"))

	var written int
	for _, session := range sessions {
		// Nights at the edge of the range that was read may be incomplete;
		// only those two days inside it are written.
		if changed != nil && (session.Date.Before(readFrom.Add(48*time.Hour)) || session.Date.After(readTo.Add(-48*time.Hour))) {
			continue
		}
		// The IS DISTINCT FROM guard keeps an unchanged night from being
		// rewritten.
		tag, err := db.Pool.Exec(ctx,
			`INSERT INTO sleep_sessions (user_id, date, total_sleep, asleep, core, deep, rem, in_bed, sleep_start, sleep_end, in_bed_start, in_bed_end, derived)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,true)
			 ON CONFLICT (user_id, date) DO UPDATE SET
			   total_sleep = EXCLUDED.total_sleep,
			   asleep = EXCLUDED.asleep,
			   core = EXCLUDED.core,
			   deep = EXCLUDED.deep,
			   rem = EXCLUDED.rem,
			   in_bed = EXCLUDED.in_bed,
			   sleep_start = EXCLUDED.sleep_start,
			   sleep_end = EXCLUDED.sleep_end,
			   in_bed_start = EXCLUDED.in_bed_start,
			   in_bed_end = EXCLUDED.in_bed_end
			 WHERE sleep_sessions.derived
			   AND (sleep_sessions.total_sleep, sleep_sessions.asleep, sleep_sessions.core, sleep_sessions.deep,
			        sleep_sessions.rem, sleep_sessions.in_bed, sleep_sessions.sleep_start, sleep_sessions.sleep_end,
			        sleep_sessions.in_bed_start, sleep_sessions.in_bed_end)
			       IS DISTINCT FROM
			       (EXCLUDED.total_sleep, EXCLUDED.asleep, EXCLUDED.core, EXCLUDED.deep,
			        EXCLUDED.rem, EXCLUDED.in_bed, EXCLUDED.sleep_start, EXCLUDED.sleep_end,
			        EXCLUDED.in_bed_start, EXCLUDED.in_bed_end)`,
			session.UserID, session.Date, session.TotalSleep, session.Asleep,
			session.Core, session.Deep, session.REM, session.InBed,
			session.SleepStart, session.SleepEnd, session.InBedStart, session.InBedEnd)
		if err != nil {
			return written, fmt.Errorf("writing derived session: %w", err)
		}
		if tag.RowsAffected() == 0 {
			continue // unchanged, or delivered as a whole by a source
		}
		written++

		qty := session.TotalSleep
		sleepMetric := models.HealthMetricRow{
			Time:       session.Date.Add(12 * time.Hour), // noon UTC for stable dedup
			UserID:     userID,
			MetricName: "sleep_analysis",
			Source:     "FreeReps Backfill",
			Units:      "hr",
			Qty:        &qty,
		}
		if _, err := db.InsertHealthMetrics(ctx, []models.HealthMetricRow{sleepMetric}); err != nil {
			return written, fmt.Errorf("inserting backfill sleep_analysis metric: %w", err)
		}
	}

	if written > 0 {
		log.Info("derived sleep sessions for user", "user_id", userID, "sessions", written)
	}
	return written, nil
}
