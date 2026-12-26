//go:build integration

package storage

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestTemperatureDisplayUnits catches an absolute temperature without a display
// unit, which the °F setting skips, and a °C label on stored Fahrenheit rows,
// which the °F setting would convert a second time.
func TestTemperatureDisplayUnits(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	migration, err := os.ReadFile("../../migrations/000051_temperature_units.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	check := func(metric, want string) {
		t.Helper()
		var got string
		if err := tx.QueryRow(ctx, `SELECT display_unit FROM metric_allowlist WHERE metric_name = $1`, metric).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: display_unit = %q, want %q", metric, got, want)
		}
	}
	for _, metric := range []string{
		"body_temperature", "basal_body_temperature", "apple_sleeping_wrist_temperature", "water_temperature",
	} {
		check(metric, "°C")
	}

	// The state before the migration, with Fahrenheit rows for one metric.
	if _, err := tx.Exec(ctx, `UPDATE metric_allowlist SET display_unit = ''
		WHERE metric_name IN ('basal_body_temperature', 'water_temperature')`); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2020, 1, 1, 6, 0, 0, 0, time.UTC)
	if _, err := tx.Exec(ctx, `INSERT INTO health_metrics (time, user_id, metric_name, source, units, qty)
		VALUES ($1, $2, 'basal_body_temperature', 'test', 'degF', 97.7), ($1, $2, 'water_temperature', 'test', 'degC', 21)`,
		at, hrTestUser); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	check("basal_body_temperature", "")
	check("water_temperature", "°C")
}
