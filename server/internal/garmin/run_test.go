package garmin

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/muktihari/fit/profile/typedef"
)

var testStart = time.Date(2021, 5, 1, 6, 0, 0, 0, time.UTC)

// TestParseRunMapsUnits catches a wrong scale: FIT stores centimetres,
// milliseconds and semicircles, and a wrong factor raises no error downstream.
// It also catches a duration that counts the pauses.
func TestParseRunMapsUnits(t *testing.T) {
	run, err := ParseRun(buildFIT(t, testRun{start: testStart, elapsed: 30 * time.Minute, paused: 2 * time.Minute}), 1, 77)
	if err != nil {
		t.Fatal(err)
	}
	w := run.Workout
	if w.Name != "Running" || w.Source != "Garmin" {
		t.Errorf("name %q source %q", w.Name, w.Source)
	}
	if !w.StartTime.Equal(testStart) || !w.EndTime.Equal(testStart.Add(30*time.Minute)) || w.DurationSec != 28*60 {
		t.Errorf("start %s end %s duration %v", w.StartTime, w.EndTime, w.DurationSec)
	}
	if w.Distance == nil || *w.Distance != 5000 || w.DistanceUnits != "m" {
		t.Errorf("distance %v %q, want 5000 m", w.Distance, w.DistanceUnits)
	}
	if w.TotalEnergy == nil || *w.TotalEnergy != 400 || w.TotalEnergyUnits != "kcal" || w.ActiveEnergyBurned != nil {
		t.Errorf("energy %v %q active %v", w.TotalEnergy, w.TotalEnergyUnits, w.ActiveEnergyBurned)
	}
	if w.ElevationUp == nil || *w.ElevationUp != 42 || w.ElevationDown != nil {
		t.Errorf("elevation up %v down %v, want 42 and none", w.ElevationUp, w.ElevationDown)
	}
	if w.IsIndoor == nil || *w.IsIndoor {
		t.Errorf("indoor %v, want false for a run with a route", w.IsIndoor)
	}
	if len(run.HeartRate) != 361 || len(run.Route) != 361 {
		t.Fatalf("%d heart rate and %d route points, want 361 each", len(run.HeartRate), len(run.Route))
	}
	if p := run.Route[1]; math.Abs(p.Latitude-10.0001) > 1e-6 || math.Abs(p.Longitude-20) > 1e-6 ||
		p.Altitude == nil || *p.Altitude != 35 || p.Speed == nil || math.Abs(*p.Speed-2.8) > 1e-9 {
		t.Errorf("route point %+v", p)
	}
	// The session carries no heart rate summary; it comes from the records.
	if w.MinHeartRate == nil || *w.MinHeartRate != 150 || w.MaxHeartRate == nil || *w.MaxHeartRate != 169 {
		t.Errorf("heart rate min %v max %v, want 150 and 169", w.MinHeartRate, w.MaxHeartRate)
	}
}

// TestParseRunLeavesMissingValuesOut catches FIT's invalid markers stored as
// readings: 255 bpm, or a route point at 180 degrees.
func TestParseRunLeavesMissingValuesOut(t *testing.T) {
	run, err := ParseRun(buildFIT(t, testRun{
		start: testStart, elapsed: 10 * time.Minute, sub: typedef.SubSportTreadmill, noGPS: true, noHR: true,
	}), 1, 77)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.HeartRate) != 0 || len(run.Route) != 0 || run.Workout.AvgHeartRate != nil {
		t.Errorf("%d heart rate, %d route points, avg %v, want none", len(run.HeartRate), len(run.Route), run.Workout.AvgHeartRate)
	}
	if run.Workout.IsIndoor == nil || !*run.Workout.IsIndoor {
		t.Errorf("indoor %v, want true on a treadmill", run.Workout.IsIndoor)
	}
}

// TestParseRunRefusesOtherActivities catches a ride or a triathlon stored as one
// run.
func TestParseRunRefusesOtherActivities(t *testing.T) {
	for name, r := range map[string]testRun{
		"ride":       {start: testStart, elapsed: time.Minute, sport: typedef.SportCycling},
		"multisport": {start: testStart, elapsed: time.Minute, sessions: 3},
	} {
		if _, err := ParseRun(buildFIT(t, r), 1, 77); !errors.Is(err, errNotARun) {
			t.Errorf("%s: error %v, want errNotARun", name, err)
		}
	}
}

// TestParseRunSurvivesCorruptFiles catches a malformed download that panics in
// the decoder or passes as an empty run.
func TestParseRunSurvivesCorruptFiles(t *testing.T) {
	good := buildFIT(t, testRun{start: testStart, elapsed: time.Minute})
	flipped := append([]byte(nil), good...)
	for i := 40; i < len(flipped); i += 7 {
		flipped[i] ^= 0xff
	}
	for name, data := range map[string][]byte{
		"empty": nil, "text": []byte("<html>error</html>"), "truncated": good[:len(good)/2], "flipped": flipped,
	} {
		if _, err := ParseRun(data, 1, 77); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
