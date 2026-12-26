package storage

import (
	"context"
	"fmt"
	"time"
)

// NutritionDay is one calendar day of intake. A nil field means that nothing
// was recorded for it, which differs from a recorded zero.
type NutritionDay struct {
	Date          string   `json:"date"`
	EnergyKcal    *float64 `json:"energy_kcal"`
	Protein       *float64 `json:"protein_g"`
	Carbohydrates *float64 `json:"carbohydrates_g"`
	Fat           *float64 `json:"fat_g"`
}

var nutritionMetrics = []string{
	"dietary_energy_consumed", "dietary_protein", "dietary_carbohydrates", "dietary_fat_total",
}

// nutritionValueSQL is a row's value in kcal or g, and NULL for a unit that
// converts to neither. The ingest converts since it knows these units
// (canonicalUnit in internal/ingest/health/units.go); rows stored earlier keep
// the unit they were delivered in, and a sum over two units is wrong without
// raising an error.
const nutritionValueSQL = `COALESCE(qty, avg_val) * CASE
	WHEN units = '' THEN 1
	WHEN metric_name = 'dietary_energy_consumed' THEN
		CASE units WHEN 'kcal' THEN 1 WHEN 'Cal' THEN 1 WHEN 'kJ' THEN 1 / 4.184 END
	ELSE
		CASE units WHEN 'g' THEN 1 WHEN 'mg' THEN 0.001 WHEN 'kg' THEN 1000 WHEN 'oz' THEN 28.349523125 END
	END`

// GetNutritionDays returns one entry per day from start to end, both included
// and read as calendar dates in tz, an IANA zone name. Days without a record
// are in the result with nil fields.
//
// The day is a local one here, unlike in the other queries of this package: a
// meal at 00:30 in Berlin belongs to the day it was eaten on, and in UTC it
// counts towards the day before.
func (db *DB) GetNutritionDays(ctx context.Context, userID int, start, end time.Time, tz string) ([]NutritionDay, error) {
	days := []NutritionDay{}
	index := map[string]int{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		date := d.Format(time.DateOnly)
		index[date] = len(days)
		days = append(days, NutritionDay{Date: date})
	}

	// The source is resolved per local day too. A UTC partition would span two
	// of them and could give one local day the rows of two sources.
	const localDay = "(time AT TIME ZONE $5::text)::date"
	rn := winningSourceRN(
		perMetricPriorityExpr(db.resolvePrioritiesFor(ctx, userID, nutritionMetrics)),
		"metric_name, "+localDay)
	// The range on time is a day wider on both sides than the dates, which
	// covers every offset; days outside the dates are dropped below.
	rows, err := db.Pool.Query(ctx, fmt.Sprintf(
		`WITH deduped AS (
			SELECT metric_name, %[1]s AS day, %[3]s AS val, %[2]s
			FROM health_metrics
			WHERE user_id = $1 AND metric_name = ANY($2)
			  AND time >= $3 AND time < $4
		)
		SELECT day, metric_name, SUM(val)
		FROM deduped
		WHERE rn = 1 AND val IS NOT NULL
		GROUP BY day, metric_name`, localDay, rn, nutritionValueSQL),
		userID, nutritionMetrics, start.AddDate(0, 0, -1), end.AddDate(0, 0, 2), tz)
	if err != nil {
		return nil, fmt.Errorf("querying nutrition days: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var day time.Time
		var metric string
		var total float64
		if err := rows.Scan(&day, &metric, &total); err != nil {
			return nil, fmt.Errorf("scanning nutrition day: %w", err)
		}
		i, ok := index[day.Format(time.DateOnly)]
		if !ok {
			continue
		}
		switch metric {
		case "dietary_energy_consumed":
			days[i].EnergyKcal = &total
		case "dietary_protein":
			days[i].Protein = &total
		case "dietary_carbohydrates":
			days[i].Carbohydrates = &total
		case "dietary_fat_total":
			days[i].Fat = &total
		}
	}
	return days, rows.Err()
}
