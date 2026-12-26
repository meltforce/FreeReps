//go:build integration

package storage

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestTemperatureDisplayUnits catches a temperature shown without a unit, which
// the °F setting then skips, and Fahrenheit rows labelled as Celsius.
func TestTemperatureDisplayUnits(t *testing.T) {
	db := hrTestDB(t)
	ctx := context.Background()
	migration, err := os.ReadFile("../../migrations/000051_temperature_display_units.up.sql")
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
	check("basal_body_temperature", "°C")
	check("water_temperature", "°C")

	if _, err := tx.Exec(ctx, `INSERT INTO health_metrics (time, user_id, metric_name, source, units, qty)
		VALUES ($1, $2, 'basal_body_temperature', 'test', 'degF', 97.7)`,
		time.Date(2020, 1, 1, 6, 0, 0, 0, time.UTC), hrTestUser); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	check("basal_body_temperature", "°F")
	check("water_temperature", "°C")
}
