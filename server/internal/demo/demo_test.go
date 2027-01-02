package demo

import (
	"math/rand"
	"testing"
	"time"
)

// TestGenerateHealthMetrics verifies that the health metric generator produces
// the expected volume of data points across all metric types for 90 days.
func TestGenerateHealthMetrics(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -daysBack)

	rows := generateHealthMetrics(rng, start, end)
	if len(rows) == 0 {
		t.Fatal("expected health metrics, got none")
	}

	// Count by metric type
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.MetricName]++
	}

	// Heart rate: ~180 samples/day (15h * 12 per hour) * 90 days = ~16,200
	if c := counts["heart_rate"]; c < 15000 || c > 17000 {
		t.Errorf("heart_rate count = %d, want ~16200", c)
	}

	// Resting heart rate: 1 per day = 90
	if c := counts["resting_heart_rate"]; c != daysBack {
		t.Errorf("resting_heart_rate count = %d, want %d", c, daysBack)
	}

	// Step count: 15 hours/day * 90 = 1350
	if c := counts["step_count"]; c < 1200 || c > 1500 {
		t.Errorf("step_count count = %d, want ~1350", c)
	}

	// Active energy: same as step count
	if c := counts["active_energy"]; c < 1200 || c > 1500 {
		t.Errorf("active_energy count = %d, want ~1350", c)
	}

	// Weight: ~13 Sundays in 90 days
	if c := counts["weight_body_mass"]; c < 10 || c > 15 {
		t.Errorf("weight_body_mass count = %d, want ~13", c)
	}

	// Daily metrics: blood oxygen, respiratory rate, HRV
	for _, name := range []string{"blood_oxygen_saturation", "respiratory_rate", "heart_rate_variability"} {
		if c := counts[name]; c != daysBack {
			t.Errorf("%s count = %d, want %d", name, c, daysBack)
		}
	}

	// VO2 Max: ~13 Mondays in 90 days
	if c := counts["vo2_max"]; c < 10 || c > 15 {
		t.Errorf("vo2_max count = %d, want ~13", c)
	}
}

// TestBloodOxygenIsStoredAsFraction covers the demo data showing 9650% for a
// reading of 96.5: the allowlist carries display_multiplier = 100 because Apple
// Health writes a fraction, and the generator wrote a percentage.
func TestBloodOxygenIsStoredAsFraction(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	rows := generateHealthMetrics(rng, end.AddDate(0, 0, -daysBack), end)

	seen := 0
	for _, r := range rows {
		if r.MetricName != "blood_oxygen_saturation" || r.Qty == nil {
			continue
		}
		seen++
		if *r.Qty < 0.5 || *r.Qty > 1 {
			t.Fatalf("blood_oxygen_saturation = %v, want a fraction between 0.5 and 1", *r.Qty)
		}
	}
	if seen == 0 {
		t.Fatal("no blood_oxygen_saturation rows generated")
	}
}

// TestGenerateSleep verifies that sleep generation produces one session per
// night with valid stage breakdowns.
func TestGenerateSleep(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -daysBack)

	sessions, stages := generateSleep(rng, start, end)

	if len(sessions) != daysBack {
		t.Errorf("sessions = %d, want %d", len(sessions), daysBack)
	}

	if len(stages) == 0 {
		t.Fatal("expected sleep stages, got none")
	}

	// Check first session has valid values
	s := sessions[0]
	if s.TotalSleep < 6.0 || s.TotalSleep > 9.0 {
		t.Errorf("total sleep = %.1f, want 6-9h", s.TotalSleep)
	}
	if s.Deep <= 0 || s.REM <= 0 || s.Core <= 0 {
		t.Errorf("stage breakdown should be positive: deep=%.2f rem=%.2f core=%.2f", s.Deep, s.REM, s.Core)
	}
	if s.SleepStart.After(s.SleepEnd) {
		t.Errorf("sleep start %v after end %v", s.SleepStart, s.SleepEnd)
	}

	// Verify stages reference valid stage names
	validStages := map[string]bool{"Core": true, "Deep": true, "REM": true, "Awake": true}
	for _, st := range stages {
		if !validStages[st.Stage] {
			t.Errorf("unexpected stage name: %q", st.Stage)
			break
		}
	}
}

// TestEveryNightHasADurationOnItsWakeDay covers the demo's correlation page
// showing no paired days: the seed stored whole sessions without the
// sleep_analysis metric, and dated them by the evening instead of the morning.
func TestEveryNightHasADurationOnItsWakeDay(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	sessions, _ := generateSleep(rng, end.AddDate(0, 0, -daysBack), end)
	metrics := sleepDurationMetrics(sessions)

	if len(metrics) != daysBack {
		t.Fatalf("sleep_analysis rows = %d, want %d", len(metrics), daysBack)
	}
	days := map[string]bool{}
	for i, m := range metrics {
		day := m.Time.Format(time.DateOnly)
		if want := sessions[i].SleepEnd.Format(time.DateOnly); day != want {
			t.Fatalf("night ending %s has its duration on %s", want, day)
		}
		if m.MetricName != "sleep_analysis" || m.Qty == nil || *m.Qty != sessions[i].TotalSleep {
			t.Fatalf("metric %+v does not carry the session's duration", m)
		}
		days[day] = true
	}
	if len(days) != daysBack {
		t.Errorf("durations cover %d days, want %d", len(days), daysBack)
	}
}

// TestGenerateWorkouts verifies that workout generation produces a reasonable
// number of workouts with valid heart rate data.
func TestGenerateWorkouts(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -daysBack)

	workouts, hrRows := generateWorkouts(rng, start, end)

	// ~50% of days → ~45 workouts
	if len(workouts) < 30 || len(workouts) > 60 {
		t.Errorf("workouts = %d, want 30-60", len(workouts))
	}

	if len(hrRows) == 0 {
		t.Fatal("expected workout HR rows, got none")
	}

	// Check first workout
	w := workouts[0]
	if w.DurationSec < 1200 || w.DurationSec > 5400 {
		t.Errorf("duration = %.0f, want 1200-5400", w.DurationSec)
	}
	if w.AvgHeartRate == nil || *w.AvgHeartRate < 60 || *w.AvgHeartRate > 200 {
		t.Errorf("avg HR = %v, want 60-200", w.AvgHeartRate)
	}

	// Verify all workout types are represented
	types := map[string]bool{}
	for _, w := range workouts {
		types[w.Name] = true
	}
	for _, tmpl := range workoutTemplates {
		if !types[tmpl.name] {
			t.Errorf("missing workout type: %s", tmpl.name)
		}
	}
}

// TestGenerateActivitySummaries verifies that activity ring data is generated
// for every day in the range.
func TestGenerateActivitySummaries(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -daysBack)

	rows := generateActivitySummaries(rng, start, end)

	if len(rows) != daysBack {
		t.Errorf("activity summaries = %d, want %d", len(rows), daysBack)
	}

	// Check first row has valid values
	r := rows[0]
	if r.ActiveEnergy == nil || *r.ActiveEnergy < 100 || *r.ActiveEnergy > 1000 {
		t.Errorf("active energy = %v, want 100-1000", r.ActiveEnergy)
	}
	if r.ExerciseTime == nil || *r.ExerciseTime < 10 || *r.ExerciseTime > 60 {
		t.Errorf("exercise time = %v, want 10-60", r.ExerciseTime)
	}
	if r.StandHours == nil || *r.StandHours < 5 || *r.StandHours > 16 {
		t.Errorf("stand hours = %v, want 5-16", r.StandHours)
	}
}

// TestStrengthSessionsCarryOneExternalID pins the shape QuerySetSessions
// depends on: it selects DISTINCT over source, external_id, session_name,
// session_date, session_end and session_duration, so an id that varies per set
// turns one session into as many entries as it has sets in the workout list.
// The generator did exactly that at first, and a 19-set session appeared 19
// times.
func TestStrengthSessionsCarryOneExternalID(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	sets := generateWorkoutSets(rng, end.AddDate(0, 0, -daysBack), end)

	if len(sets) == 0 {
		t.Fatal("no strength sets generated")
	}

	idsPerSession := map[time.Time]map[string]bool{}
	for _, s := range sets {
		if idsPerSession[s.SessionDate] == nil {
			idsPerSession[s.SessionDate] = map[string]bool{}
		}
		idsPerSession[s.SessionDate][s.ExternalID] = true
	}
	for date, ids := range idsPerSession {
		if len(ids) != 1 {
			t.Errorf("session %s carries %d external ids, want 1", date.Format(time.RFC3339), len(ids))
		}
	}
}

// TestStrengthSetsAreAddressableByTheNaturalKey covers the unique index on
// (user_id, source, session_date, exercise_number, set_number, is_warmup): a
// generator that repeats a key makes the whole seed fail on insert.
func TestStrengthSetsAreAddressableByTheNaturalKey(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	sets := generateWorkoutSets(rng, end.AddDate(0, 0, -daysBack), end)

	type key struct {
		date     time.Time
		exercise int
		set      int
		warmup   bool
	}
	seen := map[key]bool{}
	for _, s := range sets {
		k := key{s.SessionDate, s.ExerciseNumber, s.SetNumber, s.IsWarmup}
		if seen[k] {
			t.Fatalf("duplicate natural key: %+v", k)
		}
		seen[k] = true
	}
}

// TestStrengthExercisesResolveToTheCatalog keeps the sets and the templates in
// step: volume per muscle group reads the muscle from exercise_templates via
// exercise_template_id, and a set pointing at nothing contributes to no group.
func TestStrengthExercisesResolveToTheCatalog(t *testing.T) {
	rng := rand.New(rand.NewSource(randSeed))
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	sets := generateWorkoutSets(rng, end.AddDate(0, 0, -daysBack), end)

	catalog := map[string]bool{}
	for _, tmpl := range demoExerciseTemplates() {
		if tmpl.PrimaryMuscleGroup == "" {
			t.Errorf("template %s has no primary muscle group", tmpl.ID)
		}
		catalog[tmpl.ID] = true
	}
	for _, s := range sets {
		if !catalog[s.ExerciseTemplateID] {
			t.Fatalf("set references template %q, which the catalog does not carry", s.ExerciseTemplateID)
		}
	}
}

// TestNutritionHasGaps catches demo data that no longer shows the states the
// nutrition page has to tell apart: a full day, a day without an entry and a
// day with calories alone.
func TestNutritionHasGaps(t *testing.T) {
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	perDay := map[string]map[string]bool{}
	for _, r := range generateNutrition(end.AddDate(0, 0, -daysBack), end) {
		day := r.Time.Format(time.DateOnly)
		if perDay[day] == nil {
			perDay[day] = map[string]bool{}
		}
		perDay[day][r.MetricName] = true
	}
	full, partial := 0, 0
	for _, metrics := range perDay {
		switch len(metrics) {
		case 4:
			full++
		case 1:
			partial++
		}
	}
	if full < 60 || partial == 0 || len(perDay) == daysBack {
		t.Errorf("%d full days, %d with calories alone, %d of %d with an entry", full, partial, len(perDay), daysBack)
	}
}

// TestSplitWorkoutHR catches demo workouts whose minutes do not average the
// readings beside them, or whose readings are missing from heart_rate: the
// preview would then show another chart than an instance fed by the iOS app.
func TestSplitWorkoutHR(t *testing.T) {
	end := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	workouts, readings := generateWorkouts(rand.New(rand.NewSource(randSeed)), end.AddDate(0, 0, -daysBack), end)
	minutes, samples := splitWorkoutHR(workouts, readings)
	if len(samples) != len(readings) {
		t.Fatalf("%d samples from %d readings", len(samples), len(readings))
	}
	var sum float64
	for i, r := range readings[:12] {
		sum += *r.AvgBPM
		if s := samples[i]; s.MetricName != "heart_rate" || !s.Time.Equal(r.Time) || *s.Qty != *r.AvgBPM || s.Source != workouts[0].Source {
			t.Fatalf("sample %d = %+v, want the reading %+v", i, s, r)
		}
	}
	if got := *minutes[0].AvgBPM; got < sum/12-1e-9 || got > sum/12+1e-9 {
		t.Errorf("first minute averages %v, want %v", got, sum/12)
	}
	if !minutes[0].Time.Equal(workouts[0].StartTime) || !minutes[1].Time.Equal(workouts[0].StartTime.Add(time.Minute)) {
		t.Errorf("minutes start at %v and %v, want the workout's start and a minute later", minutes[0].Time, minutes[1].Time)
	}
}
