package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// GarminSource is the source name of workouts and series the Garmin sync stores.
const GarminSource = "Garmin"

// runName is the canonical name of a run (ingest.NormalizeWorkoutName).
const runName = "Running"

// States of a garmin_activities row; see migration 000052.
const (
	GarminImported = "imported"
	GarminMerged   = "merged"
	GarminSkipped  = "skipped"
	GarminPending  = "pending"
	GarminFailed   = "failed"
)

// garminMinOverlap is the share of the longer of two runs that both must cover
// to count as one run recorded twice. Measured against the longer one, so that a
// short run inside a long recording stays a run of its own.
const garminMinOverlap = 0.8

// garminSparseHR is the average spacing of heart rate samples above which a
// stored series is replaced by Garmin's. Garmin Connect writes only the highest
// and lowest value of a run into Apple Health, and the Oura sync derives single
// minutes; an Apple Watch series, also one aggregated per minute, is denser.
const garminSparseHR = 90 * time.Second

// GarminCredentials holds a user's Personal API key.
type GarminCredentials struct {
	UserID       int
	APIKey       string
	KeyExpiresOn time.Time
	// Generation changes with every save, also when the user disconnects and
	// enters the same key again.
	Generation time.Time
}

// GarminSyncState says when the last cycle ended and whether the whole activity
// list has been worked through once.
type GarminSyncState struct {
	BackfillDone bool
	LastSyncAt   time.Time
}

// UpsertGarminCredentials stores or replaces a user's Personal API key.
func (db *DB) UpsertGarminCredentials(ctx context.Context, userID int, apiKey string, expiresOn time.Time) error {
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO garmin_credentials (user_id, api_key, key_expires_on)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (user_id) DO UPDATE SET
		   api_key = EXCLUDED.api_key,
		   key_expires_on = EXCLUDED.key_expires_on,
		   updated_at = NOW()`,
		userID, apiKey, expiresOn)
	if err != nil {
		return fmt.Errorf("upserting garmin credentials: %w", err)
	}
	return nil
}

// GetGarminCredentials returns a user's credentials, or (nil, nil) if none are stored.
func (db *DB) GetGarminCredentials(ctx context.Context, userID int) (*GarminCredentials, error) {
	var c GarminCredentials
	err := db.Pool.QueryRow(ctx,
		`SELECT user_id, api_key, key_expires_on, updated_at FROM garmin_credentials WHERE user_id = $1`, userID).
		Scan(&c.UserID, &c.APIKey, &c.KeyExpiresOn, &c.Generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting garmin credentials: %w", err)
	}
	return &c, nil
}

// DeleteGarminCredentials removes a user's key and sync state. The activity rows
// stay, so connecting again does not download the history a second time.
func (db *DB) DeleteGarminCredentials(ctx context.Context, userID int) error {
	return pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		// The credentials go first: their row lock makes a CompleteGarminSync
		// under way finish before the state is deleted, or find no key.
		if _, err := tx.Exec(ctx, `DELETE FROM garmin_credentials WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("deleting garmin credentials: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM garmin_sync_state WHERE user_id = $1`, userID); err != nil {
			return fmt.Errorf("deleting garmin sync state: %w", err)
		}
		return nil
	})
}

// GarminKeyExpiries returns the expiry date of every stored key by user.
func (db *DB) GarminKeyExpiries(ctx context.Context) (map[int]time.Time, error) {
	rows, err := db.Pool.Query(ctx, `SELECT user_id, key_expires_on FROM garmin_credentials`)
	if err != nil {
		return nil, fmt.Errorf("listing garmin keys: %w", err)
	}
	defer rows.Close()

	out := map[int]time.Time{}
	for rows.Next() {
		var uid int
		var on time.Time
		if err := rows.Scan(&uid, &on); err != nil {
			return nil, fmt.Errorf("scanning garmin key: %w", err)
		}
		out[uid] = on
	}
	return out, rows.Err()
}

// GetGarminSyncState returns a user's sync state, or (nil, nil) before the first
// completed cycle.
func (db *DB) GetGarminSyncState(ctx context.Context, userID int) (*GarminSyncState, error) {
	var s GarminSyncState
	err := db.Pool.QueryRow(ctx,
		`SELECT backfill_done_at IS NOT NULL, last_sync_at FROM garmin_sync_state WHERE user_id = $1`, userID).
		Scan(&s.BackfillDone, &s.LastSyncAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting garmin sync state: %w", err)
	}
	return &s, nil
}

// CompleteGarminSync records a cycle that worked through its whole list. It
// writes nothing and returns false when the credentials the cycle ran with have
// been removed or replaced: the next connection has to list the whole history.
func (db *DB) CompleteGarminSync(ctx context.Context, creds *GarminCredentials, at time.Time) (bool, error) {
	tag, err := db.Pool.Exec(ctx,
		`INSERT INTO garmin_sync_state (user_id, backfill_done_at, last_sync_at)
		 SELECT user_id, $2, $2 FROM garmin_credentials WHERE user_id = $1 AND updated_at = $3
		 FOR SHARE
		 ON CONFLICT (user_id) DO UPDATE SET
		   backfill_done_at = COALESCE(garmin_sync_state.backfill_done_at, EXCLUDED.backfill_done_at),
		   last_sync_at = EXCLUDED.last_sync_at`,
		creds.UserID, at, creds.Generation)
	if err != nil {
		return false, fmt.Errorf("saving garmin sync state: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GarminActivityStates returns the state of every activity the sync has handled.
func (db *DB) GarminActivityStates(ctx context.Context, userID int) (map[int64]string, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT activity_id, status FROM garmin_activities WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing garmin activities: %w", err)
	}
	defer rows.Close()

	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, fmt.Errorf("scanning garmin activity: %w", err)
		}
		out[id] = status
	}
	return out, rows.Err()
}

// SkipGarminActivity records an activity that is not imported and not tried again.
func (db *DB) SkipGarminActivity(ctx context.Context, userID int, activityID int64, reason string) error {
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO garmin_activities (user_id, activity_id, status, reason)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (user_id, activity_id) DO UPDATE SET
		   status = EXCLUDED.status, reason = EXCLUDED.reason, updated_at = NOW()`,
		userID, activityID, GarminSkipped, reason)
	if err != nil {
		return fmt.Errorf("recording skipped garmin activity: %w", err)
	}
	return nil
}

// FailGarminActivity counts one failed attempt. The activity stays pending until
// it has failed maxAttempts times.
func (db *DB) FailGarminActivity(ctx context.Context, userID int, activityID int64, reason string, maxAttempts int) error {
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO garmin_activities (user_id, activity_id, status, attempts, reason)
		 VALUES ($1, $2, CASE WHEN 1 >= $4::int THEN 'failed' ELSE 'pending' END, 1, $3)
		 ON CONFLICT (user_id, activity_id) DO UPDATE SET
		   attempts = garmin_activities.attempts + 1,
		   status = CASE WHEN garmin_activities.attempts + 1 >= $4::int THEN 'failed' ELSE 'pending' END,
		   reason = EXCLUDED.reason, updated_at = NOW()`,
		userID, activityID, reason, maxAttempts)
	if err != nil {
		return fmt.Errorf("recording failed garmin activity: %w", err)
	}
	return nil
}

// GarminRun is one run as the sync hands it over. The rows' WorkoutID is set on
// storing.
type GarminRun struct {
	ActivityID int64
	Workout    models.WorkoutRow
	HeartRate  []models.WorkoutHRRow
	Route      []models.WorkoutRouteRow
	FIT        []byte
}

// overlapSQL is the shared part of two intervals as a fraction of the longer
// one, for the workouts row w and the interval $2 to $3.
const overlapSQL = `EXTRACT(EPOCH FROM LEAST(w.end_time, $3::timestamptz) - GREATEST(w.start_time, $2::timestamptz))
	/ GREATEST(EXTRACT(EPOCH FROM w.end_time - w.start_time), EXTRACT(EPOCH FROM $3::timestamptz - $2::timestamptz), 1)`

// StoreGarminRun stores a run and returns GarminImported or GarminMerged.
//
// A run another source already delivered is merged: no second row, because the
// training statistics count every row and the workout list hides a duplicate
// only when both start in the same 5-minute window. The existing workout keeps
// what it has; missing summary fields, a missing route and a missing or sparse
// heart rate series (garminSparseHR) come from Garmin. With several candidates
// the source priority decides, which is the row the list shows.
func (db *DB) StoreGarminRun(ctx context.Context, userID int, run GarminRun) (string, error) {
	priority := sourcePriorityCaseSQL(db.ResolveSourcePriority(ctx, userID, "activity"))
	w := run.Workout
	status := GarminImported

	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := lockWorkouts(ctx, tx, userID); err != nil {
			return err
		}
		target := w.ID
		hr, route := len(run.HeartRate) > 0, len(run.Route) > 0

		var exStart, exEnd time.Time
		err := tx.QueryRow(ctx, fmt.Sprintf(
			`SELECT w.id, w.start_time, w.end_time FROM workouts w
			  WHERE w.user_id = $1 AND w.name = '%s' AND w.source <> '%s'
			    AND w.start_time < $3 AND w.end_time > $2 AND %s >= %g
			  ORDER BY %s, %s DESC, w.id LIMIT 1`,
			runName, GarminSource, overlapSQL, garminMinOverlap, priority, overlapSQL),
			userID, w.StartTime, w.EndTime).Scan(&target, &exStart, &exEnd)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if _, err := insertWorkout(ctx, tx, w); err != nil {
				return err
			}
		case err != nil:
			return fmt.Errorf("looking up an existing run: %w", err)
		default:
			status = GarminMerged
			if hr, route, err = mergeGarminRun(ctx, tx, userID, target, exStart, exEnd, run); err != nil {
				return err
			}
		}

		if hr {
			for i := range run.HeartRate {
				run.HeartRate[i].WorkoutID = target
			}
			if _, err := insertWorkoutHeartRate(ctx, tx, run.HeartRate); err != nil {
				return err
			}
		}
		if route {
			for i := range run.Route {
				run.Route[i].WorkoutID = target
			}
			if _, err := insertWorkoutRoutes(ctx, tx, run.Route); err != nil {
				return err
			}
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO garmin_activities (user_id, activity_id, status, workout_id, has_hr, has_route, fit)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)
			 ON CONFLICT (user_id, activity_id) DO UPDATE SET
			   status = EXCLUDED.status, workout_id = EXCLUDED.workout_id,
			   has_hr = EXCLUDED.has_hr, has_route = EXCLUDED.has_route,
			   fit = EXCLUDED.fit, reason = '', updated_at = NOW()`,
			userID, run.ActivityID, status, target, hr, route, run.FIT)
		if err != nil {
			return fmt.Errorf("recording garmin activity: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("storing garmin run %d: %w", run.ActivityID, err)
	}
	return status, nil
}

// mergeGarminRun fills the gaps of an existing workout and reports which of the
// two series the caller has to insert.
func mergeGarminRun(ctx context.Context, tx pgx.Tx, userID int, id uuid.UUID, start, end time.Time, run GarminRun) (hr, route bool, err error) {
	// The time bounds keep each statement to the chunks of that workout.
	from, to := start.Add(-time.Hour), end.Add(time.Hour)

	var hrCount int64
	var hasRoute bool
	if err := tx.QueryRow(ctx,
		`SELECT (SELECT count(*) FROM workout_heart_rate
		          WHERE workout_id = $1 AND user_id = $2 AND time BETWEEN $3 AND $4),
		        EXISTS (SELECT 1 FROM workout_routes
		          WHERE workout_id = $1 AND user_id = $2 AND time BETWEEN $3 AND $4)`,
		id, userID, from, to).Scan(&hrCount, &hasRoute); err != nil {
		return false, false, fmt.Errorf("reading the series of workout %s: %w", id, err)
	}
	sparse := time.Duration(hrCount)*garminSparseHR < end.Sub(start)
	hr = sparse && int64(len(run.HeartRate)) > hrCount
	route = !hasRoute && len(run.Route) > 0

	if hr && hrCount > 0 {
		if _, err := tx.Exec(ctx,
			`DELETE FROM workout_heart_rate
			  WHERE workout_id = $1 AND user_id = $2 AND time BETWEEN $3 AND $4`,
			id, userID, from, to); err != nil {
			return false, false, fmt.Errorf("replacing the heart rate of workout %s: %w", id, err)
		}
	}

	// The heart rate summary follows the series: replaced with it, filled in
	// otherwise. Distance and energy move together with their unit.
	w := run.Workout
	if _, err := tx.Exec(ctx,
		`UPDATE workouts SET
		   avg_heart_rate = CASE WHEN $3 THEN COALESCE($4, avg_heart_rate) ELSE COALESCE(avg_heart_rate, $4) END,
		   max_heart_rate = CASE WHEN $3 THEN COALESCE($5, max_heart_rate) ELSE COALESCE(max_heart_rate, $5) END,
		   min_heart_rate = CASE WHEN $3 THEN COALESCE($6, min_heart_rate) ELSE COALESCE(min_heart_rate, $6) END,
		   distance_units = CASE WHEN distance IS NULL AND $7::float8 IS NOT NULL THEN $8 ELSE distance_units END,
		   distance = COALESCE(distance, $7),
		   total_energy_units = CASE WHEN total_energy IS NULL AND $9::float8 IS NOT NULL THEN $10 ELSE total_energy_units END,
		   total_energy = COALESCE(total_energy, $9),
		   elevation_up = COALESCE(elevation_up, $11),
		   elevation_down = COALESCE(elevation_down, $12)
		 WHERE id = $1 AND user_id = $2`,
		id, userID, hr, w.AvgHeartRate, w.MaxHeartRate, w.MinHeartRate,
		w.Distance, w.DistanceUnits, w.TotalEnergy, w.TotalEnergyUnits,
		w.ElevationUp, w.ElevationDown); err != nil {
		return false, false, fmt.Errorf("filling workout %s: %w", id, err)
	}
	return hr, route, nil
}

// workoutLockClass is the first key of the advisory lock; the second is the user.
const workoutLockClass = 9211

// lockWorkouts serializes, per user and until the transaction ends, the writers
// that look for a run of another source before they store their own. Without it
// two sources find nothing at the same moment and both store the run, or both
// add points to one series.
func lockWorkouts(ctx context.Context, tx pgx.Tx, userID int) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, $2::int)`, workoutLockClass, userID); err != nil {
		return fmt.Errorf("locking the workouts of user %d: %w", userID, err)
	}
	return nil
}

// StoreWorkout inserts a workout of a source other than Garmin, unless the
// Garmin sync already stored it as a run. It returns the id of the row that
// holds the workout, whether that is Garmin's, and whether a row was inserted.
func (db *DB) StoreWorkout(ctx context.Context, row models.WorkoutRow) (id uuid.UUID, garmin, inserted bool, err error) {
	id = row.ID
	err = pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := lockWorkouts(ctx, tx, row.UserID); err != nil {
			return err
		}
		twin, found, err := garminTwin(ctx, tx, row)
		if err != nil {
			return err
		}
		if found {
			id, garmin = twin, true
			return nil
		}
		inserted, err = insertWorkout(ctx, tx, row)
		return err
	})
	return id, garmin, inserted, err
}

// AddWorkoutHeartRate inserts points of a source other than Garmin into the
// series of one workout, and none when the series is Garmin's.
func (db *DB) AddWorkoutHeartRate(ctx context.Context, userID int, workoutID uuid.UUID, rows []models.WorkoutHRRow) (n int64, err error) {
	err = pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := lockWorkouts(ctx, tx, userID); err != nil {
			return err
		}
		garmin, _, err := garminSeries(ctx, tx, userID, workoutID)
		if err != nil || garmin {
			return err
		}
		n, err = insertWorkoutHeartRate(ctx, tx, rows)
		return err
	})
	return n, err
}

// AddWorkoutRoute is AddWorkoutHeartRate for the route.
func (db *DB) AddWorkoutRoute(ctx context.Context, userID int, workoutID uuid.UUID, rows []models.WorkoutRouteRow) (n int64, err error) {
	err = pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		if err := lockWorkouts(ctx, tx, userID); err != nil {
			return err
		}
		_, garmin, err := garminSeries(ctx, tx, userID, workoutID)
		if err != nil || garmin {
			return err
		}
		n, err = insertWorkoutRoutes(ctx, tx, rows)
		return err
	})
	return n, err
}

// garminTwin returns the row that holds a Garmin run for a workout another source
// now delivers, whether Garmin's own or one the run was merged into. It reports none for other sports, and none when a workout of
// this id is stored already.
func garminTwin(ctx context.Context, tx pgx.Tx, w models.WorkoutRow) (uuid.UUID, bool, error) {
	if w.Name != runName {
		return uuid.Nil, false, nil
	}
	var twin uuid.UUID
	err := tx.QueryRow(ctx, fmt.Sprintf(
		`SELECT w.id FROM workouts w
		  WHERE w.user_id = $1 AND w.name = '%s'
		    AND EXISTS (SELECT 1 FROM garmin_activities g WHERE g.workout_id = w.id AND g.user_id = w.user_id)
		    AND w.start_time < $3 AND w.end_time > $2 AND %s >= %g
		    AND NOT EXISTS (SELECT 1 FROM workouts x WHERE x.id = $4)
		  ORDER BY %s DESC, w.id LIMIT 1`,
		runName, overlapSQL, garminMinOverlap, overlapSQL),
		w.UserID, w.StartTime, w.EndTime, w.ID).Scan(&twin)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("finding the garmin run of a workout: %w", err)
	}
	return twin, true, nil
}

// garminSeries reports whether the heart rate series and the route of a workout
// are Garmin's. Points of another recording would interleave with them.
func garminSeries(ctx context.Context, tx pgx.Tx, userID int, workoutID uuid.UUID) (hr, route bool, err error) {
	err = tx.QueryRow(ctx,
		`SELECT COALESCE(bool_or(has_hr), FALSE), COALESCE(bool_or(has_route), FALSE)
		   FROM garmin_activities WHERE workout_id = $1 AND user_id = $2`,
		workoutID, userID).Scan(&hr, &route)
	if err != nil {
		return false, false, fmt.Errorf("reading the garmin series of a workout: %w", err)
	}
	return hr, route, nil
}
