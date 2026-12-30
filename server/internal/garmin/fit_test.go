package garmin

import (
	"archive/zip"
	"bytes"
	"testing"
	"time"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
)

// testRun describes a synthetic activity. No recorded file goes into this
// repository, because it is public.
type testRun struct {
	start    time.Time
	elapsed  time.Duration
	paused   time.Duration
	sport    typedef.Sport
	sub      typedef.SubSport
	sessions int
	noGPS    bool
	noHR     bool
}

// buildFIT encodes one record every five seconds, 150 bpm rising to 169 and a
// route heading north from an invented point.
func buildFIT(t *testing.T, r testRun) []byte {
	t.Helper()
	if r.sport == 0 {
		r.sport = typedef.SportRunning
	}
	if r.sessions == 0 {
		r.sessions = 1
	}
	end := r.start.Add(r.elapsed)
	a := filedef.NewActivity()
	a.FileId = *mesgdef.NewFileId(nil).SetType(typedef.FileActivity).
		SetManufacturer(typedef.ManufacturerGarmin).SetTimeCreated(r.start)
	for i := 0; time.Duration(i)*5*time.Second <= r.elapsed; i++ {
		rec := mesgdef.NewRecord(nil).SetTimestamp(r.start.Add(time.Duration(i) * 5 * time.Second))
		if !r.noHR {
			rec.SetHeartRate(uint8(150 + i%20))
		}
		if !r.noGPS {
			rec.SetPositionLatDegrees(10 + float64(i)*0.0001).SetPositionLongDegrees(20).
				SetEnhancedAltitudeScaled(35).SetEnhancedSpeedScaled(2.8)
		}
		a.Records = append(a.Records, rec)
	}
	for range r.sessions {
		a.Sessions = append(a.Sessions, mesgdef.NewSession(nil).
			SetTimestamp(end).SetStartTime(r.start).
			SetTotalElapsedTimeScaled(r.elapsed.Seconds()).
			SetTotalTimerTimeScaled((r.elapsed - r.paused).Seconds()).
			SetTotalDistanceScaled(5000).SetTotalCalories(400).SetTotalAscent(42).
			SetSport(r.sport).SetSubSport(r.sub))
	}
	a.Activity = mesgdef.NewActivity(nil).SetTimestamp(end).SetNumSessions(uint16(r.sessions)).SetType(typedef.ActivityManual)

	fit := a.ToFIT(nil)
	var buf bytes.Buffer
	if err := encoder.New(&buf).Encode(&fit); err != nil {
		t.Fatalf("encoding the test file: %v", err)
	}
	return buf.Bytes()
}

func zipped(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
