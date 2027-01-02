package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/jackc/pgx/v5"
)

// InsertSleepSession upserts a sleep session a source delivered as a whole (one
// per date per user). It replaces a session derived from stages and clears the
// derived mark, so BackfillSleepSessions leaves the row alone from then on. A
// summary (UpsertSummarySleepSession) is only replaced by a session that
// carries stages: Health Auto Export forwards the same night without them.
// Returns false when the summary stayed; the caller then leaves out the
// sleep_analysis metric of its session too.
func (db *DB) InsertSleepSession(ctx context.Context, row models.SleepSessionRow) (bool, error) {
	written, err := db.writeSession(ctx, row.UserID, row.Date,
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
		   derived = false,
		   summary_source = NULL
		 WHERE sleep_sessions.summary_source IS NULL
		    OR EXCLUDED.core + EXCLUDED.deep + EXCLUDED.rem > 0`,
		row.UserID, row.Date, row.TotalSleep, row.Asleep, row.Core, row.Deep, row.REM,
		row.InBed, row.SleepStart, row.SleepEnd, row.InBedStart, row.InBedEnd)
	if err != nil {
		return false, fmt.Errorf("inserting sleep session: %w", err)
	}
	return written > 0, nil
}

// writeSession runs an upsert of the session of date. When that replaces a
// summary (UpsertSummarySleepSession), the sleep_analysis metric stored with the
// summary goes too: it would stay next to the metric of the new session, and
// charts would show the total of a session that is gone. Returns the number of
// sessions written.
func (db *DB) writeSession(ctx context.Context, userID int, date time.Time, upsert string, args ...any) (int64, error) {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var summary *string
	err = tx.QueryRow(ctx,
		`SELECT summary_source FROM sleep_sessions WHERE user_id = $1 AND date = $2 FOR UPDATE`,
		userID, date).Scan(&summary)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("reading stored session: %w", err)
	}
	tag, err := tx.Exec(ctx, upsert, args...)
	if err != nil {
		return 0, err
	}
	if summary != nil && tag.RowsAffected() > 0 {
		if err := deleteSleepMetric(ctx, tx, userID, date, *summary); err != nil {
			return 0, err
		}
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

// deleteSleepMetric removes the sleep_analysis metric source has for the night
// of date.
func deleteSleepMetric(ctx context.Context, tx pgx.Tx, userID int, date time.Time, source string) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM health_metrics
		 WHERE user_id = $1 AND metric_name = 'sleep_analysis' AND source = $2 AND time = $3`,
		userID, source, date.Add(12*time.Hour)); err != nil {
		return fmt.Errorf("removing sleep_analysis metric of %s: %w", source, err)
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
// for good. A derived session is removed when its stages are stored and no
// longer produce a session on its date.
// A session a source delivered as a whole (Oura, Health Auto Export aggregated)
// is never overwritten or removed. The exception is a summary without segments
// (UpsertSummarySleepSession), which gives way to a night with stages.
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

// derivedSleepSource is the source of the sleep_analysis metric written next to
// a derived session.
const derivedSleepSource = "FreeReps Backfill"

// AggregatedSleepSource is the source of the sleep_analysis metric written next
// to a session Health Auto Export delivered as a whole.
const AggregatedSleepSource = "Health Auto Export"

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

// backfillUserSleepSessions writes the derived sessions of one user and removes
// the ones the stages no longer produce, limited to the nights around changed
// when it is set.
func (db *DB) backfillUserSleepSessions(ctx context.Context, log *slog.Logger, userID int, changed *timeSpan) (int, error) {
	db.sleepRebuildMu.Lock()
	defer db.sleepRebuildMu.Unlock()

	loc := db.Location()

	readFrom := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	readTo := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	firstDate, lastDate := readFrom, readTo
	if changed != nil {
		readFrom = changed.start.Add(-sleepRebuildMargin)
		readTo = changed.end.Add(sleepRebuildMargin)
		// The nights new stages can change: they join a period that ended up to
		// nightGap earlier, so at most the day before, or one that ends the day
		// after. Nights further out may be cut off by the range that was read.
		firstDate = calendarDay(changed.start, loc).AddDate(0, 0, -1)
		lastDate = calendarDay(changed.end, loc).AddDate(0, 0, 1)
	}
	stages, err := db.QuerySleepStages(ctx, readFrom, readTo, userID)
	if err != nil {
		return 0, fmt.Errorf("querying stages: %w", err)
	}

	sessions := buildSleepSessions(stages, userID, db.ResolveSourcePriority(ctx, userID, "sleep"), loc)

	var written int
	produced := make(map[time.Time]bool, len(sessions))
	for _, session := range sessions {
		if session.Date.Before(firstDate) || session.Date.After(lastDate) {
			continue
		}
		produced[session.Date] = true
		// The IS DISTINCT FROM guard keeps an unchanged night from being
		// rewritten.
		rows, err := db.writeSession(ctx, session.UserID, session.Date,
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
			   in_bed_end = EXCLUDED.in_bed_end,
			   derived = true,
			   summary_source = NULL
			 WHERE (sleep_sessions.derived
			        OR (sleep_sessions.summary_source IS NOT NULL
			            AND EXCLUDED.core + EXCLUDED.deep + EXCLUDED.rem > 0))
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
		if rows == 0 {
			continue // unchanged, or delivered as a whole by a source
		}
		written++

		qty := session.TotalSleep
		sleepMetric := models.HealthMetricRow{
			Time:       session.Date.Add(12 * time.Hour), // noon UTC for stable dedup
			UserID:     userID,
			MetricName: "sleep_analysis",
			Source:     derivedSleepSource,
			Units:      "hr",
			Qty:        &qty,
		}
		if _, err := db.InsertHealthMetrics(ctx, []models.HealthMetricRow{sleepMetric}); err != nil {
			return written, fmt.Errorf("inserting backfill sleep_analysis metric: %w", err)
		}
	}

	removed, err := db.removeStaleSleepSessions(ctx, userID, firstDate, lastDate, produced, stages)
	if err != nil {
		return written, err
	}

	if written > 0 || removed > 0 {
		log.Info("derived sleep sessions for user", "user_id", userID, "sessions", written, "removed", removed)
	}
	return written, nil
}

// removeStaleSleepSessions deletes the derived sessions dated between first and
// last that are not in produced, with the sleep_analysis metric written next to
// them. Such a session remains when later stages move the end of a night to
// another date, or when the configured zone changes; the night would otherwise
// be counted on both dates.
//
// A session with no stage in its sleep period is kept: a database can hold
// sessions whose stages are gone, and nothing could derive them again.
func (db *DB) removeStaleSleepSessions(ctx context.Context, userID int, first, last time.Time, produced map[time.Time]bool, stages []models.SleepStageRow) (int, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT date, sleep_start, sleep_end FROM sleep_sessions
		 WHERE user_id = $1 AND derived AND date >= $2 AND date <= $3
		   AND sleep_start IS NOT NULL AND sleep_end IS NOT NULL`,
		userID, first, last)
	if err != nil {
		return 0, fmt.Errorf("querying derived sessions: %w", err)
	}
	type derivedSession struct{ Date, SleepStart, SleepEnd time.Time }
	stored, err := pgx.CollectRows(rows, pgx.RowToStructByPos[derivedSession])
	if err != nil {
		return 0, fmt.Errorf("scanning derived sessions: %w", err)
	}

	var removed int
	for _, s := range stored {
		if produced[s.Date] || !slices.ContainsFunc(stages, func(st models.SleepStageRow) bool {
			return st.StartTime.Before(s.SleepEnd) && st.EndTime.After(s.SleepStart)
		}) {
			continue
		}
		// The metric first: when the second statement fails, the session is
		// still there and the next run removes both.
		if _, err := db.Pool.Exec(ctx,
			`DELETE FROM health_metrics
			 WHERE user_id = $1 AND metric_name = 'sleep_analysis' AND source = $2 AND time = $3`,
			userID, derivedSleepSource, s.Date.Add(12*time.Hour)); err != nil {
			return removed, fmt.Errorf("removing stale sleep_analysis metric: %w", err)
		}
		if _, err := db.Pool.Exec(ctx,
			`DELETE FROM sleep_sessions WHERE user_id = $1 AND date = $2 AND derived`,
			userID, s.Date); err != nil {
			return removed, fmt.Errorf("removing stale session: %w", err)
		}
		removed++
	}
	return removed, nil
}
