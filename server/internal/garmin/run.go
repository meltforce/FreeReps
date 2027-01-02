package garmin

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/claude/freereps/internal/ingest"
	"github.com/claude/freereps/internal/models"
	"github.com/claude/freereps/internal/storage"
	"github.com/google/uuid"
	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
)

// workoutNamespace is the UUID namespace for workout ids derived from Garmin
// activity ids.
var workoutNamespace = uuid.MustParse("aba7b810-9dad-11d1-80b4-00c04fd430c8")

// errNotARun marks a file that holds something other than a single run.
var errNotARun = errors.New("not a single run")

// workoutID includes the user: workouts.id is unique across users, and two
// FreeReps users can connect the same Garmin account.
func workoutID(userID int, activityID int64) uuid.UUID {
	return uuid.NewSHA1(workoutNamespace, fmt.Appendf(nil, "garmin:%d:%d", userID, activityID))
}

// ParseRun reads a FIT activity file. The file comes from outside, so a panic of
// the decoder on malformed input is turned into an error instead of taking the
// server down.
func ParseRun(data []byte, userID int, activityID int64) (run storage.GarminRun, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("decoding the FIT file: %v", r)
		}
	}()

	fit, err := decoder.New(bytes.NewReader(data)).Decode()
	if err != nil {
		return run, fmt.Errorf("decoding the FIT file: %w", err)
	}
	activity := filedef.NewActivity(fit.Messages...)
	if len(activity.Sessions) == 0 {
		return run, errors.New("the FIT file has no session")
	}
	s := activity.Sessions[0]
	if len(activity.Sessions) > 1 || s.Sport != typedef.SportRunning {
		return run, errNotARun
	}
	if s.StartTime.IsZero() {
		return run, errors.New("the session has no start time")
	}

	id := workoutID(userID, activityID)
	hr, route := mapRecords(activity.Records, userID, id)

	// Elapsed time includes pauses and gives the end, timer time excludes them
	// and is the duration, as HealthKit counts it.
	end := s.Timestamp
	if v := finite(s.TotalElapsedTimeScaled()); v != nil {
		end = s.StartTime.Add(time.Duration(*v * float64(time.Second)))
	}
	if !end.After(s.StartTime) {
		return run, errors.New("the session has no duration")
	}
	duration := end.Sub(s.StartTime).Seconds()
	if v := finite(s.TotalTimerTimeScaled()); v != nil && *v > 0 {
		duration = *v
	}

	w := models.WorkoutRow{
		ID:            id,
		UserID:        userID,
		Name:          ingest.NormalizeWorkoutName("running"),
		Source:        storage.GarminSource,
		StartTime:     s.StartTime.UTC(),
		EndTime:       end.UTC(),
		DurationSec:   duration,
		IsIndoor:      indoor(s.SubSport, len(route) > 0),
		Distance:      finite(s.TotalDistanceScaled()),
		AvgHeartRate:  bpm(s.AvgHeartRate),
		MaxHeartRate:  bpm(s.MaxHeartRate),
		MinHeartRate:  bpm(s.MinHeartRate),
		ElevationUp:   uint16Value(s.TotalAscent),
		ElevationDown: uint16Value(s.TotalDescent),
		// Garmin's calories include the resting share, so they are the total
		// and not the active energy.
		TotalEnergy: uint16Value(s.TotalCalories),
	}
	if w.Distance != nil {
		w.DistanceUnits = "m"
	}
	if w.TotalEnergy != nil {
		w.TotalEnergyUnits = "kcal"
	}
	fillHeartRateSummary(&w, hr)

	return storage.GarminRun{ActivityID: activityID, Workout: w, HeartRate: hr, Route: route, FIT: data}, nil
}

func mapRecords(records []*mesgdef.Record, userID int, id uuid.UUID) ([]models.WorkoutHRRow, []models.WorkoutRouteRow) {
	var hr []models.WorkoutHRRow
	var route []models.WorkoutRouteRow
	for _, r := range records {
		if r.Timestamp.IsZero() {
			continue
		}
		at := r.Timestamp.UTC()
		if v := bpm(r.HeartRate); v != nil {
			hr = append(hr, models.WorkoutHRRow{
				Time: at, WorkoutID: id, UserID: userID,
				MinBPM: v, AvgBPM: v, MaxBPM: v, Source: storage.GarminSource,
			})
		}
		if r.PositionLat == basetype.Sint32Invalid || r.PositionLong == basetype.Sint32Invalid ||
			(r.PositionLat == 0 && r.PositionLong == 0) {
			continue
		}
		p := models.WorkoutRouteRow{
			Time: at, WorkoutID: id, UserID: userID,
			Latitude: r.PositionLatDegrees(), Longitude: r.PositionLongDegrees(),
			Altitude: finite(r.EnhancedAltitudeScaled()),
			Speed:    finite(r.EnhancedSpeedScaled()),
		}
		// Older watches fill only the 16-bit fields.
		if p.Altitude == nil {
			p.Altitude = finite(r.AltitudeScaled())
		}
		if p.Speed == nil {
			p.Speed = finite(r.SpeedScaled())
		}
		if r.GpsAccuracy != basetype.Uint8Invalid {
			v := float64(r.GpsAccuracy)
			p.HorizontalAccuracy = &v
		}
		route = append(route, p)
	}
	return hr, route
}

// fillHeartRateSummary computes what the session leaves out; most watches write
// no minimum.
func fillHeartRateSummary(w *models.WorkoutRow, hr []models.WorkoutHRRow) {
	if len(hr) == 0 {
		return
	}
	lo, hi, sum := math.Inf(1), math.Inf(-1), 0.0
	for _, r := range hr {
		lo, hi, sum = min(lo, *r.AvgBPM), max(hi, *r.AvgBPM), sum+*r.AvgBPM
	}
	avg := sum / float64(len(hr))
	if w.AvgHeartRate == nil {
		w.AvgHeartRate = &avg
	}
	if w.MaxHeartRate == nil {
		w.MaxHeartRate = &hi
	}
	if w.MinHeartRate == nil {
		w.MinHeartRate = &lo
	}
}

// indoor is nil when the file does not tell.
func indoor(sub typedef.SubSport, hasRoute bool) *bool {
	yes, no := true, false
	switch sub {
	case typedef.SubSportTreadmill, typedef.SubSportIndoorRunning, typedef.SubSportVirtualActivity:
		return &yes
	}
	if hasRoute {
		return &no
	}
	return nil
}

// bpm drops FIT's invalid marker and the 0 some watches write without a reading.
func bpm(v uint8) *float64 {
	if v == 0 || v == basetype.Uint8Invalid {
		return nil
	}
	f := float64(v)
	return &f
}

func uint16Value(v uint16) *float64 {
	if v == basetype.Uint16Invalid {
		return nil
	}
	f := float64(v)
	return &f
}

// finite drops the NaN a scaled field returns for an invalid value.
func finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
