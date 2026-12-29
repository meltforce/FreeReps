package health

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/claude/freereps/internal/ingest"
	"github.com/claude/freereps/internal/models"
	"github.com/claude/freereps/internal/storage"
	"github.com/google/uuid"
)

// Provider processes health data REST API payloads.
type Provider struct {
	db  *storage.DB
	log *slog.Logger
}

// NewProvider creates a new health ingest provider.
// Client values stored in health_metrics.client. The iOS app and Health Auto
// Export both deliver Apple Health data with source ”, and the dedup ranks
// the app first (storage.clientRankSQL); this is how their rows are told apart.
const (
	ClientIOSApp = "freereps_ios"
	ClientHAE    = "hae"
)

type clientKey struct{}

// WithClient marks the ingest in ctx as coming from client. Without it the
// provider assumes Health Auto Export, whose format every path here speaks:
// the REST automation and uploaded export files.
func WithClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, clientKey{}, client)
}

func clientFrom(ctx context.Context) string {
	if c, ok := ctx.Value(clientKey{}).(string); ok {
		return c
	}
	return ClientHAE
}

// Checkpoint domains, one per payload section the iOS app backfills on its own.
// Workout routes are a domain of their own because the app sends them in a
// separate pass after the workouts, so the newest workout says nothing about
// how far the routes have arrived.
const (
	DomainMetrics           = "metrics"
	DomainWorkouts          = "workouts"
	DomainWorkoutRoutes     = "workout_routes"
	DomainActivitySummaries = "activity_summaries"
	DomainStateOfMind       = "state_of_mind"
	DomainCategorySamples   = "category_samples"
)

// raiseNewest records t as the newest time of item when it is later than the
// time already recorded.
func raiseNewest(newest map[string]time.Time, item string, t time.Time) {
	if cur, ok := newest[item]; !ok || t.After(cur) {
		newest[item] = t
	}
}

// advanceCheckpoint records how far this client's data of one domain has been
// stored. Callers invoke it only after the insert of that data returned without
// error, so every sample up to the recorded time is on the server, inserted now
// or already present. A failure is logged and not returned: the data is stored,
// and a checkpoint that stays behind costs the client one redundant fetch.
func (p *Provider) advanceCheckpoint(ctx context.Context, userID int, domain string, newest map[string]time.Time) {
	p.advanceCheckpointCounted(ctx, userID, domain, newest, nil)
}

// advanceCheckpointCounted also adds the rows the insert created, per item, to
// the checkpoints' row counts.
func (p *Provider) advanceCheckpointCounted(ctx context.Context, userID int, domain string, newest map[string]time.Time, added map[string]int64) {
	if err := p.db.AdvanceIngestCheckpoints(ctx, userID, clientFrom(ctx), domain, newest, added); err != nil {
		p.log.Warn("advancing ingest checkpoint", "domain", domain, "error", err)
	}
}

func NewProvider(db *storage.DB, log *slog.Logger) *Provider {
	return &Provider{db: db, log: log}
}

// sleepSyncSources are the providers whose direct sync delivers sleep. Their
// nights reach this endpoint a second time because the provider's app writes
// them into HealthKit and the FreeReps iOS app forwards every category type it
// finds. Withings is absent: its sync reads measurements only.
var sleepSyncSources = []string{"Oura"}

// sleepClaimedBySync reports the source that owns this user's sleep, if that
// source runs its own sync.
//
// The two deliveries describe the same night but not identically: the Oura API
// cuts sleep_phase_5_min into segments on a 5-minute grid, while HealthKit
// carries second-precision bounds and an "In Bed" sample the API never sends.
// The unique index on (start_time, end_time, stage, user_id) therefore lets
// both through, and the stage composition counted the night twice — measured on
// 2026-09-20 at 17.27 hours of stages against 8.6 hours in bed.
//
// Both also carry the same source name, so no priority can separate them after
// the fact. The decision is made here instead, on the category priority the
// user configured: when sleep belongs to a syncing provider, this endpoint
// leaves sleep alone. Everything else in the payload is unaffected.
//
// A priority entry naming a provider that delivers no sleep to this user is
// passed over: Withings always, Oura while it is not connected. The priority
// falls back to the configured global default, which leads with Withings.
// Without this a user with neither provider lost every night this endpoint
// received, and so did a user who connected Withings for a scale
// (https://github.com/meltforce/FreeReps/issues/14).
func (p *Provider) sleepClaimedBySync(ctx context.Context, userID int) (string, bool) {
	priorities := p.db.ResolveSourcePriority(ctx, userID, "sleep")
	var connected map[string]bool
	for _, name := range priorities {
		if !isSyncProvider(name) {
			return "", false
		}
		syncsSleep := false
		for _, s := range sleepSyncSources {
			if strings.EqualFold(name, s) {
				name, syncsSleep = s, true
			}
		}
		if !syncsSleep {
			continue
		}
		if connected == nil {
			providers, err := p.db.DirectSyncProviders(ctx, userID)
			if err != nil {
				p.log.Warn("reading direct sync providers; keeping sleep", "user_id", userID, "error", err)
				return "", false
			}
			connected = make(map[string]bool, len(providers))
			for _, provider := range providers {
				connected[provider] = true
			}
		}
		if connected[name] {
			return name, true
		}
	}
	return "", false
}

// isSyncProvider reports whether a source name belongs to a provider FreeReps
// syncs directly.
func isSyncProvider(name string) bool {
	for _, provider := range knownBundles {
		if strings.EqualFold(name, provider) {
			return true
		}
	}
	return false
}

// Ingest processes a health data JSON payload and stores accepted data.
func (p *Provider) Ingest(ctx context.Context, payload *models.HealthPayload, userID int) (*ingest.Result, error) {
	result := &ingest.Result{}

	policy, err := p.loadSourcePolicy(ctx, userID)
	if err != nil {
		return result, err
	}
	defer func() {
		if result.SourceCopiesDropped > 0 {
			p.log.Info("dropped HealthKit copies of directly synced providers",
				"user_id", userID, "count", result.SourceCopiesDropped,
				"sources", policy.droppedSummary())
		}
	}()

	// Process metrics
	if len(payload.Data.Metrics) > 0 {
		if err := p.processMetrics(ctx, payload.Data.Metrics, userID, result); err != nil {
			return result, fmt.Errorf("processing metrics: %w", err)
		}
	}

	// Process workouts
	if len(payload.Data.Workouts) > 0 {
		if err := p.processWorkouts(ctx, payload.Data.Workouts, userID, policy, result); err != nil {
			return result, fmt.Errorf("processing workouts: %w", err)
		}
	}

	// Process ECG recordings
	if len(payload.Data.ECGRecordings) > 0 {
		if err := p.processECGRecordings(ctx, payload.Data.ECGRecordings, userID, result); err != nil {
			return result, fmt.Errorf("processing ECG recordings: %w", err)
		}
	}

	// Process audiograms
	if len(payload.Data.Audiograms) > 0 {
		if err := p.processAudiograms(ctx, payload.Data.Audiograms, userID, result); err != nil {
			return result, fmt.Errorf("processing audiograms: %w", err)
		}
	}

	// Process activity summaries
	if len(payload.Data.ActivitySummaries) > 0 {
		if err := p.processActivitySummaries(ctx, payload.Data.ActivitySummaries, userID, result); err != nil {
			return result, fmt.Errorf("processing activity summaries: %w", err)
		}
	}

	// Process medications
	if len(payload.Data.Medications) > 0 {
		if err := p.processMedications(ctx, payload.Data.Medications, userID, result); err != nil {
			return result, fmt.Errorf("processing medications: %w", err)
		}
	}

	// Process vision prescriptions
	if len(payload.Data.VisionPrescriptions) > 0 {
		if err := p.processVisionPrescriptions(ctx, payload.Data.VisionPrescriptions, userID, result); err != nil {
			return result, fmt.Errorf("processing vision prescriptions: %w", err)
		}
	}

	// Process state of mind
	if len(payload.Data.StateOfMind) > 0 {
		if err := p.processStateOfMind(ctx, payload.Data.StateOfMind, userID, result); err != nil {
			return result, fmt.Errorf("processing state of mind: %w", err)
		}
	}

	// Process category samples
	if len(payload.Data.CategorySamples) > 0 {
		if err := p.processCategorySamples(ctx, payload.Data.CategorySamples, userID, policy, result); err != nil {
			return result, fmt.Errorf("processing category samples: %w", err)
		}
	}

	// Build message for rejected metrics
	if len(result.RejectedNames) > 0 {
		result.Message = fmt.Sprintf(
			"Some metrics were rejected because they are not in the allowlist: %v. "+
				"Accepted metrics are stored. Check GET /api/v1/allowlist for the full list.",
			result.RejectedNames)
	}

	return result, nil
}

func (p *Provider) processMetrics(ctx context.Context, metrics []models.HealthMetric, userID int, result *ingest.Result) error {
	var healthRows []models.HealthMetricRow
	rejectedSet := map[string]bool{}

	for _, m := range metrics {
		// Check allowlist
		allowed, err := p.db.IsMetricAllowed(ctx, userID, m.Name)
		if err != nil {
			return fmt.Errorf("checking allowlist for %s: %w", m.Name, err)
		}
		if !allowed {
			if !rejectedSet[m.Name] {
				result.RejectedNames = append(result.RejectedNames, m.Name)
				rejectedSet[m.Name] = true
			}
			result.MetricsRejected += len(m.Data)
			continue
		}

		// Handle sleep_analysis separately
		if m.Name == "sleep_analysis" {
			if err := p.processSleep(ctx, m, userID, result); err != nil {
				return fmt.Errorf("processing sleep: %w", err)
			}
			continue
		}

		// Detect metric shape and convert to rows
		for _, raw := range m.Data {
			result.MetricsReceived++

			row, err := convertMetricDataPoint(m.Name, m.Units, raw, userID)
			if err != nil {
				p.log.Warn("skipping data point", "metric", m.Name, "error", err)
				continue
			}
			// Every shape carries the same optional source fields, so they
			// are read once here rather than in each branch of the shape switch.
			// A copy of a directly synced provider is kept: the client rank
			// puts the provider's own rows first (sourcePolicy.resolve).
			var sf models.SourceFields
			_ = json.Unmarshal(raw, &sf)
			row.Source, row.SourceBundle = CanonicalSource(sf.SourceBundle, sf.SourceName), sf.SourceBundle
			row.Client = clientFrom(ctx)
			if _, unknown := normalizeUnits(row); unknown {
				p.log.Warn("storing metric in an unconverted unit",
					"metric", m.Name, "units", m.Units, "canonical", canonicalUnit[m.Name])
			}
			healthRows = append(healthRows, *row)
		}
	}

	// Batch insert health metrics
	if len(healthRows) > 0 {
		inserted, added, err := p.db.InsertHealthMetricsCounted(ctx, healthRows)
		if err != nil {
			return fmt.Errorf("inserting health metrics: %w", err)
		}
		result.MetricsInserted = inserted
		for _, n := range added {
			result.MetricsAdded += n
		}
		result.MetricsSkipped = int64(len(healthRows)) - inserted

		newest := map[string]time.Time{}
		for _, r := range healthRows {
			raiseNewest(newest, r.MetricName, r.Time)
		}
		p.advanceCheckpointCounted(ctx, userID, DomainMetrics, newest, added)

		if err := p.fillSourceWorkouts(ctx, userID, healthRows, result); err != nil {
			return err
		}
	}

	return nil
}

// fillSourceWorkouts derives the heart rate of stored workouts of a named
// source from the heart rate this payload delivered for that source — the Oura
// app's HealthKit copy reaches FreeReps hours before the Oura API's heart rate
// (storage.FillSourceWorkoutsHeartRate). Apple Health rows are left out: their
// workouts carry their own series in the workout payload.
func (p *Provider) fillSourceWorkouts(ctx context.Context, userID int, rows []models.HealthMetricRow, result *ingest.Result) error {
	type span struct{ from, to time.Time }
	spans := map[string]span{}
	for _, r := range rows {
		if r.MetricName != "heart_rate" || r.Source == "" {
			continue
		}
		sp, ok := spans[r.Source]
		if !ok || r.Time.Before(sp.from) {
			sp.from = r.Time
		}
		if !ok || r.Time.After(sp.to) {
			sp.to = r.Time
		}
		spans[r.Source] = sp
	}
	for source, sp := range spans {
		n, err := p.db.FillSourceWorkoutsHeartRate(ctx, userID, source, sp.from, sp.to)
		if err != nil {
			return fmt.Errorf("deriving %s workout heart rate: %w", source, err)
		}
		result.WorkoutHRPoints += n
	}
	return nil
}

// convertMetricDataPoint detects the shape of a metric data point and converts it to a HealthMetricRow.
func convertMetricDataPoint(name, units string, raw json.RawMessage, userID int) (*models.HealthMetricRow, error) {
	row := &models.HealthMetricRow{
		UserID:     userID,
		MetricName: name,
		Units:      units,
	}

	shape := DetectMetricShape(name)
	switch shape {
	case ShapeMinAvgMax:
		var dp models.HeartRateDataPoint
		if err := json.Unmarshal(raw, &dp); err != nil {
			return nil, fmt.Errorf("parsing min/avg/max: %w", err)
		}
		row.Time = dp.Date.Time
		// When the iOS app falls back to individual samples, only qty is set.
		// Promote qty → Min/Avg/Max so the data isn't stored as zeros.
		if dp.Min == 0 && dp.Avg == 0 && dp.Max == 0 && dp.Qty != 0 {
			dp.Min = dp.Qty
			dp.Avg = dp.Qty
			dp.Max = dp.Qty
		}
		row.MinVal = &dp.Min
		row.AvgVal = &dp.Avg
		row.MaxVal = &dp.Max
		if dp.SourceUUID != nil {
			parsed, err := uuid.Parse(*dp.SourceUUID)
			if err == nil {
				row.SourceUUID = &parsed
			}
		}

	case ShapeBloodPressure:
		var dp models.BloodPressureDataPoint
		if err := json.Unmarshal(raw, &dp); err != nil {
			return nil, fmt.Errorf("parsing blood pressure: %w", err)
		}
		row.Time = dp.Date.Time
		row.Systolic = &dp.Systolic
		row.Diastolic = &dp.Diastolic
		if dp.SourceUUID != nil {
			parsed, err := uuid.Parse(*dp.SourceUUID)
			if err == nil {
				row.SourceUUID = &parsed
			}
		}

	default: // ShapeQty
		var dp models.HealthMetricDataPoint
		if err := json.Unmarshal(raw, &dp); err != nil {
			return nil, fmt.Errorf("parsing qty: %w", err)
		}
		row.Time = dp.Date.Time
		row.Qty = &dp.Qty
		if dp.SourceUUID != nil {
			parsed, err := uuid.Parse(*dp.SourceUUID)
			if err == nil {
				row.SourceUUID = &parsed
			}
		}
	}

	return row, nil
}

// aggregatedSleepDate returns the night's date as midnight UTC. Health Auto
// Export sends it with a time and offset ("2026-10-21 00:00:00 -0700"), older
// payloads date-only. The day is read in the offset that was sent: converting
// to UTC first would file a night east of UTC under the previous date.
func aggregatedSleepDate(s string) (time.Time, error) {
	t, err := models.ParseHealthTime(s)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
}

func (p *Provider) processSleep(ctx context.Context, m models.HealthMetric, userID int, result *ingest.Result) error {
	// Sessions and stages both, so the night does not arrive twice in either
	// shape. See sleepClaimedBySync.
	if owner, claimed := p.sleepClaimedBySync(ctx, userID); claimed {
		p.log.Debug("skipping sleep payload",
			"owner", owner, "reason", "sleep is resolved to a source with its own sync")
		return nil
	}

	for _, raw := range m.Data {
		result.MetricsReceived++

		format := DetectSleepFormat(raw)
		switch format {
		case SleepFormatAggregated:
			var dp models.SleepAggregated
			if err := json.Unmarshal(raw, &dp); err != nil {
				p.log.Warn("skipping aggregated sleep point", "error", err)
				continue
			}
			date, err := aggregatedSleepDate(dp.Date)
			if err != nil {
				p.log.Warn("skipping sleep: bad date", "date", dp.Date, "error", err)
				continue
			}
			row := models.SleepSessionRow{
				UserID:     userID,
				Date:       date,
				TotalSleep: dp.TotalSleep,
				Asleep:     dp.Asleep,
				Core:       dp.Core,
				Deep:       dp.Deep,
				REM:        dp.REM,
				InBed:      dp.InBed,
				SleepStart: dp.SleepStart.Time,
				SleepEnd:   dp.SleepEnd.Time,
				InBedStart: dp.InBedStart.Time,
				InBedEnd:   dp.InBedEnd.Time,
			}
			if err := p.db.InsertSleepSession(ctx, row); err != nil {
				return err
			}
			result.SleepSessionsInserted++

			// Also write sleep_analysis to health_metrics for correlation queries.
			// Use noon UTC of the date for a stable timestamp so dedup works
			// across sources (HAE, backfill) that may have different sleepEnd times.
			qty := dp.TotalSleep
			sleepMetric := models.HealthMetricRow{
				Time:       date.Add(12 * time.Hour),
				UserID:     userID,
				MetricName: "sleep_analysis",
				Source:     "Health Auto Export",
				Client:     clientFrom(ctx),
				Units:      "hr",
				Qty:        &qty,
			}
			if _, err := p.db.InsertHealthMetrics(ctx, []models.HealthMetricRow{sleepMetric}); err != nil {
				p.log.Warn("failed to insert sleep_analysis metric", "error", err)
			}

		case SleepFormatUnaggregated:
			var dp models.SleepStage
			if err := json.Unmarshal(raw, &dp); err != nil {
				p.log.Warn("skipping unaggregated sleep point", "error", err)
				continue
			}
			stage, known := models.NormalizeSleepStage(dp.Value)
			if !known {
				p.log.Warn("unknown sleep stage name, storing as-is", "raw", dp.Value)
			}
			stageRow := models.SleepStageRow{
				StartTime:  dp.StartDate.Time,
				EndTime:    dp.EndDate.Time,
				UserID:     userID,
				Stage:      stage,
				DurationHr: dp.Qty,
			}
			inserted, err := p.db.InsertSleepStages(ctx, []models.SleepStageRow{stageRow})
			if err != nil {
				return err
			}
			result.SleepStagesInserted += inserted
			result.NoteSleepStages(stageRow.StartTime, stageRow.EndTime)
		}
	}
	return nil
}

func (p *Provider) processWorkouts(ctx context.Context, workouts []models.HealthWorkout, userID int, policy *sourcePolicy, result *ingest.Result) error {
	for _, w := range workouts {
		result.WorkoutsReceived++

		workoutID, err := uuid.Parse(w.ID)
		if err != nil {
			p.log.Warn("skipping workout: invalid UUID", "id", w.ID, "error", err)
			continue
		}

		source, drop := policy.resolve(w.SourceBundle, w.SourceName)
		if drop {
			result.SourceCopiesDropped++
			continue
		}

		// Marshal the full workout as raw_json for fields we don't explicitly model
		rawJSON, _ := json.Marshal(w)

		row := models.WorkoutRow{
			ID:           workoutID,
			UserID:       userID,
			Name:         ingest.NormalizeWorkoutName(w.Name),
			Source:       source,
			SourceBundle: w.SourceBundle,
			StartTime:    w.Start.Time,
			EndTime:      w.End.Time,
			DurationSec:  w.Duration,
			Location:     w.Location,
			IsIndoor:     w.IsIndoor,
			RawJSON:      rawJSON,
		}

		// Extract quantity fields
		row.ActiveEnergyBurned, row.ActiveEnergyUnits = workoutQuantity(w.ActiveEnergyBurned)
		row.TotalEnergy, row.TotalEnergyUnits = workoutQuantity(w.TotalEnergy)
		if w.Distance != nil {
			row.Distance = &w.Distance.Qty
			row.DistanceUnits = w.Distance.Units
		}
		row.ElevationUp, _ = workoutQuantity(w.ElevationUp)
		row.ElevationDown, _ = workoutQuantity(w.ElevationDown)

		// Extract HR summary
		if w.HeartRate != nil {
			row.AvgHeartRate = &w.HeartRate.Avg.Qty
			row.MaxHeartRate = &w.HeartRate.Max.Qty
			row.MinHeartRate = &w.HeartRate.Min.Qty
		} else {
			if w.AvgHR != nil {
				row.AvgHeartRate = &w.AvgHR.Qty
			}
			if w.MaxHR != nil {
				row.MaxHeartRate = &w.MaxHR.Qty
			}
		}

		// The route pass of the iOS app sends a workout that carries only its
		// route. One whose workout a provider's own sync stored under another
		// id hands its route to that row and is not stored (storage/route_carriers.go).
		carrier := len(w.Route) > 0 && w.SourceBundle == "" && w.SourceName == "" &&
			w.ActiveEnergyBurned == nil && w.TotalEnergy == nil && w.Distance == nil &&
			w.HeartRate == nil && w.AvgHR == nil && len(w.HeartRateData) == 0
		twinned := false
		if carrier {
			twin, found, err := p.db.RouteCarrierTwin(ctx, userID, workoutID, w.Start.Time, w.End.Time)
			if err != nil {
				return err
			}
			if found {
				workoutID, twinned = twin, true
			}
		}

		if !twinned {
			inserted, err := p.db.InsertWorkout(ctx, row)
			if err != nil {
				return fmt.Errorf("inserting workout %s: %w", w.ID, err)
			}
			if inserted {
				result.WorkoutsInserted++
			}
		}

		// Insert HR time-series (ON CONFLICT DO NOTHING — safe for backfill)
		if len(w.HeartRateData) > 0 {
			hrRows := make([]models.WorkoutHRRow, len(w.HeartRateData))
			for i, hr := range w.HeartRateData {
				hrRows[i] = models.WorkoutHRRow{
					Time:         hr.Date.Time,
					WorkoutID:    workoutID,
					UserID:       userID,
					MinBPM:       &hr.Min,
					AvgBPM:       &hr.Avg,
					MaxBPM:       &hr.Max,
					Source:       CanonicalSource(hr.SourceBundle, hr.Source),
					SourceBundle: hr.SourceBundle,
				}
			}
			n, err := p.db.InsertWorkoutHeartRate(ctx, hrRows)
			if err != nil {
				return fmt.Errorf("inserting workout HR: %w", err)
			}
			result.WorkoutHRPoints += n
			if n > 0 {
				if err := p.db.FillMissingWorkoutHeartRateSummary(ctx, userID, workoutID); err != nil {
					return err
				}
			}
		}

		// Store workout events (segments, laps, markers, pauses). They are
		// written even when the workout row already existed, so a workout stored
		// before the app sent events receives them on a later delivery.
		// A route carrier handed to a twin is not stored itself, so it has no
		// row the events could reference.
		if len(w.WorkoutEvents) > 0 && !twinned {
			events := make([]models.WorkoutEventRow, 0, len(w.WorkoutEvents))
			for _, e := range w.WorkoutEvents {
				if e.Type == "" || e.Start.IsZero() {
					continue
				}
				events = append(events, models.WorkoutEventRow{
					Type:        e.Type,
					Start:       e.Start.Time,
					End:         e.End.Time,
					DurationSec: e.Duration,
				})
			}
			if _, err := p.db.InsertWorkoutEvents(ctx, userID, workoutID, events); err != nil {
				return fmt.Errorf("inserting workout events: %w", err)
			}
		}

		// Insert route data
		if len(w.Route) > 0 {
			routeRows := make([]models.WorkoutRouteRow, len(w.Route))
			for i, rp := range w.Route {
				routeRows[i] = models.WorkoutRouteRow{
					Time:               rp.Timestamp.Time,
					WorkoutID:          workoutID,
					UserID:             userID,
					Latitude:           rp.Latitude,
					Longitude:          rp.Longitude,
					Altitude:           &rp.Altitude,
					Speed:              &rp.Speed,
					Course:             &rp.Course,
					HorizontalAccuracy: &rp.HorizontalAccuracy,
					VerticalAccuracy:   &rp.VerticalAccuracy,
				}
			}
			n, err := p.db.InsertWorkoutRoutes(ctx, routeRows)
			if err != nil {
				return fmt.Errorf("inserting workout routes: %w", err)
			}
			result.WorkoutRoutePoints += n
		}
	}

	workoutsNewest, routesNewest := map[string]time.Time{}, map[string]time.Time{}
	for _, w := range workouts {
		if _, err := uuid.Parse(w.ID); err != nil {
			continue
		}
		raiseNewest(workoutsNewest, "", w.Start.Time)
		if len(w.Route) > 0 {
			raiseNewest(routesNewest, "", w.Start.Time)
		}
	}
	p.advanceCheckpoint(ctx, userID, DomainWorkouts, workoutsNewest)
	p.advanceCheckpoint(ctx, userID, DomainWorkoutRoutes, routesNewest)
	return nil
}

func (p *Provider) processECGRecordings(ctx context.Context, recordings []models.ECGRecording, userID int, result *ingest.Result) error {
	for _, rec := range recordings {
		id, err := uuid.Parse(rec.ID)
		if err != nil {
			p.log.Warn("skipping ECG recording: invalid UUID", "id", rec.ID, "error", err)
			continue
		}

		var voltageMeasurements []byte
		if len(rec.VoltageMeasurements) > 0 {
			voltageMeasurements, err = json.Marshal(rec.VoltageMeasurements)
			if err != nil {
				p.log.Warn("skipping ECG recording: failed to marshal voltage measurements", "id", rec.ID, "error", err)
				continue
			}
		}

		row := models.ECGRecordingRow{
			ID:                  id,
			UserID:              userID,
			Classification:      rec.Classification,
			AverageHeartRate:    rec.AverageHeartRate,
			SamplingFrequency:   rec.SamplingFrequency,
			VoltageMeasurements: voltageMeasurements,
			StartDate:           rec.StartDate.Time,
			Source:              CanonicalSource(rec.SourceBundle, rec.Source),
		}

		inserted, err := p.db.InsertECGRecording(ctx, row)
		if err != nil {
			p.log.Warn("failed to insert ECG recording", "id", rec.ID, "error", err)
			continue
		}
		if inserted {
			result.ECGRecordingsInserted++
		}
	}
	return nil
}

func (p *Provider) processAudiograms(ctx context.Context, audiograms []models.Audiogram, userID int, result *ingest.Result) error {
	for _, ag := range audiograms {
		id, err := uuid.Parse(ag.ID)
		if err != nil {
			p.log.Warn("skipping audiogram: invalid UUID", "id", ag.ID, "error", err)
			continue
		}

		var sensitivityPoints []byte
		if len(ag.SensitivityPoints) > 0 {
			sensitivityPoints, err = json.Marshal(ag.SensitivityPoints)
			if err != nil {
				p.log.Warn("skipping audiogram: failed to marshal sensitivity points", "id", ag.ID, "error", err)
				continue
			}
		}

		row := models.AudiogramRow{
			ID:                id,
			UserID:            userID,
			SensitivityPoints: sensitivityPoints,
			StartDate:         ag.StartDate.Time,
			Source:            CanonicalSource(ag.SourceBundle, ag.Source),
		}

		inserted, err := p.db.InsertAudiogram(ctx, row)
		if err != nil {
			p.log.Warn("failed to insert audiogram", "id", ag.ID, "error", err)
			continue
		}
		if inserted {
			result.AudiogramsInserted++
		}
	}
	return nil
}

func (p *Provider) processActivitySummaries(ctx context.Context, summaries []models.ActivitySummary, userID int, result *ingest.Result) error {
	var rows []models.ActivitySummaryRow
	for _, s := range summaries {
		date, err := time.Parse("2006-01-02", s.Date)
		if err != nil {
			p.log.Warn("skipping activity summary: bad date", "date", s.Date, "error", err)
			continue
		}

		rows = append(rows, models.ActivitySummaryRow{
			UserID:           userID,
			Date:             date,
			ActiveEnergy:     s.ActiveEnergy,
			ActiveEnergyGoal: s.ActiveEnergyGoal,
			ExerciseTime:     s.ExerciseTime,
			ExerciseTimeGoal: s.ExerciseTimeGoal,
			StandHours:       s.StandHours,
			StandHoursGoal:   s.StandHoursGoal,
		})
	}

	if len(rows) > 0 {
		inserted, err := p.db.InsertActivitySummaries(ctx, rows)
		if err != nil {
			return fmt.Errorf("inserting activity summaries: %w", err)
		}
		result.ActivitySummariesInserted = inserted

		newest := map[string]time.Time{}
		for _, r := range rows {
			raiseNewest(newest, "", r.Date)
		}
		p.advanceCheckpoint(ctx, userID, DomainActivitySummaries, newest)
	}
	return nil
}

func (p *Provider) processMedications(ctx context.Context, medications []models.Medication, userID int, result *ingest.Result) error {
	for _, med := range medications {
		id, err := uuid.Parse(med.ID)
		if err != nil {
			p.log.Warn("skipping medication: invalid UUID", "id", med.ID, "error", err)
			continue
		}

		row := models.MedicationRow{
			ID:        id,
			UserID:    userID,
			Name:      med.Name,
			Dosage:    med.Dosage,
			LogStatus: med.LogStatus,
			StartDate: med.StartDate.Time,
			Source:    CanonicalSource(med.SourceBundle, med.Source),
		}
		if med.EndDate != nil {
			t := med.EndDate.Time
			row.EndDate = &t
		}

		inserted, err := p.db.InsertMedication(ctx, row)
		if err != nil {
			p.log.Warn("failed to insert medication", "id", med.ID, "error", err)
			continue
		}
		if inserted {
			result.MedicationsInserted++
		}
	}
	return nil
}

func (p *Provider) processVisionPrescriptions(ctx context.Context, prescriptions []models.VisionPrescription, userID int, result *ingest.Result) error {
	for _, vp := range prescriptions {
		id, err := uuid.Parse(vp.ID)
		if err != nil {
			p.log.Warn("skipping vision prescription: invalid UUID", "id", vp.ID, "error", err)
			continue
		}

		var rightEye, leftEye []byte
		if vp.RightEye != nil {
			rightEye, err = json.Marshal(vp.RightEye)
			if err != nil {
				p.log.Warn("skipping vision prescription: failed to marshal right_eye", "id", vp.ID, "error", err)
				continue
			}
		}
		if vp.LeftEye != nil {
			leftEye, err = json.Marshal(vp.LeftEye)
			if err != nil {
				p.log.Warn("skipping vision prescription: failed to marshal left_eye", "id", vp.ID, "error", err)
				continue
			}
		}

		row := models.VisionPrescriptionRow{
			ID:               id,
			UserID:           userID,
			DateIssued:       vp.DateIssued.Time,
			PrescriptionType: vp.PrescriptionType,
			RightEye:         rightEye,
			LeftEye:          leftEye,
			Source:           CanonicalSource(vp.SourceBundle, vp.Source),
		}
		if vp.ExpirationDate != nil {
			t := vp.ExpirationDate.Time
			row.ExpirationDate = &t
		}

		inserted, err := p.db.InsertVisionPrescription(ctx, row)
		if err != nil {
			p.log.Warn("failed to insert vision prescription", "id", vp.ID, "error", err)
			continue
		}
		if inserted {
			result.VisionPrescriptionsInserted++
		}
	}
	return nil
}

func (p *Provider) processStateOfMind(ctx context.Context, records []models.StateOfMind, userID int, result *ingest.Result) error {
	var rows []models.StateOfMindRow
	for _, som := range records {
		id, err := uuid.Parse(som.ID)
		if err != nil {
			p.log.Warn("skipping state of mind: invalid UUID", "id", som.ID, "error", err)
			continue
		}

		rows = append(rows, models.StateOfMindRow{
			ID:           id,
			UserID:       userID,
			Kind:         som.Kind,
			Valence:      som.Valence,
			Labels:       som.Labels,
			Associations: som.Associations,
			StartDate:    som.StartDate.Time,
			Source:       CanonicalSource(som.SourceBundle, som.Source),
		})
	}

	if len(rows) > 0 {
		inserted, err := p.db.InsertStateOfMind(ctx, rows)
		if err != nil {
			return fmt.Errorf("inserting state of mind: %w", err)
		}
		result.StateOfMindInserted = inserted

		newest := map[string]time.Time{}
		for _, r := range rows {
			raiseNewest(newest, "", r.StartDate)
		}
		p.advanceCheckpoint(ctx, userID, DomainStateOfMind, newest)
	}
	return nil
}

func (p *Provider) processCategorySamples(ctx context.Context, samples []models.CategorySample, userID int, policy *sourcePolicy, result *ingest.Result) error {
	// Resolve sources first: a dropped copy must not reach the sleep stages
	// derived further down either.
	kept := samples[:0:0]
	for _, cs := range samples {
		source, drop := policy.resolve(cs.SourceBundle, cs.Source)
		if drop {
			result.SourceCopiesDropped++
			continue
		}
		cs.Source = source
		kept = append(kept, cs)
	}
	samples = kept

	var rows []models.CategorySampleRow
	for _, cs := range samples {
		id, err := uuid.Parse(cs.ID)
		if err != nil {
			p.log.Warn("skipping category sample: invalid UUID", "id", cs.ID, "error", err)
			continue
		}

		rows = append(rows, models.CategorySampleRow{
			ID:           id,
			UserID:       userID,
			Type:         cs.Type,
			Value:        cs.Value,
			ValueLabel:   cs.ValueLabel,
			StartDate:    cs.StartDate.Time,
			EndDate:      cs.EndDate.Time,
			Source:       cs.Source,
			SourceBundle: cs.SourceBundle,
		})
	}

	if len(rows) > 0 {
		inserted, err := p.db.InsertCategorySamples(ctx, rows)
		if err != nil {
			return fmt.Errorf("inserting category samples: %w", err)
		}
		result.CategorySamplesInserted = inserted
	}

	// The checkpoint covers the sleep stages derived below as well, so it
	// advances only once they are stored too.
	newest := map[string]time.Time{}
	for _, r := range rows {
		raiseNewest(newest, "", r.StartDate)
	}

	// Extract sleep stages from sleep category samples.
	if owner, claimed := p.sleepClaimedBySync(ctx, userID); claimed {
		p.log.Debug("skipping sleep stages from category samples",
			"owner", owner, "reason", "sleep is resolved to a source with its own sync")
		p.advanceCheckpoint(ctx, userID, DomainCategorySamples, newest)
		return nil
	}

	var sleepStages []models.SleepStageRow
	for _, cs := range samples {
		if !strings.EqualFold(cs.Type, "HKCategoryTypeIdentifierSleepAnalysis") &&
			!strings.EqualFold(cs.Type, "sleep_analysis") &&
			!strings.Contains(strings.ToLower(cs.Type), "sleep") {
			continue
		}
		if cs.ValueLabel == nil {
			continue
		}
		label := *cs.ValueLabel
		// Strip "Asleep " prefix: "Asleep Core" → "Core", "Asleep Deep" → "Deep", etc.
		if after, ok := strings.CutPrefix(label, "Asleep "); ok {
			if after == "Unspecified" {
				label = "Asleep"
			} else {
				label = after
			}
		}
		stage, known := models.NormalizeSleepStage(label)
		if !known {
			p.log.Warn("unknown sleep stage from category sample, storing as-is", "raw", label)
		}
		sleepStages = append(sleepStages, models.SleepStageRow{
			StartTime:    cs.StartDate.Time,
			EndTime:      cs.EndDate.Time,
			UserID:       userID,
			Stage:        stage,
			DurationHr:   cs.EndDate.Time.Sub(cs.StartDate.Time).Hours(),
			Source:       cs.Source,
			SourceBundle: cs.SourceBundle,
		})
	}
	if len(sleepStages) > 0 {
		inserted, err := p.db.InsertSleepStages(ctx, sleepStages)
		if err != nil {
			return fmt.Errorf("inserting sleep stages from category samples: %w", err)
		}
		result.SleepStagesInserted += inserted
		for _, s := range sleepStages {
			result.NoteSleepStages(s.StartTime, s.EndTime)
		}
	}

	p.advanceCheckpoint(ctx, userID, DomainCategorySamples, newest)
	return nil
}
