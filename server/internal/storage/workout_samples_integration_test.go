//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/google/uuid"
)

// TestWorkoutHeartRateSamples catches a workout chart that loses readings the
// database holds, mixes two sensors into one line, takes readings of another
// source or from outside the workout, or replaces the minutes with a series
// that is sparser or covers only a part of the workout.
func TestWorkoutHeartRateSamples(t *testing.T) {
	const watch, earbuds = "com.apple.health.WATCH", "com.apple.health.EARBUDS"
	start := time.Date(2026, 9, 21, 10, 0, 30, 0, time.UTC)
	end := start.Add(10 * time.Minute)

	// every returns readings of one recording at a fixed cadence.
	every := func(step time.Duration, from, to time.Time, source, bundle string, bpm float64) []models.HealthMetricRow {
		var rows []models.HealthMetricRow
		for at := from; at.Before(to); at = at.Add(step) {
			r := hrSample(at, source, bpm)
			r.Client, r.SourceBundle = "freereps_ios", bundle
			rows = append(rows, r)
		}
		return rows
	}
	join := func(parts ...[]models.HealthMetricRow) []models.HealthMetricRow {
		var all []models.HealthMetricRow
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}

	for _, tc := range []struct {
		name           string
		source, bundle string
		rows           []models.HealthMetricRow
		want           int
		wantBPM        float64
	}{
		{"every reading inside the workout", "", watch,
			every(5*time.Second, start.Add(-time.Minute), end.Add(time.Minute), "", watch, 150), 120, 150},
		{"one sensor of two", "", watch, join(
			every(5*time.Second, start, end, "", watch, 150),
			every(10*time.Second, start.Add(time.Second), end, "", earbuds, 90)), 120, 150},
		{"a complete sensor beside a denser one worn for half", "", watch, join(
			every(5*time.Second, start, end, "", watch, 150),
			every(time.Second, start.Add(500*time.Millisecond), start.Add(5*time.Minute), "", earbuds, 90)), 120, 150},
		{"Apple readings for a workout another app recorded", "Strava", "com.strava",
			every(5*time.Second, start, end, "", watch, 150), 120, 150},
		{"no Apple readings for a workout a provider's API delivered", "Oura", "",
			every(5*time.Second, start, end, "", watch, 150), 0, 0},
		{"another provider's readings are not the workout's", "", watch,
			every(5*time.Second, start, end, "Oura", "", 90), 0, 0},
		{"condensed readings", "", watch,
			every(3*time.Minute, start, end, "", watch, 150), 0, 0},
		{"readings for half of the workout", "", watch,
			every(time.Second, start, start.Add(5*time.Minute), "", watch, 150), 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := hrTestDB(t)
			ctx := context.Background()
			id := hrWorkoutFrom(t, db, tc.source, tc.bundle, start, end)
			insert(t, db, tc.rows)

			var minutes []models.WorkoutHRRow
			for i := range 10 {
				minutes = append(minutes, models.WorkoutHRRow{Time: start.Add(time.Duration(i) * time.Minute)})
			}
			got, err := db.WorkoutHeartRateSamples(ctx, id, hrTestUser, minutes)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d samples, want %d", len(got), tc.want)
			}
			for i, s := range got {
				if s.BPM != tc.wantBPM {
					t.Fatalf("sample %d is %v bpm, want %v", i, s.BPM, tc.wantBPM)
				}
				if s.Time.Before(start) || !s.Time.Before(end) || (i > 0 && !s.Time.After(got[i-1].Time)) {
					t.Fatalf("sample %d at %v is out of order or outside the workout", i, s.Time)
				}
			}
		})
	}
}

// TestWorkoutHeartRateSamplesCoverTheMinutes catches coverage compared by
// count: as many minutes of readings in another half of the workout would
// replace the half the chart already shows.
func TestWorkoutHeartRateSamplesCoverTheMinutes(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	start := time.Date(2026, 9, 21, 10, 0, 0, 0, time.UTC)
	id := hrWorkout(t, db, start, start.Add(20*time.Minute))
	var minutes []models.WorkoutHRRow
	var rows []models.HealthMetricRow
	for i := range 10 {
		minutes = append(minutes, models.WorkoutHRRow{Time: start.Add(time.Duration(i) * time.Minute)})
	}
	for at := 10 * time.Minute; at < 20*time.Minute; at += 5 * time.Second {
		rows = append(rows, hrSample(start.Add(at), "Oura", 150))
	}
	insert(t, db, rows)
	got, err := db.WorkoutHeartRateSamples(ctx, id, hrTestUser, minutes)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Errorf("got %d samples that cover none of the stored minutes, want none", len(got))
	}
}

// TestWorkoutRunningForm catches averages over samples from outside the run,
// of a second sensor, in another unit or of zeros while standing, and a figure
// reported as 0 when nothing recorded it.
func TestWorkoutRunningForm(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	start := time.Date(2026, 9, 21, 10, 0, 0, 0, time.UTC)
	run := hrWorkoutFrom(t, db, "", "com.apple.health.WATCH", start, start.Add(10*time.Minute))
	empty := hrWorkoutFrom(t, db, "", "com.apple.health.WATCH", start.Add(5*time.Hour), start.Add(6*time.Hour))

	sample := func(at time.Duration, metric, unit, bundle string, v float64) models.HealthMetricRow {
		return models.HealthMetricRow{
			Time: start.Add(at), UserID: hrTestUser, MetricName: metric, Units: unit, Qty: qty(v),
			Client: "freereps_ios", SourceBundle: bundle,
		}
	}
	const watch, pod = "com.apple.health.WATCH", "com.apple.health.POD"
	insert(t, db, []models.HealthMetricRow{
		sample(1*time.Minute, "running_power", "W", watch, 200),
		sample(2*time.Minute, "running_power", "W", watch, 300),
		sample(3*time.Minute, "running_power", "W", watch, 0),
		sample(4*time.Minute, "running_power", "W", pod, 900),
		sample(-1*time.Minute, "running_power", "W", watch, 900),
		sample(10*time.Minute, "running_power", "W", watch, 900),
		sample(1*time.Minute, "running_stride_length", "m", watch, 1.1),
		sample(2*time.Minute, "running_stride_length", "cm", watch, 110),
		sample(1*time.Minute, "running_vertical_oscillation", "cm", watch, 9),
	})

	form, err := db.WorkoutRunningForm(ctx, run, hrTestUser)
	if err != nil {
		t.Fatal(err)
	}
	if form == nil || form.Power == nil || form.StrideLength == nil || form.VerticalOscillation == nil {
		t.Fatalf("form = %+v, want power, stride and oscillation", form)
	}
	if !nearly(*form.Power, 250) || !nearly(*form.StrideLength, 1.1) || !nearly(*form.VerticalOscillation, 9) {
		t.Errorf("power %v, stride %v, oscillation %v, want 250, 1.1, 9", *form.Power, *form.StrideLength, *form.VerticalOscillation)
	}
	if form.GroundContactTime != nil {
		t.Errorf("ground contact = %v, want none", *form.GroundContactTime)
	}
	if form, err = db.WorkoutRunningForm(ctx, empty, hrTestUser); err != nil || form != nil {
		t.Errorf("a run without samples returned %+v, %v, want nothing", form, err)
	}
}

func hrWorkoutFrom(t *testing.T, db *DB, source, bundle string, start, end time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.InsertWorkout(context.Background(), models.WorkoutRow{
		ID: id, UserID: hrTestUser, Name: "Running", Source: source, SourceBundle: bundle, StartTime: start, EndTime: end,
	}); err != nil {
		t.Fatal(err)
	}
	return id
}
