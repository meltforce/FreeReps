//go:build integration

package storage

import (
	"context"
	"math"
	"os"
	"testing"
	"time"
)

// TestTemperatureMigration catches a temperature shown without a unit, which
// the °F setting then skips, and stored Fahrenheit rows left under a °C label
// or converted twice.
func TestTemperatureMigration(t *testing.T) {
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

	at := time.Date(2020, 1, 1, 6, 0, 0, 0, time.UTC)
	metrics := []string{"body_temperature", "basal_body_temperature", "apple_sleeping_wrist_temperature", "water_temperature"}
	for _, metric := range metrics {
		for source, reading := range map[string]struct {
			units string
			qty   float64
		}{"us": {"degF", 97.7}, "eu": {"°C", 36.5}} {
			if _, err := tx.Exec(ctx, `INSERT INTO health_metrics (time, user_id, metric_name, source, units, qty)
				VALUES ($1, $2, $3, $4, $5, $6)`, at, hrTestUser, metric, source, reading.units, reading.qty); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if _, err := tx.Exec(ctx, string(migration)); err != nil {
			t.Fatal(err)
		}
	}

	for _, metric := range metrics {
		var unit string
		if err := tx.QueryRow(ctx, `SELECT display_unit FROM metric_allowlist WHERE metric_name = $1`, metric).Scan(&unit); err != nil {
			t.Fatal(err)
		}
		if unit != "°C" {
			t.Errorf("%s: display_unit = %q, want °C", metric, unit)
		}
		for _, source := range []string{"us", "eu"} {
			var qty float64
			if err := tx.QueryRow(ctx, `SELECT qty, units FROM health_metrics
				WHERE metric_name = $1 AND source = $2 AND user_id = $3`, metric, source, hrTestUser).Scan(&qty, &unit); err != nil {
				t.Fatal(err)
			}
			if math.Abs(qty-36.5) > 1e-9 || unit != "°C" {
				t.Errorf("%s from %s: got %v %s, want 36.5 °C", metric, source, qty, unit)
			}
		}
	}
}
