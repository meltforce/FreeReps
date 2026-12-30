-- WHOOP API integration: sleep totals per night.

-- Per-user WHOOP application credentials and OAuth2 tokens. client_id and
-- client_secret come from the user's own app in the WHOOP developer dashboard;
-- a row can exist with credentials only. last_sync is the start of the last
-- complete sync and NULL until the full history was read once.
CREATE TABLE IF NOT EXISTS whoop_tokens (
    user_id       INTEGER     NOT NULL PRIMARY KEY,
    client_id     TEXT        NOT NULL DEFAULT '',
    client_secret TEXT        NOT NULL DEFAULT '',
    access_token  TEXT        NOT NULL DEFAULT '',
    refresh_token TEXT        NOT NULL DEFAULT '',
    token_type    TEXT        NOT NULL DEFAULT 'Bearer',
    expires_at    TIMESTAMPTZ NOT NULL DEFAULT '1970-01-01',
    last_sync     TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Set on a session whose source reports hours per stage but no segments
-- (storage.UpsertSummarySleepSession). Such a session gives way to any source
-- that delivers stage segments for the night. NULL for every other session.
ALTER TABLE sleep_sessions ADD COLUMN IF NOT EXISTS summary_source TEXT;
