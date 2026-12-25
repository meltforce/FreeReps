//go:build integration

package health

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
)

// TestWorkoutUnitsSurviveRedelivery guards against converting twice: Health Auto
// Export resends a fixed window, so the same kJ workout arrives again and again.
// raw_json has to keep the delivered value, because migration 48 relies on it.
func TestWorkoutUnitsSurviveRedelivery(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DELETE FROM workouts WHERE user_id = $1`, sleepTestUser); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	id := uuid.NewString()
	for range 2 {
		if _, err := p.Ingest(ctx, metricPayload(t, `{"data":{"workouts":[{"id":"`+id+`","name":"Running",
		  "start":"2026-10-01 08:00:00 +0000","end":"2026-10-01 09:00:00 +0000","duration":3600,
		  "activeEnergyBurned":{"qty":418.4,"units":"kJ"},"elevationUp":{"qty":100,"units":"ft"}}]}}`), sleepTestUser); err != nil {
			t.Fatalf("ingest: %v", err)
		}
	}
	var energy, elevation, rawQty float64
	var units string
	if err := db.Pool.QueryRow(ctx, `SELECT active_energy_burned, active_energy_units, elevation_up,
		(raw_json->'activeEnergyBurned'->>'qty')::float8 FROM workouts WHERE user_id = $1`, sleepTestUser).
		Scan(&energy, &units, &elevation, &rawQty); err != nil {
		t.Fatal(err)
	}
	if energy < 99.99 || energy > 100.01 || units != "kcal" || elevation < 30.47 || elevation > 30.49 || rawQty != 418.4 {
		t.Errorf("energy %v %s, elevation %v, raw %v; want 100 kcal, 30.48, 418.4", energy, units, elevation, rawQty)
	}
}
