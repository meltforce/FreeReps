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
			id := uuid.New()
			if _, err := db.InsertWorkout(ctx, models.WorkoutRow{
				ID: id, UserID: hrTestUser, Name: "Running", Source: tc.source, SourceBundle: tc.bundle,
				StartTime: start, EndTime: end,
			}); err != nil {
				t.Fatal(err)
			}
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
