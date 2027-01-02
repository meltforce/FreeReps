//go:build integration

package storage

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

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
	if _, err := db.InsertSleepSession(ctx, models.SleepSessionRow{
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

// sleepByDate reads the sessions and the sleep_analysis metrics of the test
// user, keyed by date.
func sleepByDate(t *testing.T, db *DB) (sessions, metrics map[string]float64) {
	t.Helper()
	read := func(q string) map[string]float64 {
		rows, err := db.Pool.Query(context.Background(), q, sleepTestUser)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]float64{}
		for rows.Next() {
			var date string
			var v float64
			if err := rows.Scan(&date, &v); err != nil {
				t.Fatal(err)
			}
			got[date] = v
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return got
	}
	return read(`SELECT date::text, total_sleep FROM sleep_sessions WHERE user_id = $1`),
		read(`SELECT (time AT TIME ZONE 'UTC')::date::text, qty FROM health_metrics WHERE user_id = $1 AND metric_name = 'sleep_analysis'`)
}

func wantSleep(t *testing.T, db *DB, want map[string]float64) {
	t.Helper()
	sessions, metrics := sleepByDate(t, db)
	for name, got := range map[string]map[string]float64{"sessions": sessions, "sleep_analysis": metrics} {
		if len(got) != len(want) {
			t.Errorf("%s = %v, want %v", name, got, want)
			continue
		}
		for date, v := range want {
			if g, ok := got[date]; !ok || !near(g, v) {
				t.Errorf("%s = %v, want %v", name, got, want)
				break
			}
		}
	}
}

// The iOS app splits a night across requests. When the first part ends before
// midnight, its session is dated a day earlier than the whole night and stayed
// next to it, so the hours before midnight counted twice (GitHub issue 10).
func TestSessionThatMovedToAnotherDateIsRemoved(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	evening := stageRow("", "Core", dec(1, 21, 0), dec(1, 23, 30))

	for name, rest := range map[string]models.SleepStageRow{
		"second part starts before midnight": stageRow("", "Core", dec(1, 23, 30), dec(2, 5, 0)),
		"second part starts after midnight":  stageRow("", "Core", dec(2, 0, 30), dec(2, 6, 0)),
		"second part starts 5 hours later":   stageRow("", "Core", dec(2, 4, 30), dec(2, 10, 0)),
	} {
		t.Run(name, func(t *testing.T) {
			db := sleepTestDB(t)
			for _, part := range []models.SleepStageRow{evening, rest} {
				insertNight(t, db, []models.SleepStageRow{part})
				if err := db.BackfillSleepSessionsBetween(context.Background(), log, sleepTestUser, part.StartTime, part.EndTime); err != nil {
					t.Fatal(err)
				}
			}
			wantSleep(t, db, map[string]float64{"2026-12-02": 8})
		})
	}
}

// A changed zone moves nights to another date. The rebuild at server start has
// to leave one row per night, and the sessions a source delivered as a whole.
func TestChangedZoneMovesTheDerivedSessions(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}

	// 23:00 to 07:00 in Tokyo, ending on the morning of the 6th there.
	insertNight(t, db, []models.SleepStageRow{stageRow("", "Core", dec(5, 14, 0), dec(5, 22, 0))})
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	wantSleep(t, db, map[string]float64{"2026-12-05": 8})

	if _, err := db.InsertSleepSession(ctx, models.SleepSessionRow{
		UserID: sleepTestUser, Date: dec(3, 0, 0), TotalSleep: 6.9,
		SleepStart: dec(2, 23, 0), SleepEnd: dec(3, 7, 0), InBedStart: dec(2, 23, 0), InBedEnd: dec(3, 7, 0),
	}); err != nil {
		t.Fatal(err)
	}

	db.SetLocation(tokyo)
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	sessions, metrics := sleepByDate(t, db)
	if len(sessions) != 2 || !near(sessions["2026-12-06"], 8) || !near(sessions["2026-12-03"], 6.9) {
		t.Errorf("sessions = %v, want the night on 2026-12-06 and the delivered one on 2026-12-03", sessions)
	}
	if len(metrics) != 1 || !near(metrics["2026-12-06"], 8) {
		t.Errorf("sleep_analysis = %v, want 8 on 2026-12-06 only", metrics)
	}
}

// A database can hold derived sessions whose stages are gone. They cannot be
// derived again, so a rebuild that does not produce them has to keep them.
func TestSessionWithoutStagesIsKept(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	insertNight(t, db, watchNight(1))
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM sleep_stages WHERE user_id = $1`, sleepTestUser); err != nil {
		t.Fatal(err)
	}

	night := watchNight(2)
	insertNight(t, db, night)
	if err := db.BackfillSleepSessionsBetween(ctx, log, sleepTestUser, night[0].StartTime, night[len(night)-1].EndTime); err != nil {
		t.Fatal(err)
	}
	if err := db.BackfillSleepSessions(ctx, log); err != nil {
		t.Fatal(err)
	}
	wantSleep(t, db, map[string]float64{"2026-12-02": 7.5, "2026-12-03": 7.5})
}
