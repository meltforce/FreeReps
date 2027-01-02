package whoop

import "time"

// Score states of a sleep. The score object is present only when scored.
const (
	stateScored  = "SCORED"
	statePending = "PENDING_SCORE"
)

// Sleep is one sleep activity, a night or a nap. Only the fields FreeReps
// reads are listed; see specs/whoop-api.md.
type Sleep struct {
	Start      time.Time   `json:"start"`
	End        time.Time   `json:"end"`
	ScoreState string      `json:"score_state"`
	Score      *SleepScore `json:"score"`
}

// SleepScore carries the stage totals. WHOOP's own ratings (performance,
// consistency, efficiency) are left out on purpose.
type SleepScore struct {
	StageSummary StageSummary `json:"stage_summary"`
}

// StageSummary holds the milliseconds per stage.
type StageSummary struct {
	InBedMilli    int64 `json:"total_in_bed_time_milli"`
	LightMilli    int64 `json:"total_light_sleep_time_milli"`
	SlowWaveMilli int64 `json:"total_slow_wave_sleep_time_milli"`
	REMMilli      int64 `json:"total_rem_sleep_time_milli"`
}

// sleepPage is one page of the sleep collection. NextToken is empty on the
// last one.
type sleepPage struct {
	Records   []Sleep `json:"records"`
	NextToken string  `json:"next_token"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
}
