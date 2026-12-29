-- Workout events recorded by the Apple Watch: segments (double tap), laps,
-- markers, pauses and resumes. Stored as HealthKit recorded them; nothing is
-- derived from other data.
CREATE TABLE workout_events (
    workout_id   UUID             NOT NULL REFERENCES workouts(id) ON DELETE CASCADE,
    user_id      INTEGER          NOT NULL,
    event_index  INTEGER          NOT NULL,
    event_type   TEXT             NOT NULL,
    start_time   TIMESTAMPTZ      NOT NULL,
    end_time     TIMESTAMPTZ      NOT NULL,
    duration_sec DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (workout_id, user_id, event_index)
);
