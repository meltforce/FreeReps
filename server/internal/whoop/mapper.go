package whoop

import (
	"sort"
	"time"

	"github.com/claude/freereps/internal/models"
)

// SourceName is stored with every night this package writes.
const SourceName = "WHOOP"

const milliPerHour = 3_600_000

// nightCounts reports what became of the fetched sleeps, for the import log.
type nightCounts struct {
	fetched    int
	pending    int // not scored yet; fetched again by the next sync
	unscorable int
}

// sleepDate is the calendar day in loc the sleep ends on.
func sleepDate(s Sleep, loc *time.Location) time.Time {
	end := s.End.In(loc)
	return time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
}

// MapNights turns sleeps into one session per date.
//
// The date is the calendar day in loc the sleep ends on, and a night and a nap
// ending on the same date add up, as buildSleepSessions does for Apple Health:
// the same night has to land on the same date whichever way it arrives.
//
// A date with a sleep that is still being scored is left out. Its session
// would otherwise hold the nap alone until the night is scored.
//
// WHOOP's light sleep is stored as Core and slow wave sleep as Deep.
func MapNights(sleeps []Sleep, userID int, loc *time.Location) ([]models.SleepSessionRow, nightCounts) {
	counts := nightCounts{fetched: len(sleeps)}
	byDate := map[time.Time]*models.SleepSessionRow{}
	longest := map[time.Time]float64{} // hours of the longest single sleep
	incomplete := map[time.Time]bool{}

	for _, s := range sleeps {
		date := sleepDate(s, loc)
		if s.ScoreState == statePending {
			counts.pending++
			incomplete[date] = true
			continue
		}
		if s.ScoreState != stateScored || s.Score == nil {
			counts.unscorable++
			continue
		}

		st := s.Score.StageSummary
		total := float64(st.LightMilli+st.SlowWaveMilli+st.REMMilli) / milliPerHour
		if total <= 0 {
			continue
		}
		row := models.SleepSessionRow{
			UserID: userID, Date: date,
			TotalSleep: total, Asleep: total,
			Core:       float64(st.LightMilli) / milliPerHour,
			Deep:       float64(st.SlowWaveMilli) / milliPerHour,
			REM:        float64(st.REMMilli) / milliPerHour,
			InBed:      float64(st.InBedMilli) / milliPerHour,
			SleepStart: s.Start, SleepEnd: s.End,
			InBedStart: s.Start, InBedEnd: s.End,
		}
		day := byDate[date]
		if day == nil {
			byDate[date], longest[date] = &row, total
			continue
		}
		day.TotalSleep += row.TotalSleep
		day.Asleep += row.Asleep
		day.Core += row.Core
		day.Deep += row.Deep
		day.REM += row.REM
		day.InBed += row.InBed
		// The times are those of the longest single sleep.
		if total > longest[date] {
			longest[date] = total
			day.SleepStart, day.SleepEnd = row.SleepStart, row.SleepEnd
			day.InBedStart, day.InBedEnd = row.InBedStart, row.InBedEnd
		}
	}

	nights := make([]models.SleepSessionRow, 0, len(byDate))
	for date, row := range byDate {
		if !incomplete[date] {
			nights = append(nights, *row)
		}
	}
	sort.Slice(nights, func(i, j int) bool { return nights[i].Date.Before(nights[j].Date) })
	return nights, counts
}
