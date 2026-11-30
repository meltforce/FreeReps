package health

import (
	"testing"
	"time"
)

// TestAggregatedSleepDate covers the summarized sleep of Health Auto Export,
// whose date carries a time and offset: parsed date-only, every night was
// rejected with "skipping sleep: bad date". The +0900 case pins that the day
// is read in the offset sent, not after conversion to UTC.
// Reported in https://github.com/meltforce/FreeReps/issues/10.
func TestAggregatedSleepDate(t *testing.T) {
	want := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	for _, in := range []string{
		"2026-10-21 00:00:00 -0700",
		"2026-10-21 00:00:00 +0900",
		"2026-10-21",
	} {
		got, err := aggregatedSleepDate(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if !got.Equal(want) {
			t.Errorf("%q = %v, want %v", in, got, want)
		}
	}
	if _, err := aggregatedSleepDate("21.10.2026"); err == nil {
		t.Error("an unparseable date was accepted")
	}
}
