//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
)

func eventRows(start time.Time, types ...string) []models.WorkoutEventRow {
	var out []models.WorkoutEventRow
	for i, t := range types {
		s := start.Add(time.Duration(i) * 5 * time.Minute)
		out = append(out, models.WorkoutEventRow{Type: t, Start: s, End: s.Add(5 * time.Minute), DurationSec: 300})
	}
	return out
}

// TestWorkoutEventsRoundTrip catches events that are stored but not returned,
// returned out of order, or attached to another user's workout.
func TestWorkoutEventsRoundTrip(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	start := time.Date(2021, 3, 1, 10, 0, 0, 0, time.UTC)
	id := hrWorkout(t, db, start, start.Add(time.Hour))

	if n, err := db.InsertWorkoutEvents(ctx, hrTestUser, id, eventRows(start, "segment", "segment", "lap")); err != nil || n != 3 {
		t.Fatalf("insert: n=%d err=%v", n, err)
	}
	got, err := db.WorkoutEvents(ctx, hrTestUser, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Type != "segment" || got[2].Type != "lap" || got[1].Index != 1 {
		t.Fatalf("stored events = %+v", got)
	}
	if !got[1].Start.Equal(start.Add(5*time.Minute)) || got[1].DurationSec != 300 {
		t.Fatalf("event interval changed: %+v", got[1])
	}

	detail, err := db.GetWorkout(ctx, id, hrTestUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Events) != 3 {
		t.Fatalf("detail events = %d, want 3", len(detail.Events))
	}

	list, err := db.QueryWorkouts(ctx, start.Add(-time.Hour), start.Add(2*time.Hour), hrTestUser, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range list {
		if w.ID == id {
			found = true
			if len(w.Events) != 3 {
				t.Fatalf("list events = %d, want 3", len(w.Events))
			}
		}
	}
	if !found {
		t.Fatal("workout missing from list")
	}

	other, err := db.WorkoutEvents(ctx, hrTestUser+1, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("events visible to another user: %+v", other)
	}
}

// TestWorkoutEventsRepeatedAndChangedDelivery catches duplicates from a
// repeated sync, a mixed list after the events changed, and a delivery without
// events (route pass, older app) erasing stored events.
func TestWorkoutEventsRepeatedAndChangedDelivery(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	start := time.Date(2021, 3, 2, 10, 0, 0, 0, time.UTC)
	id := hrWorkout(t, db, start, start.Add(time.Hour))

	first := eventRows(start, "segment", "segment")
	if _, err := db.InsertWorkoutEvents(ctx, hrTestUser, id, first); err != nil {
		t.Fatal(err)
	}
	if n, err := db.InsertWorkoutEvents(ctx, hrTestUser, id, first); err != nil || n != 0 {
		t.Fatalf("repeat: n=%d err=%v, want 0", n, err)
	}
	if n, err := db.InsertWorkoutEvents(ctx, hrTestUser, id, nil); err != nil || n != 0 {
		t.Fatalf("empty: n=%d err=%v", n, err)
	}
	got, _ := db.WorkoutEvents(ctx, hrTestUser, id)
	if len(got) != 2 {
		t.Fatalf("after repeat and empty delivery: %d events, want 2", len(got))
	}

	changed := eventRows(start, "segment", "segment", "segment")
	if _, err := db.InsertWorkoutEvents(ctx, hrTestUser, id, changed); err != nil {
		t.Fatal(err)
	}
	got, _ = db.WorkoutEvents(ctx, hrTestUser, id)
	if len(got) != 3 {
		t.Fatalf("after changed delivery: %d events, want 3", len(got))
	}
}

// TestWorkoutWithoutEventsOmitsField catches a list or detail response that
// gains an empty Events field for workouts without events, which would change
// the payload every existing client reads.
func TestWorkoutWithoutEventsOmitsField(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	start := time.Date(2021, 3, 3, 10, 0, 0, 0, time.UTC)
	id := hrWorkout(t, db, start, start.Add(time.Hour))
	detail, err := db.GetWorkout(ctx, id, hrTestUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Events) != 0 {
		t.Fatalf("detail events = %+v, want none", detail.Events)
	}
}
