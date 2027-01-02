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
	sources, start, end, err := db.workoutSampleWindow(ctx, workoutID, userID)
	if err != nil {
		return nil, err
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
	for rows.Next() {
		var r recording
		var s HeartRateSample
		if err := rows.Scan(&s.Time, &s.BPM, &r.source, &r.client, &r.bundle); err != nil {
			return nil, fmt.Errorf("scanning workout heart rate sample: %w", err)
		}
		series[r] = append(series[r], s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading workout heart rate samples: %w", err)
	}

	// Minutes are counted on both sides, because workout_heart_rate may hold
	// more than one row for a minute.
	minute := func(t time.Time) int { return int(t.Sub(start) / time.Minute) }
	want := map[int]bool{}
	for _, r := range stored {
		want[minute(r.Time)] = true
	}
	usable := func(samples []HeartRateSample) bool {
		covered := map[int]bool{}
		for _, s := range samples {
			if m := minute(s.Time); want[m] {
				covered[m] = true
			}
		}
		return len(samples) >= minSamplesPerMinute*len(want) &&
			float64(len(covered)) >= minSampleCoverage*float64(len(want))
	}
	// Checked per recording: earbuds worn for half of a workout may hold more
	// readings than the watch that recorded all of it.
	var best []HeartRateSample
	for _, samples := range series {
		if len(samples) > len(best) && usable(samples) {
			best = samples
		}
	}
	return best, nil
}

// workoutSampleWindow returns where a workout's samples lie in health_metrics:
// the sources that may have recorded them and the workout's times. Callers pass
// the times as parameters, so that the planner opens only the chunks the
// workout lies in.
func (db *DB) workoutSampleWindow(ctx context.Context, workoutID uuid.UUID, userID int) (sources []string, start, end time.Time, err error) {
	var source, bundle string
	if err = db.Pool.QueryRow(ctx,
		`SELECT source, source_bundle, start_time, end_time FROM workouts WHERE id = $1 AND user_id = $2`,
		workoutID, userID).Scan(&source, &bundle, &start, &end); err != nil {
		return nil, start, end, fmt.Errorf("reading the sample window of a workout: %w", err)
	}
	sources = []string{source}
	if bundle != "" && source != "" {
		sources = append(sources, "")
	}
	return sources, start, end, nil
}

// RunningForm holds averages over a run. A figure nothing recorded is nil.
type RunningForm struct {
	Power               *float64 `json:",omitempty"` // W
	StrideLength        *float64 `json:",omitempty"` // m
	GroundContactTime   *float64 `json:",omitempty"` // ms
	VerticalOscillation *float64 `json:",omitempty"` // cm
}

// WorkoutRunningForm averages the running metrics recorded during a workout,
// nil when there are none.
//
// Each figure comes from one recording, the one with the most samples: a watch
// and a foot pod disagree on ground contact by more than a training block
// changes it. Samples in a unit other than the one the field is named for are
// left out, because these metrics have no canonical unit at ingest.
func (db *DB) WorkoutRunningForm(ctx context.Context, workoutID uuid.UUID, userID int) (*RunningForm, error) {
	sources, start, end, err := db.workoutSampleWindow(ctx, workoutID, userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.Pool.Query(ctx,
		`SELECT DISTINCT ON (metric_name) metric_name, AVG(qty)
		 FROM health_metrics
		 WHERE user_id = $1 AND source = ANY($2) AND time >= $3 AND time < $4 AND qty > 0
		   AND metric_name IN ('running_power', 'running_stride_length',
		                       'running_ground_contact_time', 'running_vertical_oscillation')
		   AND (metric_name, units) IN (('running_power', 'W'), ('running_stride_length', 'm'),
		                                ('running_ground_contact_time', 'ms'), ('running_vertical_oscillation', 'cm'))
		 GROUP BY metric_name, source, client, source_bundle
		 ORDER BY metric_name, COUNT(*) DESC, source, client, source_bundle`,
		userID, sources, start, end)
	if err != nil {
		return nil, fmt.Errorf("querying running form: %w", err)
	}
	defer rows.Close()

	var form RunningForm
	fields := map[string]**float64{
		"running_power":                &form.Power,
		"running_stride_length":        &form.StrideLength,
		"running_ground_contact_time":  &form.GroundContactTime,
		"running_vertical_oscillation": &form.VerticalOscillation,
	}
	for rows.Next() {
		var name string
		var avg float64
		if err := rows.Scan(&name, &avg); err != nil {
			return nil, fmt.Errorf("scanning running form: %w", err)
		}
		*fields[name] = &avg
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading running form: %w", err)
	}
	if form == (RunningForm{}) {
		return nil, nil
	}
	return &form, nil
}
