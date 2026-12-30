-- Garmin sync over the Personal API: credentials, sync state and one row per
-- activity. Wire format and rules: server/specs/garmin-api.md.

-- One row per user. Garmin does not report a key's expiry, so key_expires_on is
-- the date the user entered; the alert watcher warns ahead of it.
CREATE TABLE garmin_credentials (
    user_id        INTEGER     NOT NULL PRIMARY KEY REFERENCES users(id),
    api_key        TEXT        NOT NULL,
    key_expires_on DATE        NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- backfill_done_at is NULL until one cycle has worked through the whole activity
-- list; later cycles list only the last days.
CREATE TABLE garmin_sync_state (
    user_id          INTEGER     NOT NULL PRIMARY KEY REFERENCES users(id),
    backfill_done_at TIMESTAMPTZ,
    last_sync_at     TIMESTAMPTZ NOT NULL
);

-- One row per Garmin activity the sync has handled, which is what lets an
-- interrupted backfill resume. It survives a disconnect.
--
-- status: imported (own workout row), merged (added to a workout of another
-- source), skipped (not a single run), pending (failed, tried again), failed
-- (given up).
-- workout_id: the workout holding the run. has_hr and has_route say that the
-- series of that workout are Garmin's; other sources then add no points to them.
-- fit: the original file, kept so that later versions can read laps and workout
-- steps from it without downloading the history again.
CREATE TABLE garmin_activities (
    user_id     INTEGER     NOT NULL REFERENCES users(id),
    activity_id BIGINT      NOT NULL,
    status      TEXT        NOT NULL,
    workout_id  UUID,
    has_hr      BOOLEAN     NOT NULL DEFAULT FALSE,
    has_route   BOOLEAN     NOT NULL DEFAULT FALSE,
    attempts    INTEGER     NOT NULL DEFAULT 0,
    reason      TEXT        NOT NULL DEFAULT '',
    fit         BYTEA,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, activity_id)
);

CREATE INDEX idx_garmin_activities_workout ON garmin_activities (workout_id);
