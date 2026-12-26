//go:build integration

package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/jackc/pgx/v5"
)

// TestMergedWorkoutDetails catches a list ID that fails on reload, a lookup
// across accounts, or a nearby session leaking into the exercise list.
func TestMergedWorkoutDetails(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	cleanup := func() {
		if _, err := db.Pool.Exec(ctx, `DELETE FROM workout_sets WHERE user_id=$1`, hrTestUser); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	start := time.Date(2020, 1, 1, 10, 0, 0, 0, time.UTC)
	recorded := hrWorkout(t, db, start, start.Add(time.Hour))
	var sets []models.WorkoutSetRow
	for i, source := range []string{"Alpha Progression", "Hevy", "openGym", "demo"} {
		sets = append(sets, models.WorkoutSetRow{
			UserID: hrTestUser, Source: source, ExternalID: "session-" + source,
			SessionName: source, SessionDate: start.Add(4*time.Hour + time.Duration(i)*time.Minute),
			SessionDuration: "0:30 hr", ExerciseName: "exercise-" + source, ExerciseNumber: 1, SetNumber: 1, Reps: 5,
		})
	}
	if _, err := db.InsertWorkoutSets(ctx, sets); err != nil {
		t.Fatal(err)
	}
	list, err := db.QueryWorkoutsMerged(ctx, start, start.AddDate(0, 0, 1), hrTestUser, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 || list[4].ID != recorded {
		t.Fatalf("want four synthetic sessions before the stored workout, got %v", list)
	}
	for _, w := range list {
		detail, err := db.GetWorkout(ctx, w.ID, hrTestUser)
		if err != nil {
			t.Fatal(err)
		}
		if detail.ID != w.ID || detail.Name != w.Name || detail.AlphaSessionName != w.AlphaSessionName {
			t.Fatalf("wrong detail for %s", w.ID)
		}
		if _, err := db.GetWorkout(ctx, w.ID, hrTestUser+1); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("foreign workout returned %v", err)
		}
		if w.ID == recorded {
			continue
		}
		rows, err := db.SetsForWorkout(ctx, detail)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].ExerciseName != "exercise-"+w.Source {
			t.Fatalf("wrong exercises for %s: %v", w.Source, rows)
		}
	}
}
