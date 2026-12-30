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

func summaryNight() models.SleepSessionRow {
	return models.SleepSessionRow{
		UserID: sleepTestUser, Date: dec(2, 0, 0), TotalSleep: 7, Asleep: 7, Core: 4, Deep: 1, REM: 2, InBed: 8,
		SleepStart: dec(1, 23, 0), SleepEnd: dec(2, 7, 0), InBedStart: dec(1, 23, 0), InBedEnd: dec(2, 7, 0),
	}
}

func deepSleep(t *testing.T, db *DB) float64 {
	t.Helper()
	var deep float64
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT deep FROM sleep_sessions WHERE user_id = $1 AND date = $2`, sleepTestUser, dec(2, 0, 0)).Scan(&deep); err != nil {
		t.Fatal(err)
	}
	return deep
}

func upsertSummary(t *testing.T, db *DB, row models.SleepSessionRow, want SummaryResult) {
	t.Helper()
	got, err := db.UpsertSummarySleepSession(context.Background(), row, "WHOOP")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("result = %d, want %d", got, want)
	}
}

// Catches the reported defect coming back: Apple Health carries a WHOOP night
// as "Asleep" without stages, and the session derived from it has to take the
// stage totals and keep them when the same samples are read again. The night
// must also not appear twice in sleep_analysis.
func TestSummaryFillsANightWithoutStages(t *testing.T) {
	db := sleepTestDB(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	insertNight(t, db, []models.SleepStageRow{stageRow("WHOOP", "Asleep", dec(1, 23, 0), dec(2, 7, 0))})
	if err := db.BackfillSleepSessions(context.Background(), log); err != nil {
		t.Fatal(err)
	}

	upsertSummary(t, db, summaryNight(), SummaryStored)
	upsertSummary(t, db, summaryNight(), SummaryUnchanged)
	if err := db.BackfillSleepSessions(context.Background(), log); err != nil {
		t.Fatal(err)
	}
	if deep := deepSleep(t, db); !near(deep, 1) {
		t.Errorf("deep = %.2f after the backfill, want 1", deep)
	}

	corrected := summaryNight()
	corrected.Deep, corrected.TotalSleep = 1.5, 7.5
	upsertSummary(t, db, corrected, SummaryStored)
	var rows int
	var qty float64
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*), max(qty) FROM health_metrics WHERE user_id = $1 AND metric_name = 'sleep_analysis'`,
		sleepTestUser).Scan(&rows, &qty); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || !near(qty, 7.5) {
		t.Errorf("%d sleep_analysis rows, newest %.2f; want one of 7.5", rows, qty)
	}
}

// sleepMetricSources lists the sources of the stored sleep_analysis rows.
func sleepMetricSources(t *testing.T, db *DB) string {
	t.Helper()
	var sources string
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT COALESCE(string_agg(source, ',' ORDER BY source), '') FROM health_metrics
		 WHERE user_id = $1 AND metric_name = 'sleep_analysis'`, sleepTestUser).Scan(&sources); err != nil {
		t.Fatal(err)
	}
	return sources
}

// Catches WHOOP totals over an Apple Watch hypnogram, in both orders of
// arrival, and the WHOOP total staying in the metric charts after the watch
// replaced the night.
func TestSummaryYieldsToStages(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, summaryFirst := range []bool{true, false} {
		db := sleepTestDB(t)
		if summaryFirst {
			upsertSummary(t, db, summaryNight(), SummaryStored)
		}
		insertNight(t, db, watchNight(1))
		if err := db.BackfillSleepSessions(context.Background(), log); err != nil {
			t.Fatal(err)
		}
		upsertSummary(t, db, summaryNight(), SummaryYielded)
		if total, derived := storedSleep(t, db); !near(total, 7.5) || !derived {
			t.Errorf("summary first %v: total %.2f, derived %v; want the watch's 7.5", summaryFirst, total, derived)
		}
		if got := sleepMetricSources(t, db); got != derivedSleepSource {
			t.Errorf("summary first %v: sleep_analysis from %q, want only %q", summaryFirst, got, derivedSleepSource)
		}
	}
}

// Catches a delivered session without stages (Health Auto Export forwarding the
// WHOOP night) zeroing the totals, and one with stages (Oura) being kept out or
// overwritten.
func TestSummaryAndDeliveredSessions(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	upsertSummary(t, db, summaryNight(), SummaryStored)

	bare := summaryNight()
	bare.Core, bare.Deep, bare.REM = 0, 0, 0
	if _, err := db.InsertSleepSession(ctx, bare); err != nil {
		t.Fatal(err)
	}
	if deep := deepSleep(t, db); !near(deep, 1) {
		t.Errorf("deep = %.2f after a session without stages, want 1", deep)
	}

	oura := summaryNight()
	oura.Deep = 2
	if _, err := db.InsertSleepSession(ctx, oura); err != nil {
		t.Fatal(err)
	}
	upsertSummary(t, db, summaryNight(), SummaryYielded)
	if deep := deepSleep(t, db); !near(deep, 2) {
		t.Errorf("deep = %.2f, want Oura's 2", deep)
	}
	if got := sleepMetricSources(t, db); got != "" {
		t.Errorf("sleep_analysis of %q outlived its session", got)
	}
}

// Catches the removal of moved nights taking a night that is still at WHOOP,
// one before the fetched range, or one of another source.
func TestRemoveStaleSummaries(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	for day := 2; day <= 5; day++ {
		row := summaryNight()
		row.Date = dec(day, 0, 0)
		if day == 5 {
			if _, err := db.InsertSleepSession(ctx, row); err != nil {
				t.Fatal(err)
			}
			continue
		}
		upsertSummary(t, db, row, SummaryStored)
	}
	removed, err := db.RemoveStaleSummaries(ctx, sleepTestUser, "WHOOP", dec(3, 0, 0), []time.Time{dec(3, 0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || !removed[0].Equal(dec(4, 0, 0)) {
		t.Errorf("removed %v, want only the 4th", removed)
	}
	if got := sleepMetricSources(t, db); got != "WHOOP,WHOOP" {
		t.Errorf("sleep_analysis from %q, want the two kept nights", got)
	}
}
