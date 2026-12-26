package health

import "github.com/claude/freereps/internal/models"

// canonicalUnit names the unit a metric is stored in, for the metrics where
// Health Auto Export has been observed to deliver a second one.
//
// The delivered unit follows the aggregation setting of the export, not the
// metric: an aggregated export writes `active_energy` in kcal and
// `time_in_daylight` in min, an export of individual samples writes the
// HealthKit units kJ and s for the same two. On 2026-09-22 both forms stood in
// the table under one metric name, and a query summing them produced a number
// without a unit, because the aggregation in
// `internal/storage/health_metrics.go` takes `MAX(units)` and adds `qty` up
// regardless.
//
// This is deliberately not `metric_allowlist.display_unit`. That column names
// the unit a value is *shown* in — `km` for `distance_walking_running`, whose
// rows hold metres — and `display_multiplier` leads from this unit to that one.
// Changing an entry here therefore needs a migration for the multiplier.
var canonicalUnit = map[string]string{
	"active_energy":                 "kcal",
	"basal_energy_burned":           "kcal",
	"time_in_daylight":              "min",
	"walking_heart_rate_average":    "bpm",
	"distance_walking_running":      "m",
	"distance_cycling":              "m",
	"distance_swimming":             "m",
	"distance_wheelchair":           "m",
	"distance_downhill_snow_sports": "m",
	"height":                        "m",
	"weight_body_mass":              "kg",
	"lean_body_mass":                "kg",
	"dietary_energy_consumed":       "kcal",
	"dietary_protein":               "g",
	"dietary_carbohydrates":         "g",
	"dietary_fat_total":             "g",

	// Delivered in the unit of the device region. °C is what the iOS app sends.
	"body_temperature":                 "°C",
	"basal_body_temperature":           "°C",
	"apple_sleeping_wrist_temperature": "°C",
	"water_temperature":                "°C",
}

// unitFactor gives the factor from a delivered unit to the canonical one. A
// pair that is absent leaves the row untouched, so an unknown unit is stored as
// delivered rather than rescaled by a guess.
var unitFactor = map[[2]string]float64{
	{"kJ", "kcal"}:       1 / 4.184,
	{"kcal", "kJ"}:       4.184,
	{"s", "min"}:         1.0 / 60,
	{"min", "s"}:         60,
	{"count/min", "bpm"}: 1,
	{"bpm", "count/min"}: 1,
	{"km", "m"}:          1000,
	{"mi", "m"}:          1609.344,
	{"yd", "m"}:          0.9144,
	{"ft", "m"}:          0.3048,
	{"in", "m"}:          0.0254,
	{"cm", "m"}:          0.01,
	{"lb", "kg"}:         0.45359237,
	{"lbs", "kg"}:        0.45359237,
	{"mg", "g"}:          0.001,
	{"kg", "g"}:          1000,
	{"oz", "g"}:          28.349523125,
	{"degC", "°C"}:       1,
	{"degF", "°C"}:       1 / 1.8,
	{"°F", "°C"}:         1 / 1.8,
}

// unitZero is the reading in the delivered unit that stands for zero in the
// canonical one. It is subtracted before the factor applies. A pair that is
// absent shares its zero.
var unitZero = map[[2]string]float64{
	{"degF", "°C"}: 32,
	{"°F", "°C"}:   32,
}

// workoutQuantity returns a workout quantity in the unit workouts are stored in:
// energy in kcal, elevation in m. Queries sum workout energy without reading its
// unit, and elevation has no unit column. Any other unit is kept as delivered.
func workoutQuantity(q *models.Quantity) (*float64, string) {
	if q == nil {
		return nil, ""
	}
	v := q.Qty
	switch q.Units {
	case "kJ":
		v *= unitFactor[[2]string{"kJ", "kcal"}]
		return &v, "kcal"
	case "ft":
		v *= unitFactor[[2]string{"ft", "m"}]
		return &v, "m"
	}
	return &v, q.Units
}

// normalizeUnits rewrites a row into the canonical unit of its metric and
// reports whether it did. A metric without a canonical unit, a row that already
// carries it, and a pair with no known factor are all left alone; the caller
// logs the last case, because it marks a unit the export has not sent before.
func normalizeUnits(row *models.HealthMetricRow) (converted, unknown bool) {
	want, ok := canonicalUnit[row.MetricName]
	if !ok || row.Units == want {
		return false, false
	}
	pair := [2]string{row.Units, want}
	factor, ok := unitFactor[pair]
	if !ok {
		return false, true
	}
	for _, v := range []*float64{row.Qty, row.MinVal, row.AvgVal, row.MaxVal} {
		if v != nil {
			*v = (*v - unitZero[pair]) * factor
		}
	}
	row.Units = want
	return true, false
}
