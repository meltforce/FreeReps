//go:build integration

// FillWorkoutHeartRateFromMetrics is SQL over two tables, and what it has to get
// right is the aggregation: Oura records a 5-second burst while a workout is
// running and returns to sparse sampling afterwards, so an average over
// samples reports the sampling rate as much as the heart rate. Against the real
// session of 2026-09-21 the two readings are 98.32 and 96.16. A unit test over
// the query string would prove the shape and none of that.
//
// Run with:
//
//	FREEREPS_TEST_DSN=postgres://user:pass@host:port/db?sslmode=disable \
//	  go test -tags integration ./internal/storage/
package storage

import (
	"context"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/google/uuid"
)

const hrTestUser = 4243

func hrTestDB(t *testing.T) *DB {
	t.Helper()
	db := aggTestDB(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`DELETE FROM workout_heart_rate WHERE user_id = $1`,
		`DELETE FROM workouts WHERE user_id = $1`,
		`DELETE FROM health_metrics WHERE user_id = $1`,
	} {
		if _, err := db.Pool.Exec(ctx, stmt, hrTestUser); err != nil {
			t.Fatalf("clearing rows: %v", err)
		}
	}
	return db
}

func hrSample(t time.Time, source string, bpm float64) models.HealthMetricRow {
	return models.HealthMetricRow{
		Time: t, UserID: hrTestUser, MetricName: "heart_rate",
		Source: source, Units: "count/min", Qty: qty(bpm),
	}
}

func hrWorkout(t *testing.T, db *DB, start, end time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.InsertWorkout(context.Background(), models.WorkoutRow{
		ID: id, UserID: hrTestUser, Name: "Yoga", Source: "Oura",
		StartTime: start, EndTime: end,
	}); err != nil {
		t.Fatalf("inserting workout: %v", err)
	}
	return id
}

// TestDerivedHeartRateAveragesMinutesNotSamples is the regression test for the
// reading a dense burst produces: twelve samples in one minute and one sample in
// each of two later minutes give 111.43 over the samples and 80 over the
// minutes. It also covers the two exclusions — a sample outside the interval and
// a sample of another source — because both would otherwise land in the series
// of a workout they do not belong to.
func TestDerivedHeartRateAveragesMinutesNotSamples(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()

	start := time.Date(2026, 9, 21, 10, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	id := hrWorkout(t, db, start, end)

	var rows []models.HealthMetricRow
	for i := 0; i < 12; i++ { // the burst: 5-second cadence within one minute
		rows = append(rows, hrSample(start.Add(time.Duration(i*5)*time.Second), "Oura", 120))
	}
	rows = append(rows,
		hrSample(start.Add(10*time.Minute), "Oura", 60),
		hrSample(start.Add(20*time.Minute), "Oura", 60),
		hrSample(start.Add(35*time.Minute), "Oura", 200), // after the workout
		hrSample(start.Add(5*time.Minute), "", 200),      // another source
	)
	insert(t, db, rows)

	n, err := db.FillWorkoutHeartRateFromMetrics(ctx, hrTestUser, id, "Oura", start, end)
	if err != nil {
		t.Fatalf("deriving heart rate: %v", err)
	}
	if n != 3 {
		t.Fatalf("inserted %d minute rows, want 3", n)
	}

	detail, err := db.GetWorkout(ctx, id, hrTestUser)
	if err != nil {
		t.Fatalf("reading workout: %v", err)
	}
	if len(detail.HeartRateData) != 3 {
		t.Fatalf("workout carries %d heart rate rows, want 3", len(detail.HeartRateData))
	}
	if detail.AvgHeartRate == nil || !nearly(*detail.AvgHeartRate, 80) {
		t.Errorf("avg_heart_rate = %v, want 80 — an average over samples would be 111.43", detail.AvgHeartRate)
	}
	if detail.MinHeartRate == nil || !nearly(*detail.MinHeartRate, 60) {
		t.Errorf("min_heart_rate = %v, want 60", detail.MinHeartRate)
	}
	if detail.MaxHeartRate == nil || !nearly(*detail.MaxHeartRate, 120) {
		t.Errorf("max_heart_rate = %v, want 120 — 200 lies outside the interval and in another source", detail.MaxHeartRate)
	}
}

// TestDerivedHeartRateIsIdempotent covers the sync re-reading the same days: the
// second cycle over a workout must add no row and must leave the summary where
// the first put it.
func TestDerivedHeartRateIsIdempotent(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()

	start := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Minute)
	id := hrWorkout(t, db, start, end)
	insert(t, db, []models.HealthMetricRow{
		hrSample(start, "Oura", 100),
		hrSample(start.Add(time.Minute), "Oura", 110),
	})

	if _, err := db.FillWorkoutHeartRateFromMetrics(ctx, hrTestUser, id, "Oura", start, end); err != nil {
		t.Fatalf("first run: %v", err)
	}
	n, err := db.FillWorkoutHeartRateFromMetrics(ctx, hrTestUser, id, "Oura", start, end)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if n != 0 {
		t.Errorf("second run inserted %d rows, want 0", n)
	}

	detail, err := db.GetWorkout(ctx, id, hrTestUser)
	if err != nil {
		t.Fatalf("reading workout: %v", err)
	}
	if detail.AvgHeartRate == nil || !nearly(*detail.AvgHeartRate, 105) {
		t.Errorf("avg_heart_rate = %v, want 105", detail.AvgHeartRate)
	}
}

// TestDerivedHeartRateLeavesAWorkoutWithoutSamplesAlone guards the summary: a
// workout whose interval carries no sample of that source must keep the empty
// summary rather than receive one computed from nothing.
func TestDerivedHeartRateLeavesAWorkoutWithoutSamplesAlone(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()

	start := time.Date(2026, 9, 21, 14, 0, 0, 0, time.UTC)
	end := start.Add(20 * time.Minute)
	id := hrWorkout(t, db, start, end)

	n, err := db.FillWorkoutHeartRateFromMetrics(ctx, hrTestUser, id, "Oura", start, end)
	if err != nil {
		t.Fatalf("deriving heart rate: %v", err)
	}
	if n != 0 {
		t.Errorf("inserted %d rows although no sample lies in the interval, want 0", n)
	}

	detail, err := db.GetWorkout(ctx, id, hrTestUser)
	if err != nil {
		t.Fatalf("reading workout: %v", err)
	}
	if detail.AvgHeartRate != nil {
		t.Errorf("avg_heart_rate = %v, want none", *detail.AvgHeartRate)
	}
}

// TestInsertWorkoutHeartRateBeyondOneStatement covers a series whose row count
// exceeds what one INSERT can carry: 8 parameters per row against the 65535
// ceiling allow 8191 rows. The 2.2.0 demo seed passed 9000 and failed with
// "extended protocol limited to 65535 parameters", and the ingest path passes a
// workout's whole series in one call.
func TestInsertWorkoutHeartRateBeyondOneStatement(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()

	start := time.Date(2026, 9, 21, 6, 0, 0, 0, time.UTC)
	const samples = 9000 // one per second, 2.5 hours
	id := hrWorkout(t, db, start, start.Add(samples*time.Second))

	bpm := 120.0
	rows := make([]models.WorkoutHRRow, samples)
	for i := range rows {
		rows[i] = models.WorkoutHRRow{
			Time: start.Add(time.Duration(i) * time.Second), WorkoutID: id, UserID: hrTestUser,
			MinBPM: &bpm, AvgBPM: &bpm, MaxBPM: &bpm, Source: "Apple Watch",
		}
	}

	n, err := db.InsertWorkoutHeartRate(ctx, rows)
	if err != nil {
		t.Fatalf("inserting %d rows: %v", samples, err)
	}
	if n != samples {
		t.Fatalf("inserted %d rows, want %d", n, samples)
	}
}

// TestMissingHeartRateSummaryIsFilled covers a full re-sync of history: the
// workout row already exists without heart rate, the minutes arrive with the
// second delivery, and InsertWorkout keeps the first row. The summary was left
// NULL for every such workout (https://github.com/meltforce/FreeReps/issues/5).
// A summary that is already set must not be replaced.
func TestMissingHeartRateSummaryIsFilled(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()

	start := time.Date(2026, 9, 21, 10, 0, 0, 0, time.UTC)
	empty := hrWorkout(t, db, start, start.Add(30*time.Minute))
	set := hrWorkout(t, db, start.Add(time.Hour), start.Add(90*time.Minute))
	if _, err := db.Pool.Exec(ctx,
		`UPDATE workouts SET avg_heart_rate = 140, min_heart_rate = 100, max_heart_rate = 170 WHERE id = $1`, set); err != nil {
		t.Fatalf("setting summary: %v", err)
	}

	minute := func(id uuid.UUID, at time.Time, lo, avg, hi float64) models.WorkoutHRRow {
		return models.WorkoutHRRow{Time: at, WorkoutID: id, UserID: hrTestUser, MinBPM: &lo, AvgBPM: &avg, MaxBPM: &hi, Source: ""}
	}
	if _, err := db.InsertWorkoutHeartRate(ctx, []models.WorkoutHRRow{
		minute(empty, start, 90, 100, 110),
		minute(empty, start.Add(time.Minute), 110, 120, 150),
		minute(set, start.Add(time.Hour), 60, 70, 80),
	}); err != nil {
		t.Fatalf("inserting minutes: %v", err)
	}
	for _, id := range []uuid.UUID{empty, set} {
		if err := db.FillMissingWorkoutHeartRateSummary(ctx, hrTestUser, id); err != nil {
			t.Fatalf("filling summary: %v", err)
		}
	}

	for _, c := range []struct {
		id            uuid.UUID
		avg, min, max float64
	}{{empty, 110, 90, 150}, {set, 140, 100, 170}} {
		var avg, lo, hi float64
		if err := db.Pool.QueryRow(ctx,
			`SELECT avg_heart_rate, min_heart_rate, max_heart_rate FROM workouts WHERE id = $1`, c.id).Scan(&avg, &lo, &hi); err != nil {
			t.Fatalf("reading summary: %v", err)
		}
		if avg != c.avg || lo != c.min || hi != c.max {
			t.Errorf("workout %s: avg/min/max = %v/%v/%v, want %v/%v/%v", c.id, avg, lo, hi, c.avg, c.min, c.max)
		}
	}
}
