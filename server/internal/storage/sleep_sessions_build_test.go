package storage

import (
	"math"
	"testing"
	"time"

	"github.com/claude/freereps/internal/models"
)

func dec(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC)
}

func stageRow(source, name string, start, end time.Time) models.SleepStageRow {
	return models.SleepStageRow{StartTime: start, EndTime: end, UserID: 1, Stage: name, Source: source}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// watchNight is an Apple Watch night from 23:00 on `day` to 07:00 the next
// day: 4 h core, 1.5 h deep, 2 h REM, 0.5 h awake. Apple sources are stored
// under the empty source name.
func watchNight(day int) []models.SleepStageRow {
	return []models.SleepStageRow{
		stageRow("", "Core", dec(day, 23, 0), dec(day+1, 1, 0)),
		stageRow("", "Deep", dec(day+1, 1, 0), dec(day+1, 2, 30)),
		stageRow("", "Awake", dec(day+1, 2, 30), dec(day+1, 3, 0)),
		stageRow("", "REM", dec(day+1, 3, 0), dec(day+1, 5, 0)),
		stageRow("", "Core", dec(day+1, 5, 0), dec(day+1, 7, 0)),
	}
}

// Two apps tracking the same night both write it into HealthKit with different
// sample bounds. Adding their samples up gave a sleep time above the time in
// bed (GitHub issue 14: efficiency over 100 %). The session takes its sleep
// from one source, and its time in bed from that source too: AutoSleep's
// "In Bed" block ran hours past the last watch stage and was set against the
// watch's sleep time.
func TestOverlappingSourcesCountTheNightOnce(t *testing.T) {
	stages := append(watchNight(1),
		stageRow("AutoSleep", "In Bed", dec(1, 22, 45), dec(2, 10, 0)),
		stageRow("AutoSleep", "Asleep", dec(1, 23, 10), dec(2, 6, 50)),
	)

	got := buildSleepSessions(stages, 1, []string{"Withings", "Oura", ""}, time.UTC)
	if len(got) != 1 {
		t.Fatalf("got %d sessions, want 1", len(got))
	}
	s := got[0]
	if !near(s.TotalSleep, 7.5) || !near(s.Core, 4) || !near(s.Deep, 1.5) || !near(s.REM, 2) {
		t.Errorf("sleep = %.2f (core %.2f, deep %.2f, rem %.2f), want 7.5 (4, 1.5, 2)", s.TotalSleep, s.Core, s.Deep, s.REM)
	}
	if !near(s.InBed, 8) || !s.InBedEnd.Equal(dec(2, 7, 0)) {
		t.Errorf("in bed = %.2f until %s, want 8 until 07:00 — the watch's own samples", s.InBed, s.InBedEnd)
	}
	if !s.Date.Equal(dec(2, 0, 0)) {
		t.Errorf("date = %s, want 2026-12-02", s.Date)
	}
}

// The source priority decides between sources, not the amount of data: with
// AutoSleep ranked first, its unstaged night is the session, although the
// watch reported more detail.
func TestSourcePriorityPicksTheSleepSource(t *testing.T) {
	stages := append(watchNight(1),
		stageRow("AutoSleep", "Asleep", dec(1, 23, 10), dec(2, 6, 50)),
	)

	got := buildSleepSessions(stages, 1, []string{"AutoSleep", ""}, time.UTC)
	if len(got) != 1 {
		t.Fatalf("got %d sessions, want 1", len(got))
	}
	if s := got[0]; !near(s.TotalSleep, 7+40.0/60) || s.Core != 0 || s.Deep != 0 || s.REM != 0 {
		t.Errorf("sleep = %.3f (core %.2f, deep %.2f, rem %.2f), want 7.667 without stages", s.TotalSleep, s.Core, s.Deep, s.REM)
	}
}

// A night that only holds unstaged "Asleep" samples was stored with a total
// sleep of zero, because only Core, Deep and REM were counted.
func TestUnstagedSleepCountsAsSleep(t *testing.T) {
	got := buildSleepSessions([]models.SleepStageRow{
		stageRow("AutoSleep", "In Bed", dec(1, 22, 30), dec(2, 7, 0)),
		stageRow("AutoSleep", "Asleep", dec(1, 23, 0), dec(2, 6, 30)),
	}, 1, nil, time.UTC)

	if len(got) != 1 {
		t.Fatalf("got %d sessions, want 1", len(got))
	}
	if s := got[0]; !near(s.TotalSleep, 7.5) || !near(s.InBed, 8.5) {
		t.Errorf("sleep = %.2f, in bed = %.2f, want 7.5 and 8.5", s.TotalSleep, s.InBed)
	}
}

// With nights split at a 12 hour gap, a nap at midday joined the night before
// and the night after into one session, and the day between them counted as
// time in bed (GitHub issue 14: close to 24 hours in bed).
func TestNapDoesNotJoinTwoNights(t *testing.T) {
	stages := append(watchNight(1), watchNight(2)...)
	stages = append(stages, stageRow("", "Core", dec(2, 14, 0), dec(2, 14, 40)))

	got := buildSleepSessions(stages, 1, nil, time.UTC)
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2", len(got))
	}
	// The nap ends on the date the first night ended on and adds to it.
	if s := got[0]; !near(s.TotalSleep, 7.5+40.0/60) || !near(s.InBed, 8+40.0/60) {
		t.Errorf("first: sleep = %.3f, in bed = %.3f, want 8.167 and 8.667", s.TotalSleep, s.InBed)
	}
	if s := got[0]; !s.SleepStart.Equal(dec(1, 23, 0)) || !s.SleepEnd.Equal(dec(2, 7, 0)) {
		t.Errorf("first: %s to %s, want the night's own start and end", s.SleepStart, s.SleepEnd)
	}
	if s := got[1]; !near(s.TotalSleep, 7.5) || !near(s.InBed, 8) {
		t.Errorf("second: sleep = %.2f, in bed = %.2f, want 7.5 and 8", s.TotalSleep, s.InBed)
	}
}

// A period without sleep in it is no session: the iPhone's sleep schedule
// writes "In Bed" on its own.
func TestInBedAloneIsNoSession(t *testing.T) {
	got := buildSleepSessions([]models.SleepStageRow{
		stageRow("", "In Bed", dec(1, 23, 0), dec(2, 7, 0)),
	}, 1, nil, time.UTC)
	if len(got) != 0 {
		t.Fatalf("got %d sessions, want 0", len(got))
	}
}

// The date is the day the night ends on where the user sleeps. Read in UTC, a
// night ending before 09:00 at +0900 was filed under the previous day
// (GitHub issue 10).
func TestSessionDateIsTheLocalDay(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	stages := []models.SleepStageRow{
		stageRow("", "Core", time.Date(2026, 12, 1, 23, 0, 0, 0, tokyo), time.Date(2026, 12, 2, 7, 0, 0, 0, tokyo)),
	}

	if got := buildSleepSessions(stages, 1, nil, tokyo); len(got) != 1 || !got[0].Date.Equal(dec(2, 0, 0)) {
		t.Errorf("in Asia/Tokyo: %+v, want one session dated 2026-12-02", got)
	}
	if got := buildSleepSessions(stages, 1, nil, time.UTC); len(got) != 1 || !got[0].Date.Equal(dec(1, 0, 0)) {
		t.Errorf("in UTC: %+v, want one session dated 2026-12-01", got)
	}
}
