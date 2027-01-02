package whoop

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func scored(start, end string, light, deep, rem, inBed float64) Sleep {
	s, _ := time.Parse(time.RFC3339, start)
	e, _ := time.Parse(time.RFC3339, end)
	ms := func(h float64) int64 { return int64(h * milliPerHour) }
	return Sleep{Start: s, End: e, ScoreState: stateScored, Score: &SleepScore{StageSummary{
		InBedMilli: ms(inBed), LightMilli: ms(light), SlowWaveMilli: ms(deep), REMMilli: ms(rem),
	}}}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// TestMapDocumentedSleep decodes a record in the documented shape. It catches a
// misspelled field, which decodes to zero without an error, and light and slow
// wave sleep landing in the wrong stage.
func TestMapDocumentedSleep(t *testing.T) {
	const page = `{"records":[{"start":"2026-03-01T22:30:00.000Z","end":"2026-03-02T06:30:00.000Z",
		"timezone_offset":"+01:00","nap":false,"score_state":"SCORED","score":{"stage_summary":{
		"total_in_bed_time_milli":28800000,"total_awake_time_milli":1800000,"total_no_data_time_milli":0,
		"total_light_sleep_time_milli":14400000,"total_slow_wave_sleep_time_milli":5400000,
		"total_rem_sleep_time_milli":7200000}}}],"next_token":""}`
	var p sleepPage
	if err := json.Unmarshal([]byte(page), &p); err != nil {
		t.Fatal(err)
	}
	nights, _ := MapNights(p.Records, 7, berlin(t))
	if len(nights) != 1 {
		t.Fatalf("%d nights, want 1", len(nights))
	}
	n := nights[0]
	if n.UserID != 7 || n.Date.Format(time.DateOnly) != "2026-03-02" {
		t.Errorf("user %d, date %s", n.UserID, n.Date)
	}
	if !near(n.Core, 4) || !near(n.Deep, 1.5) || !near(n.REM, 2) || !near(n.TotalSleep, 7.5) || !near(n.InBed, 8) {
		t.Errorf("core %.2f deep %.2f rem %.2f total %.2f in bed %.2f", n.Core, n.Deep, n.REM, n.TotalSleep, n.InBed)
	}
}

// TestNightIsDatedInServerZone catches a night dated by UTC, which would put it
// on another date than the same night from Apple Health.
func TestNightIsDatedInServerZone(t *testing.T) {
	// Ends 00:30 on the 3rd in Berlin, 23:30 on the 2nd in UTC.
	nights, _ := MapNights([]Sleep{scored("2026-03-02T17:00:00Z", "2026-03-02T23:30:00Z", 4, 1, 1, 6.5)}, 1, berlin(t))
	if got := nights[0].Date.Format(time.DateOnly); got != "2026-03-03" {
		t.Errorf("date = %s, want 2026-03-03", got)
	}
}

// TestNapAddsToTheDay catches a nap replacing the night of its date, and the
// day taking its bedtime from the nap.
func TestNapAddsToTheDay(t *testing.T) {
	night := scored("2026-03-01T22:00:00Z", "2026-03-02T06:00:00Z", 4, 1, 2, 8)
	nap := scored("2026-03-02T13:00:00Z", "2026-03-02T14:00:00Z", 0.5, 0.25, 0, 1)
	for _, sleeps := range [][]Sleep{{nap, night}, {night, nap}} {
		nights, _ := MapNights(sleeps, 1, berlin(t))
		if len(nights) != 1 {
			t.Fatalf("%d sessions, want 1", len(nights))
		}
		n := nights[0]
		if !near(n.TotalSleep, 7.75) || !near(n.Core, 4.5) || !near(n.Deep, 1.25) || !near(n.InBed, 9) {
			t.Errorf("total %.2f core %.2f deep %.2f in bed %.2f", n.TotalSleep, n.Core, n.Deep, n.InBed)
		}
		if !n.SleepStart.Equal(night.Start) || !n.SleepEnd.Equal(night.End) {
			t.Errorf("times %s to %s are not the night's", n.SleepStart, n.SleepEnd)
		}
	}
}

// TestTimesOfTheLongestSleep catches a nap giving the day its bedtime because
// the naps before it were added up and compared as one sleep. WHOOP lists the
// newest sleep first.
func TestTimesOfTheLongestSleep(t *testing.T) {
	night := scored("2026-03-01T23:00:00Z", "2026-03-02T03:00:00Z", 2, 1, 1, 4)
	noon := scored("2026-03-02T11:00:00Z", "2026-03-02T14:00:00Z", 3, 0, 0, 3)
	evening := scored("2026-03-02T17:00:00Z", "2026-03-02T19:00:00Z", 2, 0, 0, 2)
	for _, sleeps := range [][]Sleep{{evening, noon, night}, {night, noon, evening}, {noon, night, evening}} {
		nights, _ := MapNights(sleeps, 1, berlin(t))
		if len(nights) != 1 || !near(nights[0].TotalSleep, 9) {
			t.Fatalf("nights = %+v, want one of 9 h", nights)
		}
		if n := nights[0]; !n.SleepStart.Equal(night.Start) || !n.SleepEnd.Equal(night.End) || !n.InBedStart.Equal(night.Start) {
			t.Errorf("times %s to %s are not the night's", n.SleepStart, n.SleepEnd)
		}
	}
}

// TestUnfinishedScoresAreNotStored catches a day stored with its nap alone
// while the night is still being scored, and an unscorable sleep stored as zero
// hours or holding back the rest of its day.
func TestUnfinishedScoresAreNotStored(t *testing.T) {
	pending := scored("2026-03-01T22:00:00Z", "2026-03-02T06:00:00Z", 0, 0, 0, 0)
	pending.ScoreState, pending.Score = statePending, nil
	unscorable := scored("2026-03-04T13:00:00Z", "2026-03-04T14:00:00Z", 0, 0, 0, 0)
	unscorable.ScoreState, unscorable.Score = "UNSCORABLE", nil

	nights, counts := MapNights([]Sleep{
		pending,
		scored("2026-03-02T13:00:00Z", "2026-03-02T14:00:00Z", 1, 0, 0, 1),
		unscorable,
		scored("2026-03-03T22:00:00Z", "2026-03-04T06:00:00Z", 4, 1, 2, 8),
	}, 1, berlin(t))
	if len(nights) != 1 || nights[0].Date.Format(time.DateOnly) != "2026-03-04" {
		t.Fatalf("nights = %+v, want only 2026-03-04", nights)
	}
	if counts != (nightCounts{fetched: 4, pending: 1, unscorable: 1}) {
		t.Errorf("counts = %+v", counts)
	}
}

// TestSyncWindow catches the first day of the range being stored: a night that
// started before the range is missing from it, and only the nap would count.
// The dates span the change to summer time on 2026-03-29.
func TestSyncWindow(t *testing.T) {
	loc := berlin(t)
	last := time.Date(2026, 3, 31, 1, 0, 0, 0, loc)
	from, first := syncWindow(&last, loc)
	if want := time.Date(2026, 3, 27, 0, 0, 0, 0, loc); !from.Equal(want) {
		t.Errorf("from = %s, want %s", from, want)
	}
	if want := time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC); !first.Equal(want) {
		t.Errorf("first date = %s, want %s", first, want)
	}
	if from, _ := syncWindow(nil, loc); !from.IsZero() {
		t.Errorf("first sync starts at %s, want the whole history", from)
	}
}
