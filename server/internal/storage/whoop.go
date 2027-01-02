package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/jackc/pgx/v5"
)

// WhoopToken holds per-user WHOOP application credentials and OAuth2 tokens.
// ClientID/ClientSecret belong to the user's own app in the WHOOP developer
// dashboard; the tokens are empty until the user has authorized it.
type WhoopToken struct {
	UserID       int
	ClientID     string
	ClientSecret string
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresAt    time.Time
	LastSync     *time.Time // nil until the full history was read once
	ConnectedAt  time.Time  // changes with every authorization
}

// UpsertWhoopCredentials stores or updates a user's WHOOP app credentials
// without touching existing tokens.
func (db *DB) UpsertWhoopCredentials(ctx context.Context, userID int, clientID, clientSecret string) error {
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO whoop_tokens (user_id, client_id, client_secret, updated_at)
		 VALUES ($1, $2, $3, NOW())
		 ON CONFLICT (user_id) DO UPDATE SET
		   client_id = EXCLUDED.client_id,
		   client_secret = EXCLUDED.client_secret,
		   updated_at = NOW()`,
		userID, clientID, clientSecret)
	if err != nil {
		return fmt.Errorf("upserting whoop credentials: %w", err)
	}
	return nil
}

// UpdateWhoopToken stores a new token pair next to the user's credentials. A
// missing row is an error: WHOOP rotates the refresh token, so a write that
// matched nothing would lose the only usable one without a trace.
func (db *DB) UpdateWhoopToken(ctx context.Context, tok WhoopToken) error {
	tag, err := db.Pool.Exec(ctx,
		`UPDATE whoop_tokens SET access_token = $2, refresh_token = $3, token_type = $4,
		        expires_at = $5, updated_at = NOW()
		 WHERE user_id = $1`,
		tok.UserID, tok.AccessToken, tok.RefreshToken, tok.TokenType, tok.ExpiresAt)
	if err != nil {
		return fmt.Errorf("updating whoop token: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("updating whoop token: no credentials stored for user %d", tok.UserID)
	}
	return nil
}

// ConnectWhoop stores the token pair of a new authorization. The user may have
// signed in with another WHOOP account, so the next sync reads the full history
// again, and a sync still running for the previous connection can no longer
// record itself (SetWhoopLastSync).
func (db *DB) ConnectWhoop(ctx context.Context, tok WhoopToken) error {
	tag, err := db.Pool.Exec(ctx,
		`UPDATE whoop_tokens SET access_token = $2, refresh_token = $3, token_type = $4,
		        expires_at = $5, last_sync = NULL, created_at = clock_timestamp(), updated_at = NOW()
		 WHERE user_id = $1`,
		tok.UserID, tok.AccessToken, tok.RefreshToken, tok.TokenType, tok.ExpiresAt)
	if err != nil {
		return fmt.Errorf("storing whoop connection: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("storing whoop connection: no credentials stored for user %d", tok.UserID)
	}
	return nil
}

// GetWhoopToken returns the stored credentials and tokens, or nil.
func (db *DB) GetWhoopToken(ctx context.Context, userID int) (*WhoopToken, error) {
	var tok WhoopToken
	err := db.Pool.QueryRow(ctx,
		`SELECT user_id, client_id, client_secret, access_token, refresh_token, token_type, expires_at, last_sync, created_at
		 FROM whoop_tokens WHERE user_id = $1`, userID).
		Scan(&tok.UserID, &tok.ClientID, &tok.ClientSecret, &tok.AccessToken, &tok.RefreshToken,
			&tok.TokenType, &tok.ExpiresAt, &tok.LastSync, &tok.ConnectedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting whoop token: %w", err)
	}
	return &tok, nil
}

// SetWhoopLastSync records the start of a sync that stored everything it read
// from the connection made at connectedAt. For any other connection it fails: a
// new one would skip its history.
func (db *DB) SetWhoopLastSync(ctx context.Context, userID int, connectedAt, at time.Time) error {
	tag, err := db.Pool.Exec(ctx,
		`UPDATE whoop_tokens SET last_sync = $3, updated_at = NOW() WHERE user_id = $1 AND created_at = $2`,
		userID, connectedAt, at)
	if err != nil {
		return fmt.Errorf("setting whoop last sync: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("setting whoop last sync: the connection was replaced")
	}
	return nil
}

// DeleteWhoopToken removes the credentials, tokens and sync state of a user.
func (db *DB) DeleteWhoopToken(ctx context.Context, userID int) error {
	if _, err := db.Pool.Exec(ctx, `DELETE FROM whoop_tokens WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("deleting whoop token: %w", err)
	}
	return nil
}

// ListWhoopAuthorizedUsers returns the users who completed the authorization.
func (db *DB) ListWhoopAuthorizedUsers(ctx context.Context) ([]int, error) {
	rows, err := db.Pool.Query(ctx,
		`SELECT user_id FROM whoop_tokens WHERE access_token <> '' ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("listing whoop users: %w", err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return nil, fmt.Errorf("scanning whoop users: %w", err)
	}
	return users, nil
}

// SummaryResult is what UpsertSummarySleepSession did with a night.
type SummaryResult int

const (
	SummaryStored    SummaryResult = iota // inserted or changed
	SummaryUnchanged                      // already stored with these figures
	SummaryYielded                        // another source has the night's stages
)

// UpsertSummarySleepSession stores a night from a source that reports hours
// per stage but not when each stage was, with its sleep_analysis metric.
//
// Such a night only fills in what no other source has: a session of another
// source that carries stages is left alone, because it comes with the segments
// the hypnogram draws and mixing both would show totals that do not match it.
// The reverse holds as well, so the order of arrival does not matter:
// InsertSleepSession and the session backfill replace a summary once they have
// stages for the night. This is why the source priority is not consulted.
func (db *DB) UpsertSummarySleepSession(ctx context.Context, row models.SleepSessionRow, source string) (SummaryResult, error) {
	// Not while sessions are derived: both write the session of a night and its
	// metric.
	db.sleepRebuildMu.Lock()
	defer db.sleepRebuildMu.Unlock()

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return SummaryYielded, fmt.Errorf("beginning summary session: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`INSERT INTO sleep_sessions AS s (user_id, date, total_sleep, asleep, core, deep, rem, in_bed,
		                                  sleep_start, sleep_end, in_bed_start, in_bed_end, summary_source)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		 ON CONFLICT (user_id, date) DO UPDATE SET
		   total_sleep = EXCLUDED.total_sleep, asleep = EXCLUDED.asleep, core = EXCLUDED.core,
		   deep = EXCLUDED.deep, rem = EXCLUDED.rem, in_bed = EXCLUDED.in_bed,
		   sleep_start = EXCLUDED.sleep_start, sleep_end = EXCLUDED.sleep_end,
		   in_bed_start = EXCLUDED.in_bed_start, in_bed_end = EXCLUDED.in_bed_end,
		   derived = false, summary_source = EXCLUDED.summary_source
		 WHERE (s.summary_source = EXCLUDED.summary_source
		        OR COALESCE(s.core, 0) + COALESCE(s.deep, 0) + COALESCE(s.rem, 0) = 0)
		   AND (s.total_sleep, s.core, s.deep, s.rem, s.in_bed, s.sleep_start, s.sleep_end, s.derived, s.summary_source)
		       IS DISTINCT FROM
		       (EXCLUDED.total_sleep, EXCLUDED.core, EXCLUDED.deep, EXCLUDED.rem, EXCLUDED.in_bed,
		        EXCLUDED.sleep_start, EXCLUDED.sleep_end, false, EXCLUDED.summary_source)`,
		row.UserID, row.Date, row.TotalSleep, row.Asleep, row.Core, row.Deep, row.REM, row.InBed,
		row.SleepStart, row.SleepEnd, row.InBedStart, row.InBedEnd, source)
	if err != nil {
		return SummaryYielded, fmt.Errorf("upserting summary session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var own bool
		if err := tx.QueryRow(ctx,
			`SELECT COALESCE(summary_source = $3, false) FROM sleep_sessions WHERE user_id = $1 AND date = $2`,
			row.UserID, row.Date, source).Scan(&own); err != nil {
			return SummaryYielded, fmt.Errorf("reading stored session: %w", err)
		}
		if own {
			return SummaryUnchanged, nil
		}
		return SummaryYielded, nil
	}

	// The metric of the replaced session would otherwise stay next to this one
	// and win or lose by the alphabet, as neither source is ranked. A session
	// without stages comes from these two.
	noon := row.Date.Add(12 * time.Hour)
	for _, replaced := range []string{derivedSleepSource, AggregatedSleepSource} {
		if err := deleteSleepMetric(ctx, tx, row.UserID, row.Date, replaced); err != nil {
			return SummaryYielded, err
		}
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO health_metrics (time, user_id, metric_name, source, client, units, qty)
		 VALUES ($1, $2, 'sleep_analysis', $3, '', 'hr', $4)
		 ON CONFLICT (metric_name, source, client, time, user_id) DO UPDATE SET qty = EXCLUDED.qty`,
		noon, row.UserID, source, row.TotalSleep); err != nil {
		return SummaryYielded, fmt.Errorf("writing sleep_analysis metric: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return SummaryYielded, fmt.Errorf("committing summary session: %w", err)
	}
	return SummaryStored, nil
}

// RemoveStaleSummaries deletes the summaries of source dated from first on whose
// date is not in keep, with their metric, and returns their dates. A sleep
// whose end was corrected to another day leaves such a summary behind, and the
// night would count on both dates. Sessions of other sources stay. The caller
// derives the removed nights again, because the summary may have replaced a
// session derived from stored stages.
func (db *DB) RemoveStaleSummaries(ctx context.Context, userID int, source string, first time.Time, keep []time.Time) ([]time.Time, error) {
	db.sleepRebuildMu.Lock()
	defer db.sleepRebuildMu.Unlock()

	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("beginning removal of stale summaries: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx,
		`DELETE FROM sleep_sessions
		 WHERE user_id = $1 AND summary_source = $2 AND date >= $3::date AND date <> ALL($4::date[])
		 RETURNING date`,
		userID, source, first, keep)
	if err != nil {
		return nil, fmt.Errorf("removing stale summaries: %w", err)
	}
	removed, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("removing stale summaries: %w", err)
	}
	for _, date := range removed {
		if err := deleteSleepMetric(ctx, tx, userID, date, source); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("committing removal of stale summaries: %w", err)
	}
	return removed, nil
}

// Location is the zone whose calendar day a night is dated by.
func (db *DB) Location() *time.Location {
	if db.location == nil {
		return time.UTC
	}
	return db.location
}
