package storage

import (
	"sort"
	"strings"
	"time"

	"github.com/claude/freereps/internal/models"
)

// nightGap is the time without any sleep sample that separates two nights.
//
// The gap between waking and the next bedtime is 14 to 17 hours on an ordinary
// day, but a midday nap halves it, and a late morning followed by an early
// night brings it under 12. At 12 hours both cases joined two nights into one
// session with twice the sleep and the day between them counted as time in bed.
const nightGap = 6 * time.Hour

type timeSpan struct{ start, end time.Time }

// unionHours is the time covered by at least one span. Overlapping spans count
// once, which is what makes a figure built from several sources, or from a
// source that reports a sample twice, stay within the clock time it describes.
func unionHours(spans []timeSpan) float64 {
	if len(spans) == 0 {
		return 0
	}
	sorted := append([]timeSpan(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start.Before(sorted[j].start) })

	var total time.Duration
	cur := sorted[0]
	for _, s := range sorted[1:] {
		if s.start.After(cur.end) {
			total += cur.end.Sub(cur.start)
			cur = s
			continue
		}
		if s.end.After(cur.end) {
			cur.end = s.end
		}
	}
	total += cur.end.Sub(cur.start)
	return total.Hours()
}

// sourceSleep collects the sleep samples one source reported for a night.
type sourceSleep struct {
	core, deep, rem, asleep []timeSpan
}

func (s *sourceSleep) all() []timeSpan {
	all := make([]timeSpan, 0, len(s.core)+len(s.deep)+len(s.rem)+len(s.asleep))
	all = append(all, s.core...)
	all = append(all, s.deep...)
	all = append(all, s.rem...)
	return append(all, s.asleep...)
}

// buildSleepSessions groups sleep stages into nights and computes one session
// per date. priority is the user's source priority for sleep, best first.
//
// Sleep time comes from one source per night. Two apps that track the same
// night (Apple Watch and AutoSleep, say) both write it into HealthKit with
// different sample bounds, so the unique index on sleep_stages keeps both, and
// adding them up counts the night twice. The source is the best-ranked one in
// priority that reported sleep; among sources of equal rank, the one with the
// most sleep time.
//
// Time in bed is the time covered by any sample of any source, so it cannot be
// smaller than the sleep time and holds no gap between two sleep periods.
//
// "Asleep" is sleep without a stage (AutoSleep, and Apple Watch before
// watchOS 9). It counts towards total sleep and towards none of the stages.
//
// The date is the UTC date the night ends on. Several sleep periods ending on
// the same date (a night and a nap) form one session: the durations add up,
// the start and end are those of the period with the most sleep.
func buildSleepSessions(stages []models.SleepStageRow, userID int, priority []string) []models.SleepSessionRow {
	valid := make([]models.SleepStageRow, 0, len(stages))
	for _, s := range stages {
		if s.EndTime.After(s.StartTime) {
			valid = append(valid, s)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].StartTime.Before(valid[j].StartTime) })

	byDate := map[time.Time]*models.SleepSessionRow{}
	flush := func(night []models.SleepStageRow) {
		session, ok := summarizeNight(night, userID, priority)
		if !ok {
			return
		}
		existing, found := byDate[session.Date]
		if !found {
			byDate[session.Date] = &session
			return
		}
		main, other := existing, &session
		if other.TotalSleep > main.TotalSleep {
			main, other = other, main
		}
		main.TotalSleep += other.TotalSleep
		main.Asleep += other.Asleep
		main.Core += other.Core
		main.Deep += other.Deep
		main.REM += other.REM
		main.InBed += other.InBed
		byDate[session.Date] = main
	}

	var night []models.SleepStageRow
	var nightEnd time.Time
	for _, s := range valid {
		// Measured from the latest end seen so far, not from the previous
		// sample: an "In Bed" sample spanning the night sorts first and ends last.
		if len(night) > 0 && s.StartTime.Sub(nightEnd) > nightGap {
			flush(night)
			night = nil
		}
		if len(night) == 0 || s.EndTime.After(nightEnd) {
			nightEnd = s.EndTime
		}
		night = append(night, s)
	}
	if len(night) > 0 {
		flush(night)
	}

	sessions := make([]models.SleepSessionRow, 0, len(byDate))
	for _, s := range byDate {
		sessions = append(sessions, *s)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Date.Before(sessions[j].Date) })
	return sessions
}

// summarizeNight computes the session of one sleep period. It reports false
// when no source recorded sleep in it, as for a night that only holds an
// "In Bed" sample from the iPhone's sleep schedule.
func summarizeNight(night []models.SleepStageRow, userID int, priority []string) (models.SleepSessionRow, bool) {
	everything := make([]timeSpan, 0, len(night))
	bySource := map[string]*sourceSleep{}
	inBedStart, inBedEnd := night[0].StartTime, night[0].EndTime

	for _, s := range night {
		span := timeSpan{s.StartTime, s.EndTime}
		everything = append(everything, span)
		if s.StartTime.Before(inBedStart) {
			inBedStart = s.StartTime
		}
		if s.EndTime.After(inBedEnd) {
			inBedEnd = s.EndTime
		}

		src := bySource[s.Source]
		if src == nil {
			src = &sourceSleep{}
			bySource[s.Source] = src
		}
		switch s.Stage {
		case models.SleepStageCore:
			src.core = append(src.core, span)
		case models.SleepStageDeep:
			src.deep = append(src.deep, span)
		case models.SleepStageREM:
			src.rem = append(src.rem, span)
		case models.SleepStageAsleep:
			src.asleep = append(src.asleep, span)
		}
	}

	rank := func(source string) int {
		for i, p := range priority {
			if strings.EqualFold(p, source) {
				return i
			}
		}
		return len(priority)
	}

	var chosen *sourceSleep
	var chosenName string
	var chosenSleep float64
	for name, src := range bySource {
		sleep := unionHours(src.all())
		if sleep == 0 {
			continue
		}
		better := chosen == nil ||
			rank(name) < rank(chosenName) ||
			(rank(name) == rank(chosenName) && (sleep > chosenSleep || (sleep == chosenSleep && name < chosenName)))
		if better {
			chosen, chosenName, chosenSleep = src, name, sleep
		}
	}
	if chosen == nil {
		return models.SleepSessionRow{}, false
	}

	asleepSpans := chosen.all()
	sleepStart, sleepEnd := asleepSpans[0].start, asleepSpans[0].end
	for _, sp := range asleepSpans {
		if sp.start.Before(sleepStart) {
			sleepStart = sp.start
		}
		if sp.end.After(sleepEnd) {
			sleepEnd = sp.end
		}
	}

	return models.SleepSessionRow{
		UserID:     userID,
		Date:       inBedEnd.UTC().Truncate(24 * time.Hour),
		TotalSleep: chosenSleep,
		Asleep:     chosenSleep,
		Core:       unionHours(chosen.core),
		Deep:       unionHours(chosen.deep),
		REM:        unionHours(chosen.rem),
		InBed:      unionHours(everything),
		SleepStart: sleepStart,
		SleepEnd:   sleepEnd,
		InBedStart: inBedStart,
		InBedEnd:   inBedEnd,
	}, true
}
