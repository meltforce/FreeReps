package ingest

import "time"

// Result holds the outcome of an ingest operation.
type Result struct {
	MetricsReceived int      `json:"metrics_received"`
	MetricsInserted int64    `json:"metrics_inserted"`
	// MetricsAdded counts the rows that did not exist before; MetricsInserted
	// counts changed rows as well.
	MetricsAdded int64 `json:"metrics_added"`
	MetricsSkipped  int64    `json:"metrics_skipped"`
	MetricsRejected int      `json:"metrics_rejected"`
	RejectedNames   []string `json:"rejected_names,omitempty"`

	SleepSessionsInserted int `json:"sleep_sessions_inserted,omitempty"`
	SleepStagesInserted   int64 `json:"sleep_stages_inserted,omitempty"`
	// SleepStagesFrom and SleepStagesTo bound the stages this request carried,
	// which is the part of the sleep sessions that has to be derived again.
	SleepStagesFrom time.Time `json:"-"`
	SleepStagesTo   time.Time `json:"-"`

	WorkoutsReceived int   `json:"workouts_received,omitempty"`
	WorkoutsInserted int   `json:"workouts_inserted,omitempty"`
	WorkoutHRPoints  int64 `json:"workout_hr_points,omitempty"`
	WorkoutRoutePoints int64 `json:"workout_route_points,omitempty"`

	SetsReceived int   `json:"sets_received"`
	SetsInserted int64 `json:"sets_inserted"`

	ECGRecordingsInserted    int   `json:"ecg_recordings_inserted,omitempty"`
	AudiogramsInserted       int   `json:"audiograms_inserted,omitempty"`
	ActivitySummariesInserted int64 `json:"activity_summaries_inserted,omitempty"`
	MedicationsInserted      int   `json:"medications_inserted,omitempty"`
	VisionPrescriptionsInserted int `json:"vision_prescriptions_inserted,omitempty"`
	StateOfMindInserted      int64 `json:"state_of_mind_inserted,omitempty"`
	CategorySamplesInserted  int64 `json:"category_samples_inserted,omitempty"`

	// SourceCopiesDropped counts workouts and category samples a provider
	// wrote into HealthKit that FreeReps also syncs from that provider directly
	// (health.sourcePolicy).
	SourceCopiesDropped int `json:"source_copies_dropped,omitempty"`

	Message string `json:"message,omitempty"`
}

// NoteSleepStages widens the bounds of the sleep stages this request carried.
func (r *Result) NoteSleepStages(start, end time.Time) {
	if r.SleepStagesFrom.IsZero() || start.Before(r.SleepStagesFrom) {
		r.SleepStagesFrom = start
	}
	if end.After(r.SleepStagesTo) {
		r.SleepStagesTo = end
	}
}
