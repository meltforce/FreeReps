package demo

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"time"

	"github.com/claude/freereps/internal/models"
	"github.com/claude/freereps/internal/storage"
	"github.com/google/uuid"
)

const (
	userID   = 1
	source   = "demo"
	daysBack = 90
	randSeed = 42
)

// Seed populates the database with 90 days of realistic health data for
// testing and App Store review. Data is deterministic (seeded RNG) and
// idempotent (all inserts use ON CONFLICT DO NOTHING).
func Seed(ctx context.Context, db *storage.DB, log *slog.Logger) error {
	rng := rand.New(rand.NewSource(randSeed))
	now := time.Now().Truncate(24 * time.Hour)
	start := now.AddDate(0, 0, -daysBack)

	log.Info("demo: seeding database", "days", daysBack, "start", start.Format("2006-01-02"))

	// Health metrics (batch to stay under PostgreSQL 65535 param limit; 12 params/row → 5000 rows/batch)
	metrics := append(generateHealthMetrics(rng, start, now), generateNutrition(start, now)...)
	var totalInserted int64
	const metricBatchSize = 5000
	for i := 0; i < len(metrics); i += metricBatchSize {
		end := i + metricBatchSize
		if end > len(metrics) {
			end = len(metrics)
		}
		n, err := db.InsertHealthMetrics(ctx, metrics[i:end])
		if err != nil {
			return fmt.Errorf("demo: insert health metrics batch %d: %w", i/metricBatchSize, err)
		}
		totalInserted += n
	}
	log.Info("demo: health metrics", "generated", len(metrics), "inserted", totalInserted)

	// Sleep
	sessions, stages := generateSleep(rng, start, now)
	for _, s := range sessions {
		if _, err := db.InsertSleepSession(ctx, s); err != nil {
			return fmt.Errorf("demo: insert sleep session: %w", err)
		}
	}
	if _, err := db.InsertHealthMetrics(ctx, sleepDurationMetrics(sessions)); err != nil {
		return fmt.Errorf("demo: insert sleep_analysis metrics: %w", err)
	}
	stagesInserted, err := db.InsertSleepStages(ctx, stages)
	if err != nil {
		return fmt.Errorf("demo: insert sleep stages: %w", err)
	}
	log.Info("demo: sleep", "sessions", len(sessions), "stages_inserted", stagesInserted)

	// Workouts
	workouts, workoutHR := generateWorkouts(rng, start, now)
	for _, w := range workouts {
		if _, err := db.InsertWorkout(ctx, w); err != nil {
			return fmt.Errorf("demo: insert workout: %w", err)
		}
	}
	minutes, samples := splitWorkoutHR(workouts, workoutHR)
	samples = append(samples, generateRunningForm(workouts)...)
	for i := 0; i < len(samples); i += metricBatchSize {
		if _, err := db.InsertHealthMetrics(ctx, samples[i:min(i+metricBatchSize, len(samples))]); err != nil {
			return fmt.Errorf("demo: insert workout HR samples: %w", err)
		}
	}
	hrInserted, err := db.InsertWorkoutHeartRate(ctx, minutes)
	if err != nil {
		return fmt.Errorf("demo: insert workout HR: %w", err)
	}
	log.Info("demo: workouts", "count", len(workouts), "hr_samples", hrInserted)

	// Strength sets, plus the catalog rows they reference — volume per muscle
	// group resolves the muscle from exercise_templates, not from the set.
	templates := demoExerciseTemplates()
	tmplWritten, err := db.UpsertExerciseTemplates(ctx, templates)
	if err != nil {
		return fmt.Errorf("demo: upsert exercise templates: %w", err)
	}
	sets := generateWorkoutSets(rng, start, now)
	setsInserted, err := db.InsertWorkoutSets(ctx, sets)
	if err != nil {
		return fmt.Errorf("demo: insert workout sets: %w", err)
	}
	log.Info("demo: strength", "templates", tmplWritten, "sets_generated", len(sets), "sets_inserted", setsInserted)

	// Activity summaries
	activities := generateActivitySummaries(rng, start, now)
	actInserted, err := db.InsertActivitySummaries(ctx, activities)
	if err != nil {
		return fmt.Errorf("demo: insert activity summaries: %w", err)
	}
	log.Info("demo: activity summaries", "generated", len(activities), "inserted", actInserted)

	// The default hero selection leads with oura_readiness_score, which this
	// seed does not write — the dashboard then shows three values and an empty
	// fourth cell. Point it at metrics the demo actually carries.
	heroes := []string{"sleep_analysis", "heart_rate_variability", "resting_heart_rate", "step_count"}
	if err := db.SetPreference(ctx, userID, storage.PrefFrontPageHeroes, heroes); err != nil {
		return fmt.Errorf("demo: set front page heroes: %w", err)
	}

	log.Info("demo: seeding complete")
	return nil
}

// floatPtr returns a pointer to a float64.
func floatPtr(v float64) *float64 { return &v }

// generateHealthMetrics creates heart_rate, resting_heart_rate, step_count,
// active_energy, weight_body_mass, blood_oxygen_saturation, and
// respiratory_rate data points.
func generateHealthMetrics(rng *rand.Rand, start, end time.Time) []models.HealthMetricRow {
	var rows []models.HealthMetricRow

	baseWeight := 75.0
	weightDrift := 0.0

	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		dayOfYear := d.YearDay()

		// Heart rate — every 5 minutes during waking hours (8am–11pm)
		for h := 8; h < 23; h++ {
			for m := 0; m < 60; m += 5 {
				t := d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
				// Base HR varies by time of day: lower in morning/evening, higher midday
				baseHR := 65.0 + 10.0*math.Sin(float64(h-8)/15.0*math.Pi)
				hr := baseHR + rng.Float64()*20 - 10
				hr = math.Max(50, math.Min(100, hr))
				rows = append(rows, models.HealthMetricRow{
					Time:       t,
					UserID:     userID,
					MetricName: "heart_rate",
					Source:     source,
					Units:      "bpm",
					Qty:        floatPtr(math.Round(hr)),
				})
			}
		}

		// Resting heart rate — daily
		rhr := 55.0 + rng.Float64()*10
		rows = append(rows, models.HealthMetricRow{
			Time:       d.Add(8 * time.Hour),
			UserID:     userID,
			MetricName: "resting_heart_rate",
			Source:     source,
			Units:      "bpm",
			Qty:        floatPtr(math.Round(rhr)),
		})

		// Step count — hourly during waking hours
		dailyStepTarget := 4000.0 + rng.Float64()*8000
		for h := 7; h < 22; h++ {
			t := d.Add(time.Duration(h) * time.Hour)
			// More steps during commute hours and lunch
			hourWeight := 1.0
			if h == 8 || h == 9 || h == 12 || h == 13 || h == 17 || h == 18 {
				hourWeight = 2.0
			}
			steps := (dailyStepTarget / 21.0) * hourWeight * (0.5 + rng.Float64())
			rows = append(rows, models.HealthMetricRow{
				Time:       t,
				UserID:     userID,
				MetricName: "step_count",
				Source:     source,
				Units:      "steps",
				Qty:        floatPtr(math.Round(steps)),
			})
		}

		// Active energy — hourly
		for h := 7; h < 22; h++ {
			t := d.Add(time.Duration(h) * time.Hour)
			cal := 20.0 + rng.Float64()*40
			rows = append(rows, models.HealthMetricRow{
				Time:       t,
				UserID:     userID,
				MetricName: "active_energy",
				Source:     source,
				Units:      "kcal",
				Qty:        floatPtr(math.Round(cal*10) / 10),
			})
		}

		// Weight — weekly (every Sunday)
		if d.Weekday() == time.Sunday {
			weightDrift += (rng.Float64() - 0.5) * 0.3
			weight := baseWeight + weightDrift + (rng.Float64()-0.5)*0.2
			rows = append(rows, models.HealthMetricRow{
				Time:       d.Add(7 * time.Hour),
				UserID:     userID,
				MetricName: "weight_body_mass",
				Source:     source,
				Units:      "kg",
				Qty:        floatPtr(math.Round(weight*10) / 10),
			})
		}

		// Blood oxygen — daily, stored as a fraction because that is what
		// Apple Health writes and what the Oura mapper converts to. The
		// allowlist carries display_multiplier = 100, so a percentage here
		// reaches the UI as 9650%.
		spo2 := (96.0 + rng.Float64()*3) / 100
		rows = append(rows, models.HealthMetricRow{
			Time:       d.Add(3 * time.Hour),
			UserID:     userID,
			MetricName: "blood_oxygen_saturation",
			Source:     source,
			Units:      "%",
			Qty:        floatPtr(math.Round(spo2*1000) / 1000),
		})

		// Respiratory rate — daily
		rr := 13.0 + rng.Float64()*4
		rows = append(rows, models.HealthMetricRow{
			Time:       d.Add(3*time.Hour + 30*time.Minute),
			UserID:     userID,
			MetricName: "respiratory_rate",
			Source:     source,
			Units:      "breaths/min",
			Qty:        floatPtr(math.Round(rr*10) / 10),
		})

		// HRV — daily (tied to resting HR inversely)
		hrv := 40.0 + rng.Float64()*30 - (rhr-55)*0.5
		hrv = math.Max(15, math.Min(80, hrv))
		rows = append(rows, models.HealthMetricRow{
			Time:       d.Add(7*time.Hour + 30*time.Minute),
			UserID:     userID,
			MetricName: "heart_rate_variability",
			Source:     source,
			Units:      "ms",
			Qty:        floatPtr(math.Round(hrv*10) / 10),
		})

		// VO2 Max — weekly on Mondays, with a slight upward trend
		if d.Weekday() == time.Monday {
			weekNum := float64(dayOfYear) / 7.0
			vo2 := 42.0 + weekNum*0.1 + (rng.Float64()-0.5)*2
			rows = append(rows, models.HealthMetricRow{
				Time:       d.Add(18 * time.Hour),
				UserID:     userID,
				MetricName: "vo2_max",
				Source:     source,
				Units:      "mL/kg/min",
				Qty:        floatPtr(math.Round(vo2*10) / 10),
			})
		}
	}

	return rows
}

// generateNutrition creates the calories and macronutrients of three meals and
// a snack per day. Every ninth day has no entry and every eleventh has calories
// alone, because people skip days in a food diary and the dashboard shows such
// gaps as not recorded. The last day is a full one, so that the page has
// figures one day back from an empty today.
//
// It has its own rng: draws from the shared one would change all demo data that
// is generated after it.
func generateNutrition(start, end time.Time) []models.HealthMetricRow {
	rng := rand.New(rand.NewSource(randSeed + 1))
	meals := []struct {
		hour                 int
		protein, carbs, fats float64
	}{
		{7, 25, 60, 15}, {12, 40, 80, 25}, {16, 10, 35, 8}, {19, 45, 75, 28},
	}

	var rows []models.HealthMetricRow
	add := func(t time.Time, name, units string, value float64) {
		rows = append(rows, models.HealthMetricRow{
			Time: t, UserID: userID, MetricName: name, Source: source, Units: units,
			Qty: floatPtr(math.Round(value)),
		})
	}
	day := 0
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		day++
		for _, m := range meals {
			protein := m.protein * (0.7 + rng.Float64()*0.6)
			carbs := m.carbs * (0.7 + rng.Float64()*0.6)
			fat := m.fats * (0.7 + rng.Float64()*0.6)
			if day%9 == 4 {
				continue
			}
			t := d.Add(time.Duration(m.hour) * time.Hour)
			add(t, "dietary_energy_consumed", "kcal", 4*protein+4*carbs+9*fat)
			if day%11 == 6 {
				continue
			}
			add(t, "dietary_protein", "g", protein)
			add(t, "dietary_carbohydrates", "g", carbs)
			add(t, "dietary_fat_total", "g", fat)
		}
	}
	return rows
}

// sleepDurationMetrics returns the sleep_analysis metric of each session, at
// noon UTC of its date as the health provider writes it. The backfill writes
// the metric only next to sessions it derives itself, not next to these.
func sleepDurationMetrics(sessions []models.SleepSessionRow) []models.HealthMetricRow {
	rows := make([]models.HealthMetricRow, 0, len(sessions))
	for _, s := range sessions {
		rows = append(rows, models.HealthMetricRow{
			Time:       s.Date.Add(12 * time.Hour),
			UserID:     userID,
			MetricName: "sleep_analysis",
			Source:     source,
			Units:      "hr",
			Qty:        floatPtr(s.TotalSleep),
		})
	}
	return rows
}

// generateSleep creates sleep sessions and stage breakdowns for each night. A
// session is dated by the day it ends on, as the ingest dates it.
func generateSleep(rng *rand.Rand, start, end time.Time) ([]models.SleepSessionRow, []models.SleepStageRow) {
	var sessions []models.SleepSessionRow
	var stages []models.SleepStageRow

	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		// Bedtime: 22:00–23:30
		bedHour := 22.0 + rng.Float64()*1.5
		bedTime := d.Add(time.Duration(bedHour * float64(time.Hour)))

		// Total sleep: 6.5–8.5 hours
		totalHours := 6.5 + rng.Float64()*2.0
		wakeTime := bedTime.Add(time.Duration(totalHours * float64(time.Hour)))

		// In bed slightly longer than asleep (fall asleep delay + morning linger)
		fallAsleepMin := 5.0 + rng.Float64()*20
		morningLingerMin := 5.0 + rng.Float64()*15
		inBedStart := bedTime.Add(-time.Duration(fallAsleepMin * float64(time.Minute)))
		inBedEnd := wakeTime.Add(time.Duration(morningLingerMin * float64(time.Minute)))
		inBedHours := inBedEnd.Sub(inBedStart).Hours()

		// Stage breakdown (approximate percentages of total sleep)
		deepPct := 0.13 + rng.Float64()*0.07  // 13-20%
		remPct := 0.20 + rng.Float64()*0.05   // 20-25%
		awakePct := 0.02 + rng.Float64()*0.03 // 2-5%
		corePct := 1.0 - deepPct - remPct - awakePct

		deepHours := totalHours * deepPct
		remHours := totalHours * remPct
		coreHours := totalHours * corePct
		asleepHours := deepHours + remHours + coreHours

		sessions = append(sessions, models.SleepSessionRow{
			UserID:     userID,
			Date:       wakeTime.Truncate(24 * time.Hour),
			TotalSleep: totalHours,
			Asleep:     asleepHours,
			Core:       coreHours,
			Deep:       deepHours,
			REM:        remHours,
			InBed:      inBedHours,
			SleepStart: bedTime,
			SleepEnd:   wakeTime,
			InBedStart: inBedStart,
			InBedEnd:   inBedEnd,
		})

		// Generate stage segments — cycle through sleep stages
		cursor := bedTime
		cycleLen := totalHours / 4.5 // ~4-5 cycles per night
		for cursor.Before(wakeTime) {
			cycleFraction := wakeTime.Sub(cursor).Hours() / totalHours

			// Each cycle: Core → Deep → Core → REM, with occasional Awake
			cycleStages := []struct {
				stage    string
				fraction float64
			}{
				{models.SleepStageCore, corePct * 0.4 * cycleLen},
				{models.SleepStageDeep, deepPct * cycleLen * math.Max(0.5, cycleFraction)},
				{models.SleepStageCore, corePct * 0.6 * cycleLen},
				{models.SleepStageREM, remPct * cycleLen * math.Min(1.5, 2-cycleFraction)},
			}

			// Occasional awake period
			if rng.Float64() < 0.3 {
				cycleStages = append(cycleStages, struct {
					stage    string
					fraction float64
				}{models.SleepStageAwake, awakePct * cycleLen})
			}

			for _, cs := range cycleStages {
				durationHr := cs.fraction * (0.8 + rng.Float64()*0.4)
				if durationHr < 0.05 {
					durationHr = 0.05
				}
				stageEnd := cursor.Add(time.Duration(durationHr * float64(time.Hour)))
				if stageEnd.After(wakeTime) {
					stageEnd = wakeTime
				}
				if cursor.Equal(stageEnd) || cursor.After(stageEnd) {
					break
				}

				stages = append(stages, models.SleepStageRow{
					StartTime:  cursor,
					EndTime:    stageEnd,
					UserID:     userID,
					Stage:      cs.stage,
					DurationHr: stageEnd.Sub(cursor).Hours(),
					Source:     source,
				})
				cursor = stageEnd
			}
		}
	}

	return sessions, stages
}

// workoutTemplate defines parameters for generating a specific workout type.
type workoutTemplate struct {
	name        string
	minDuration float64 // seconds
	maxDuration float64
	minHR       float64
	maxHR       float64
	hasDistance bool
	minDist     float64 // km
	maxDist     float64
	indoor      bool
	calPerSec   float64
}

var workoutTemplates = []workoutTemplate{
	{"Running", 1200, 3600, 130, 175, true, 3, 15, false, 0.15},
	{"Walking", 1800, 5400, 90, 130, true, 2, 8, false, 0.06},
	{"Cycling", 1800, 5400, 110, 165, true, 10, 40, false, 0.12},
	{"Traditional Strength Training", 2400, 4800, 100, 155, false, 0, 0, true, 0.08},
}

// generateWorkouts creates workout sessions with heart rate data.
func generateWorkouts(rng *rand.Rand, start, end time.Time) ([]models.WorkoutRow, []models.WorkoutHRRow) {
	var workouts []models.WorkoutRow
	var hrRows []models.WorkoutHRRow

	// Generate ~45 workouts over 90 days (every other day, roughly)
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		if rng.Float64() > 0.5 {
			continue
		}

		tmpl := workoutTemplates[rng.Intn(len(workoutTemplates))]

		// Workout time: 6am–7pm
		startHour := 6.0 + rng.Float64()*13
		workoutStart := d.Add(time.Duration(startHour * float64(time.Hour)))
		duration := tmpl.minDuration + rng.Float64()*(tmpl.maxDuration-tmpl.minDuration)
		workoutEnd := workoutStart.Add(time.Duration(duration) * time.Second)

		cal := duration * tmpl.calPerSec * (0.8 + rng.Float64()*0.4)
		avgHR := tmpl.minHR + (tmpl.maxHR-tmpl.minHR)*0.5 + (rng.Float64()-0.5)*20
		maxHR := avgHR + 10 + rng.Float64()*15
		minHR := avgHR - 15 - rng.Float64()*10
		minHR = math.Max(tmpl.minHR-10, minHR)

		indoor := tmpl.indoor
		wID := uuid.NewSHA1(uuid.NameSpaceDNS, []byte(fmt.Sprintf("demo-workout-%s", workoutStart.Format(time.RFC3339))))

		w := models.WorkoutRow{
			ID:                 wID,
			UserID:             userID,
			Name:               tmpl.name,
			StartTime:          workoutStart,
			EndTime:            workoutEnd,
			DurationSec:        duration,
			ActiveEnergyBurned: floatPtr(math.Round(cal)),
			ActiveEnergyUnits:  "kcal",
			AvgHeartRate:       floatPtr(math.Round(avgHR)),
			MaxHeartRate:       floatPtr(math.Round(maxHR)),
			MinHeartRate:       floatPtr(math.Round(minHR)),
			IsIndoor:           &indoor,
		}

		if tmpl.hasDistance {
			dist := tmpl.minDist + rng.Float64()*(tmpl.maxDist-tmpl.minDist)
			w.Distance = floatPtr(math.Round(dist*100) / 100)
			w.DistanceUnits = "km"
		}

		workouts = append(workouts, w)

		// Heart rate samples every 5 seconds during workout
		for t := workoutStart; t.Before(workoutEnd); t = t.Add(5 * time.Second) {
			elapsed := t.Sub(workoutStart).Seconds()
			progress := elapsed / duration

			// HR ramps up in first 5 min, fluctuates, then drops in last 5 min
			var hr float64
			switch {
			case progress < 0.08: // warm up
				hr = minHR + (avgHR-minHR)*progress/0.08
			case progress > 0.92: // cool down
				hr = avgHR - (avgHR-minHR)*(progress-0.92)/0.08
			default:
				hr = avgHR + (rng.Float64()-0.5)*20
			}
			hr = math.Max(minHR, math.Min(maxHR, hr))

			hrRows = append(hrRows, models.WorkoutHRRow{
				Time:      t,
				WorkoutID: wID,
				UserID:    userID,
				AvgBPM:    floatPtr(math.Round(hr)),
				Source:    source,
			})
		}
	}

	return workouts, hrRows
}

// splitWorkoutHR turns the generated 5-second readings into what the iOS app
// delivers: one row per minute of the workout, and every reading as a
// heart_rate metric.
func splitWorkoutHR(workouts []models.WorkoutRow, readings []models.WorkoutHRRow) ([]models.WorkoutHRRow, []models.HealthMetricRow) {
	recorded := make(map[uuid.UUID]models.WorkoutRow, len(workouts))
	for _, w := range workouts {
		recorded[w.ID] = w
	}
	var minutes []models.WorkoutHRRow
	samples := make([]models.HealthMetricRow, 0, len(readings))
	var sum, count float64
	for _, r := range readings {
		samples = append(samples, models.HealthMetricRow{
			Time: r.Time, UserID: r.UserID, MetricName: "heart_rate",
			Source: recorded[r.WorkoutID].Source, Units: "bpm", Qty: r.AvgBPM,
		})
		bpm := *r.AvgBPM
		start := recorded[r.WorkoutID].StartTime
		at := start.Add(r.Time.Sub(start).Truncate(time.Minute))
		if n := len(minutes); n == 0 || minutes[n-1].WorkoutID != r.WorkoutID || !minutes[n-1].Time.Equal(at) {
			sum, count = 0, 0
			minutes = append(minutes, models.WorkoutHRRow{
				Time: at, WorkoutID: r.WorkoutID, UserID: r.UserID, Source: r.Source,
				MinBPM: floatPtr(bpm), MaxBPM: floatPtr(bpm),
			})
		}
		m := &minutes[len(minutes)-1]
		sum += bpm
		count++
		m.AvgBPM = floatPtr(sum / count)
		m.MinBPM = floatPtr(math.Min(*m.MinBPM, bpm))
		m.MaxBPM = floatPtr(math.Max(*m.MaxBPM, bpm))
	}
	return minutes, samples
}

// generateRunningForm creates the running metrics a watch records during a run,
// in the units the iOS app sends. They vary by a fixed wave rather than by rng,
// which would shift every value generated after them.
func generateRunningForm(workouts []models.WorkoutRow) []models.HealthMetricRow {
	var rows []models.HealthMetricRow
	for _, w := range workouts {
		if w.Name != "Running" {
			continue
		}
		for t := w.StartTime; t.Before(w.EndTime); t = t.Add(10 * time.Second) {
			wave := math.Sin(t.Sub(w.StartTime).Minutes())
			for _, m := range []struct {
				name, unit string
				value      float64
			}{
				{"running_power", "W", 240 + 15*wave},
				{"running_stride_length", "m", 1.05 + 0.05*wave},
				{"running_ground_contact_time", "ms", 255 - 8*wave},
				{"running_vertical_oscillation", "cm", 9 + 0.4*wave},
			} {
				rows = append(rows, models.HealthMetricRow{
					Time: t, UserID: w.UserID, MetricName: m.name, Source: w.Source, Units: m.unit, Qty: floatPtr(m.value),
				})
			}
		}
	}
	return rows
}

// generateActivitySummaries creates daily activity ring data.
func generateActivitySummaries(rng *rand.Rand, start, end time.Time) []models.ActivitySummaryRow {
	var rows []models.ActivitySummaryRow

	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		isWeekend := d.Weekday() == time.Saturday || d.Weekday() == time.Sunday

		// Move goal: 500-700 kcal
		moveGoal := 500.0 + rng.Float64()*200
		moveFraction := 0.7 + rng.Float64()*0.5 // 70-120% of goal
		if isWeekend {
			moveFraction *= 0.8 + rng.Float64()*0.4
		}
		move := moveGoal * moveFraction

		// Exercise goal: 30 min
		exerciseGoal := 30.0
		exercise := 15.0 + rng.Float64()*35 // 15-50 min

		// Stand goal: 12 hours
		standGoal := 12.0
		stand := 8.0 + rng.Float64()*6 // 8-14 hours

		rows = append(rows, models.ActivitySummaryRow{
			UserID:           userID,
			Date:             d,
			ActiveEnergy:     floatPtr(math.Round(move)),
			ActiveEnergyGoal: floatPtr(moveGoal),
			ExerciseTime:     floatPtr(math.Round(exercise)),
			ExerciseTimeGoal: floatPtr(exerciseGoal),
			StandHours:       floatPtr(math.Round(stand)),
			StandHoursGoal:   floatPtr(standGoal),
		})
	}

	return rows
}
