package storage

import (
	"context"
	"fmt"

	"github.com/claude/freereps/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// InsertWorkoutEvents stores the events of one workout. A repeated delivery of
// the same list writes nothing new. A delivery whose list differs from the
// stored one (another length, or another type or time at one index) replaces
// the stored list, so the rows always describe one delivery rather than a mix
// of two. An empty list leaves stored events alone: the route pass of the iOS
// app and older app versions send workouts without events.
func (db *DB) InsertWorkoutEvents(ctx context.Context, userID int, workoutID uuid.UUID, events []models.WorkoutEventRow) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("beginning workout events transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx,
		`SELECT event_type, start_time, end_time, duration_sec
		 FROM workout_events
		 WHERE workout_id = $1 AND user_id = $2
		 ORDER BY event_index`,
		workoutID, userID)
	if err != nil {
		return 0, fmt.Errorf("reading workout events: %w", err)
	}
	stored, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (models.WorkoutEventRow, error) {
		var e models.WorkoutEventRow
		err := r.Scan(&e.Type, &e.Start, &e.End, &e.DurationSec)
		return e, err
	})
	if err != nil {
		return 0, fmt.Errorf("scanning workout events: %w", err)
	}

	if len(stored) > 0 {
		same := len(stored) == len(events)
		for i := 0; same && i < len(stored); i++ {
			s, e := stored[i], events[i]
			same = s.Type == e.Type && s.Start.Equal(e.Start) && s.End.Equal(e.End) && s.DurationSec == e.DurationSec
		}
		if same {
			return 0, nil
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM workout_events WHERE workout_id = $1 AND user_id = $2`,
			workoutID, userID); err != nil {
			return 0, fmt.Errorf("replacing workout events: %w", err)
		}
	}

	var inserted int64
	for i, e := range events {
		if _, err := tx.Exec(ctx,
			`INSERT INTO workout_events (workout_id, user_id, event_index, event_type, start_time, end_time, duration_sec)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			workoutID, userID, i, e.Type, e.Start, e.End, e.DurationSec); err != nil {
			return 0, fmt.Errorf("inserting workout event %d: %w", i, err)
		}
		inserted++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing workout events: %w", err)
	}
	return inserted, nil
}

// WorkoutEvents returns the stored events of one workout in recorded order.
func (db *DB) WorkoutEvents(ctx context.Context, userID int, workoutID uuid.UUID) ([]models.WorkoutEventRow, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT event_index, event_type, start_time, end_time, duration_sec
		 FROM workout_events
		 WHERE workout_id = $1 AND user_id = $2
		 ORDER BY event_index`,
		workoutID, userID)
	if err != nil {
		return nil, fmt.Errorf("querying workout events: %w", err)
	}
	return pgx.CollectRows(rows, scanWorkoutEvent)
}

func scanWorkoutEvent(r pgx.CollectableRow) (models.WorkoutEventRow, error) {
	var e models.WorkoutEventRow
	err := r.Scan(&e.Index, &e.Type, &e.Start, &e.End, &e.DurationSec)
	return e, err
}

// attachWorkoutEvents fills Events on every listed workout that has stored
// events, in one query for the whole list.
func (db *DB) attachWorkoutEvents(ctx context.Context, userID int, workouts []models.WorkoutRow) error {
	if len(workouts) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(workouts))
	for i, w := range workouts {
		ids[i] = w.ID
	}
	rows, err := db.Pool.Query(ctx,
		`SELECT workout_id, event_index, event_type, start_time, end_time, duration_sec
		 FROM workout_events
		 WHERE user_id = $1 AND workout_id = ANY($2)
		 ORDER BY workout_id, event_index`,
		userID, ids)
	if err != nil {
		return fmt.Errorf("querying workout events: %w", err)
	}
	defer rows.Close()

	byWorkout := map[uuid.UUID][]models.WorkoutEventRow{}
	for rows.Next() {
		var id uuid.UUID
		var e models.WorkoutEventRow
		if err := rows.Scan(&id, &e.Index, &e.Type, &e.Start, &e.End, &e.DurationSec); err != nil {
			return fmt.Errorf("scanning workout events: %w", err)
		}
		byWorkout[id] = append(byWorkout[id], e)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range workouts {
		workouts[i].Events = byWorkout[workouts[i].ID]
	}
	return nil
}
