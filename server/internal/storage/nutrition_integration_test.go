//go:build integration

package storage

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
)

const nutritionTestUser = 4253

func nutritionTestDB(t *testing.T, rows ...models.HealthMetricRow) *DB {
	t.Helper()
	db := aggTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DELETE FROM health_metrics WHERE user_id = $1`, nutritionTestUser); err != nil {
		t.Fatalf("clearing rows: %v", err)
	}
	if _, err := db.InsertHealthMetrics(ctx, rows); err != nil {
		t.Fatalf("inserting: %v", err)
	}
	return db
}

func intake(t *testing.T, at, metric, source string, value float64) models.HealthMetricRow {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatal(err)
	}
	units := "g"
	if metric == "dietary_energy_consumed" {
		units = "kcal"
	}
	return models.HealthMetricRow{
		Time: ts, UserID: nutritionTestUser, MetricName: metric, Source: source, Units: units, Qty: qty(value),
	}
}

func nutritionDays(t *testing.T, db *DB, start, end, tz string) map[string]NutritionDay {
	t.Helper()
	from, err := time.Parse(time.DateOnly, start)
	if err != nil {
		t.Fatal(err)
	}
	to, err := time.Parse(time.DateOnly, end)
	if err != nil {
		t.Fatal(err)
	}
	days, err := db.GetNutritionDays(context.Background(), nutritionTestUser, from, to, tz)
	if err != nil {
		t.Fatalf("GetNutritionDays: %v", err)
	}
	byDate := map[string]NutritionDay{}
	for _, d := range days {
		byDate[d.Date] = d
	}
	return byDate
}

func wantIntake(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %v", what, deref(got), want)
	}
}

func deref(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// TestNutritionDaysFollowTheLocalDay catches a day that is cut at midnight UTC,
// or at a fixed offset that is wrong on one side of a clock change. Berlin goes
// from UTC+1 to UTC+2 on 2026-03-29, so that day starts at 23:00Z and ends at
// 22:00Z.
func TestNutritionDaysFollowTheLocalDay(t *testing.T) {
	const kcal = "dietary_energy_consumed"
	db := nutritionTestDB(t,
		intake(t, "2026-03-28T22:59:00Z", kcal, "", 1),
		intake(t, "2026-03-28T23:00:00Z", kcal, "", 10),
		intake(t, "2026-03-29T21:59:00Z", kcal, "", 100),
		intake(t, "2026-03-29T22:00:00Z", kcal, "", 1000),
	)
	berlin := nutritionDays(t, db, "2026-03-28", "2026-03-30", "Europe/Berlin")
	wantIntake(t, "Berlin 28 March", berlin["2026-03-28"].EnergyKcal, 1)
	wantIntake(t, "Berlin 29 March", berlin["2026-03-29"].EnergyKcal, 110)
	wantIntake(t, "Berlin 30 March", berlin["2026-03-30"].EnergyKcal, 1000)

	// UTC+14 is the largest offset: its 29 March starts at 10:00Z the day before.
	kiritimati := nutritionDays(t, db, "2026-03-29", "2026-03-30", "Pacific/Kiritimati")
	wantIntake(t, "Kiritimati 29 March", kiritimati["2026-03-29"].EnergyKcal, 11)
	wantIntake(t, "Kiritimati 30 March", kiritimati["2026-03-30"].EnergyKcal, 1100)
}

// TestNutritionDaysKeepMissingApartFromZero catches an unrecorded day or
// nutrient that is reported as 0, and a recorded 0 that is reported as missing.
func TestNutritionDaysKeepMissingApartFromZero(t *testing.T) {
	db := nutritionTestDB(t,
		intake(t, "2026-03-01T12:00:00Z", "dietary_energy_consumed", "", 700),
		intake(t, "2026-03-01T12:00:00Z", "dietary_fat_total", "", 0),
		intake(t, "2026-03-03T12:00:00Z", "dietary_protein", "", 30),
		intake(t, "2026-03-03T12:00:00Z", "dietary_carbohydrates", "", 40),
	)
	days := nutritionDays(t, db, "2026-03-01", "2026-03-03", "UTC")
	if len(days) != 3 {
		t.Fatalf("%d days, want every day of the range: %v", len(days), days)
	}
	wantIntake(t, "energy", days["2026-03-01"].EnergyKcal, 700)
	wantIntake(t, "recorded zero fat", days["2026-03-01"].Fat, 0)
	if got := days["2026-03-01"].Protein; got != nil {
		t.Errorf("unrecorded protein = %v, want nil", *got)
	}
	if got := days["2026-03-02"]; got != (NutritionDay{Date: "2026-03-02"}) {
		t.Errorf("day without a record = %+v, want nil fields", got)
	}
	wantIntake(t, "protein", days["2026-03-03"].Protein, 30)
	wantIntake(t, "carbohydrates", days["2026-03-03"].Carbohydrates, 40)
}

// TestNutritionDaysUseOneSourcePerLocalDay catches two sources being added up
// within a local day. The meals of 1 March in Berlin fall on two UTC days, and
// a UTC partition picks a winner for each of them.
func TestNutritionDaysUseOneSourcePerLocalDay(t *testing.T) {
	const protein = "dietary_protein"
	db := nutritionTestDB(t,
		intake(t, "2026-02-28T23:30:00Z", protein, "a_tracker", 20),
		intake(t, "2026-03-01T12:00:00Z", protein, "b_tracker", 50),
	)
	days := nutritionDays(t, db, "2026-03-01", "2026-03-01", "Europe/Berlin")
	got := days["2026-03-01"].Protein
	if got == nil || (*got != 20 && *got != 50) {
		t.Fatalf("protein = %v, want the rows of one source (20 or 50)", deref(got))
	}
}

// TestNutritionDaysConvertStoredUnits catches rows in two units being added up
// as they are, and a unit without a known factor being shown as grams.
func TestNutritionDaysConvertStoredUnits(t *testing.T) {
	in := func(units string, row models.HealthMetricRow) models.HealthMetricRow {
		row.Units = units
		return row
	}
	db := nutritionTestDB(t,
		in("g", intake(t, "2026-03-01T08:00:00Z", "dietary_protein", "", 10)),
		in("mg", intake(t, "2026-03-01T12:00:00Z", "dietary_protein", "", 500)),
		in("kcal", intake(t, "2026-03-01T08:00:00Z", "dietary_energy_consumed", "", 100)),
		in("kJ", intake(t, "2026-03-01T12:00:00Z", "dietary_energy_consumed", "", 418.4)),
		in("cup", intake(t, "2026-03-02T12:00:00Z", "dietary_protein", "", 2)),
	)
	days := nutritionDays(t, db, "2026-03-01", "2026-03-02", "UTC")
	for what, v := range map[string]struct {
		got  *float64
		want float64
	}{
		"protein": {days["2026-03-01"].Protein, 10.5},
		"energy":  {days["2026-03-01"].EnergyKcal, 200},
	} {
		if v.got == nil || math.Abs(*v.got-v.want) > 1e-6 {
			t.Errorf("%s = %v, want %v", what, deref(v.got), v.want)
		}
	}
	if got := days["2026-03-02"].Protein; got != nil {
		t.Errorf("protein in an unsupported unit = %v, want nil", *got)
	}
}
