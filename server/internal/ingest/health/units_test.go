package health

import (
	"math"
	"testing"

	"github.com/claude/freereps/internal/models"
)

func f(v float64) *float64 { return &v }

func TestNormalizeUnits(t *testing.T) {
	tests := []struct {
		name      string
		row       models.HealthMetricRow
		wantQty   float64
		wantUnits string
		converted bool
		unknown   bool
	}{
		{
			name:      "kJ becomes kcal",
			row:       models.HealthMetricRow{MetricName: "active_energy", Units: "kJ", Qty: f(4.184)},
			wantQty:   1,
			wantUnits: "kcal",
			converted: true,
		},
		{
			name:      "basal energy uses the same factor",
			row:       models.HealthMetricRow{MetricName: "basal_energy_burned", Units: "kJ", Qty: f(41.84)},
			wantQty:   10,
			wantUnits: "kcal",
			converted: true,
		},
		{
			name:      "seconds become minutes",
			row:       models.HealthMetricRow{MetricName: "time_in_daylight", Units: "s", Qty: f(90)},
			wantQty:   1.5,
			wantUnits: "min",
			converted: true,
		},
		{
			name:      "wheelchair distance is stored in metres",
			row:       models.HealthMetricRow{MetricName: "distance_wheelchair", Units: "km", Qty: f(1.5)},
			wantQty:   1500,
			wantUnits: "m",
			converted: true,
		},
		{
			name:      "downhill snow sports distance is stored in metres",
			row:       models.HealthMetricRow{MetricName: "distance_downhill_snow_sports", Units: "mi", Qty: f(1)},
			wantQty:   1609.344,
			wantUnits: "m",
			converted: true,
		},
		{
			name:      "count per minute is renamed, not rescaled",
			row:       models.HealthMetricRow{MetricName: "walking_heart_rate_average", Units: "count/min", Qty: f(94)},
			wantQty:   94,
			wantUnits: "bpm",
			converted: true,
		},
		{
			name:      "a row already canonical is left alone",
			row:       models.HealthMetricRow{MetricName: "active_energy", Units: "kcal", Qty: f(500)},
			wantQty:   500,
			wantUnits: "kcal",
		},
		{
			name:      "a metric without a canonical unit is left alone",
			row:       models.HealthMetricRow{MetricName: "running_vertical_oscillation", Units: "cm", Qty: f(8.5)},
			wantQty:   8.5,
			wantUnits: "cm",
		},
		{
			name:      "a distance in metres is left alone",
			row:       models.HealthMetricRow{MetricName: "distance_walking_running", Units: "m", Qty: f(8544.2)},
			wantQty:   8544.2,
			wantUnits: "m",
		},
		{
			name:      "kilometres become metres",
			row:       models.HealthMetricRow{MetricName: "distance_walking_running", Units: "km", Qty: f(8.5442)},
			wantQty:   8544.2,
			wantUnits: "m",
			converted: true,
		},
		{
			name:      "miles become metres",
			row:       models.HealthMetricRow{MetricName: "distance_cycling", Units: "mi", Qty: f(10)},
			wantQty:   16093.44,
			wantUnits: "m",
			converted: true,
		},
		{
			name:      "yards become metres",
			row:       models.HealthMetricRow{MetricName: "distance_swimming", Units: "yd", Qty: f(25)},
			wantQty:   22.86,
			wantUnits: "m",
			converted: true,
		},
		{
			name:      "pounds become kilograms",
			row:       models.HealthMetricRow{MetricName: "weight_body_mass", Units: "lb", Qty: f(180)},
			wantQty:   81.6466266,
			wantUnits: "kg",
			converted: true,
		},
		{
			name:      "height in centimetres becomes metres",
			row:       models.HealthMetricRow{MetricName: "height", Units: "cm", Qty: f(180)},
			wantQty:   1.8,
			wantUnits: "m",
			converted: true,
		},
		{
			// Without it a day adds milligrams to grams.
			name:      "a macronutrient in milligrams becomes grams",
			row:       models.HealthMetricRow{MetricName: "dietary_protein", Units: "mg", Qty: f(500)},
			wantQty:   0.5,
			wantUnits: "g",
			converted: true,
		},
		{
			name:      "an unknown unit is stored as delivered and reported",
			row:       models.HealthMetricRow{MetricName: "active_energy", Units: "J", Qty: f(4184)},
			wantQty:   4184,
			wantUnits: "J",
			unknown:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := tt.row
			converted, unknown := normalizeUnits(&row)
			if converted != tt.converted || unknown != tt.unknown {
				t.Fatalf("converted=%v unknown=%v, want converted=%v unknown=%v",
					converted, unknown, tt.converted, tt.unknown)
			}
			if row.Units != tt.wantUnits {
				t.Errorf("units = %q, want %q", row.Units, tt.wantUnits)
			}
			if math.Abs(*row.Qty-tt.wantQty) > 1e-9 {
				t.Errorf("qty = %v, want %v", *row.Qty, tt.wantQty)
			}
		})
	}
}

// Min/Avg/Max carry the same unit as Qty, so a shape that uses them has to be
// rescaled with it. heart_rate has no canonical unit today; the check is on the
// conversion itself rather than on a metric that happens to use that shape.
func TestNormalizeUnitsScalesMinAvgMax(t *testing.T) {
	row := models.HealthMetricRow{
		MetricName: "active_energy",
		Units:      "kJ",
		Qty:        f(4.184),
		MinVal:     f(8.368),
		AvgVal:     f(12.552),
		MaxVal:     f(16.736),
	}
	if converted, _ := normalizeUnits(&row); !converted {
		t.Fatal("expected a conversion")
	}
	for name, got := range map[string]float64{
		"qty": *row.Qty, "min": *row.MinVal, "avg": *row.AvgVal, "max": *row.MaxVal,
	} {
		want := map[string]float64{"qty": 1, "min": 2, "avg": 3, "max": 4}[name]
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

// TestNormalizeTemperatures catches a Fahrenheit reading stored next to Celsius
// ones: the dashboard labels every row °C and would show 97.7 °C, or 207.9 °F.
func TestNormalizeTemperatures(t *testing.T) {
	for _, metric := range []string{
		"body_temperature", "basal_body_temperature", "apple_sleeping_wrist_temperature", "water_temperature",
	} {
		for _, in := range []struct {
			units string
			qty   float64
		}{{"degF", 97.7}, {"°F", 97.7}, {"degC", 36.5}, {"°C", 36.5}} {
			row := models.HealthMetricRow{MetricName: metric, Units: in.units, Qty: f(in.qty), MinVal: f(in.qty)}
			if _, unknown := normalizeUnits(&row); unknown {
				t.Errorf("%s: %s is unknown", metric, in.units)
			}
			if row.Units != "°C" || math.Abs(*row.Qty-36.5) > 1e-9 || math.Abs(*row.MinVal-36.5) > 1e-9 {
				t.Errorf("%s in %s: got %v/%v %s, want 36.5 °C", metric, in.units, *row.Qty, *row.MinVal, row.Units)
			}
		}
	}
}

// TestWorkoutQuantity guards the training summary, which adds workout energy up
// without reading its unit: a kJ value stored as delivered counts 4.184 times.
// Elevation has no unit column, so feet stored as delivered read as metres.
func TestWorkoutQuantity(t *testing.T) {
	for _, tt := range []struct {
		in    *models.Quantity
		want  *float64
		units string
	}{
		{&models.Quantity{Qty: 418.4, Units: "kJ"}, f(100), "kcal"},
		{&models.Quantity{Qty: 100, Units: "kcal"}, f(100), "kcal"},
		{&models.Quantity{Qty: 100, Units: "ft"}, f(30.48), "m"},
		{&models.Quantity{Qty: 100, Units: "m"}, f(100), "m"},
		{&models.Quantity{Qty: 100, Units: "J"}, f(100), "J"},
		{nil, nil, ""},
	} {
		got, units := workoutQuantity(tt.in)
		if (got == nil) != (tt.want == nil) || units != tt.units {
			t.Fatalf("workoutQuantity(%+v) = %v, %q", tt.in, got, units)
		}
		if got != nil && math.Abs(*got-*tt.want) > 1e-9 {
			t.Errorf("workoutQuantity(%+v) = %v, want %v", tt.in, *got, *tt.want)
		}
	}
}
