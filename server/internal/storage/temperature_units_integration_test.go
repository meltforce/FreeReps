//go:build integration

package storage

import (
	"context"
	"testing"
)

// TestTemperatureDisplayUnits catches an absolute temperature without a display
// unit: the dashboard shows a bare number and the °F setting skips it.
func TestTemperatureDisplayUnits(t *testing.T) {
	db := aggTestDB(t)
	for _, metric := range []string{
		"body_temperature", "basal_body_temperature", "apple_sleeping_wrist_temperature", "water_temperature",
	} {
		var unit string
		if err := db.Pool.QueryRow(context.Background(),
			`SELECT display_unit FROM metric_allowlist WHERE metric_name = $1`, metric).Scan(&unit); err != nil {
			t.Fatal(err)
		}
		if unit != "°C" {
			t.Errorf("%s: display_unit = %q, want °C", metric, unit)
		}
	}
}
