package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/google/uuid"
)

// HeartRateSample is one heart rate reading inside a workout.
type HeartRateSample struct {
	Time time.Time
	BPM  float64
}

const (
	// A sample series replaces the minute series only from this many readings
	// per minute on.
	minSamplesPerMinute = 2
	// The share of the minute series the samples have to cover. Below it the
	// chart would lose a part of the workout the minutes do show.
	minSampleCoverage = 0.9
)

// WorkoutHeartRateSamples returns the individual heart rate readings of a
// workout, or nil where the minutes in workout_heart_rate are the better series.
//
// The iOS app sends a workout's heart rate per minute and, separately, every
// reading as a heart_rate metric. The readings are returned beside the minutes
// and never written into workout_heart_rate: the zone shares and the observed
// maximum count its rows, and a second cadence in that table would weight some
// workouts twelvefold and move the zone edges of all of them.
//
// Only one recording is returned, never a mix: two sensors worn at once would
// draw a zigzag between their readings. A recording is one source, client and
// bundle. Candidates are the workout's own source and, for a workout that came
// out of HealthKit, Apple Health, which are the sources the app reads for the
// minutes as well.
//
// HealthKit condenses the readings of old workouts into series, of which the
// app sends one value each. Those are sparser than the minutes, and nil is
// returned for them.
func (db *DB) WorkoutHeartRateSamples(ctx context.Context, workoutID uuid.UUID, userID int, stored []models.WorkoutHRRow) ([]HeartRateSample, error) {
	if len(stored) == 0 {
		return nil, nil
	}
	// The workout is read first and its times are passed as parameters, so that
	// the planner opens only the chunks of health_metrics the workout lies in.
	var source, bundle string
	var start, end time.Time
	if err := db.Pool.QueryRow(ctx,
		`SELECT source, source_bundle, start_time, end_time FROM workouts WHERE id = $1 AND user_id = $2`,
		workoutID, userID).Scan(&source, &bundle, &start, &end); err != nil {
		return nil, fmt.Errorf("reading workout for its heart rate samples: %w", err)
	}
	sources := []string{source}
	if bundle != "" && source != "" {
		sources = append(sources, "")
	}

	rows, err := db.Pool.Query(ctx,
		`SELECT time, COALESCE(qty, avg_val), source, client, source_bundle
		 FROM health_metrics
		 WHERE user_id = $1 AND metric_name = 'heart_rate' AND source = ANY($2)
		   AND time >= $3 AND time < $4
		   AND COALESCE(qty, avg_val) IS NOT NULL
		 ORDER BY time`,
		userID, sources, start, end)
	if err != nil {
		return nil, fmt.Errorf("querying workout heart rate samples: %w", err)
	}
	defer rows.Close()

	type recording struct{ source, client, bundle string }
	series := map[recording][]HeartRateSample{}
	var best recording
	for rows.Next() {
		var r recording
		var s HeartRateSample
		if err := rows.Scan(&s.Time, &s.BPM, &r.source, &r.client, &r.bundle); err != nil {
			return nil, fmt.Errorf("scanning workout heart rate sample: %w", err)
		}
		series[r] = append(series[r], s)
		if len(series[r]) > len(series[best]) {
			best = r
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading workout heart rate samples: %w", err)
	}

	// Minutes are counted on both sides, because workout_heart_rate may hold
	// more than one row for a minute.
	minute := func(t time.Time) int { return int(t.Sub(start) / time.Minute) }
	samples := series[best]
	covered, want := map[int]bool{}, map[int]bool{}
	for _, s := range samples {
		covered[minute(s.Time)] = true
	}
	both := 0
	for _, r := range stored {
		m := minute(r.Time)
		if !want[m] && covered[m] {
			both++
		}
		want[m] = true
	}
	if len(samples) < minSamplesPerMinute*len(want) ||
		float64(both) < minSampleCoverage*float64(len(want)) {
		return nil, nil
	}
	return samples, nil
}
