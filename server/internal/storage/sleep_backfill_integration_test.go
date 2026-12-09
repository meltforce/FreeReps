//go:build integration

package storage

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/claude/freereps/internal/models"
)

const sleepTestUser = 4251

func sleepTestDB(t *testing.T) *DB {
	t.Helper()
	db := aggTestDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`DELETE FROM sleep_stages WHERE user_id = $1`,
		`DELETE FROM sleep_sessions WHERE user_id = $1`,
		`DELETE FROM health_metrics WHERE user_id = $1`,
	} {
		if _, err := db.Pool.Exec(ctx, q, sleepTestUser); err != nil {
			t.Fatalf("clearing: %v", err)
		}
	}
	return db
}

func storedSleep(t *testing.T, db *DB) (total float64, derived bool) {
	t.Helper()
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT total_sleep, derived FROM sleep_sessions WHERE user_id = $1 AND date = $2`,
		sleepTestUser, dec(2, 0, 0)).Scan(&total, &derived); err != nil {
		t.Fatalf("reading session: %v", err)
	}
	return total, derived
}

func insertNight(t *testing.T, db *DB, rows []models.SleepStageRow) {
	t.Helper()
	for i := range rows {
		rows[i].UserID = sleepTestUser
	}
	if _, err := db.InsertSleepStages(context.Background(), rows); err != nil {
		t.Fatalf("inserting stages: %v", err)
	}
}

// The iOS app delivers a night across several requests, and the sessions are
// derived after each of them. Under ON CONFLICT DO NOTHING the session written
// after the first request kept that part of the night for good.
func TestDerivedSessionFollowsLaterStages(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	night := watchNight(1)

	insertNight(t, db, night[:2])
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	if total, derived := storedSleep(t, db); !near(total, 3.5) || !derived {
		t.Fatalf("after the first part: total = %.2f, derived = %v, want 3.5 and true", total, derived)
	}

	insertNight(t, db, night[2:])
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	if total, _ := storedSleep(t, db); !near(total, 7.5) {
		t.Fatalf("after the whole night: total = %.2f, want 7.5", total)
	}

	var metric float64
	if err := db.Pool.QueryRow(ctx,
		`SELECT qty FROM health_metrics WHERE user_id = $1 AND metric_name = 'sleep_analysis' AND source = 'FreeReps Backfill'`,
		sleepTestUser).Scan(&metric); err != nil {
		t.Fatalf("reading sleep_analysis metric: %v", err)
	}
	if !near(metric, 7.5) {
		t.Fatalf("sleep_analysis metric = %.2f, want 7.5", metric)
	}
}

// A session a source delivered as a whole is more accurate than one derived
// from stages and has to survive the backfill, also when it replaced a derived
// session of the same date.
func TestBackfillLeavesDeliveredSessionAlone(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	insertNight(t, db, watchNight(1))
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertSleepSession(ctx, models.SleepSessionRow{
		UserID: sleepTestUser, Date: dec(2, 0, 0), TotalSleep: 6.9,
		SleepStart: dec(1, 23, 0), SleepEnd: dec(2, 7, 0), InBedStart: dec(1, 23, 0), InBedEnd: dec(2, 7, 0),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	if total, derived := storedSleep(t, db); !near(total, 6.9) || derived {
		t.Fatalf("total = %.2f, derived = %v, want 6.9 and false", total, derived)
	}
}

// The rebuild after an ingest request reads only the stages around the ones
// that request carried. It has to write the same session as the full rebuild
// for the night they belong to, and leave a night outside that range alone.
func TestBoundedBackfillWritesTheChangedNightOnly(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	insertNight(t, db, watchNight(1))
	insertNight(t, db, watchNight(20))

	last := watchNight(1)[len(watchNight(1))-1]
	if err := db.BackfillSleepSessionsBetween(ctx, log, sleepTestUser, last.StartTime, last.EndTime); err != nil {
		t.Fatal(err)
	}
	if total, derived := storedSleep(t, db); !near(total, 7.5) || !derived {
		t.Fatalf("changed night: total = %.2f, derived = %v, want 7.5 and true", total, derived)
	}

	var sessions int
	if err := db.Pool.QueryRow(ctx,
		`SELECT count(*) FROM sleep_sessions WHERE user_id = $1`, sleepTestUser).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 {
		t.Fatalf("%d sessions written, want 1 — the night of the 20th is outside the range", sessions)
	}
}
