package server

import (
	"net/url"
	"testing"
)

// TestNutritionRange catches a request without a usable time zone being
// answered in the zone of the server, and an unbounded range.
func TestNutritionRange(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		ok          bool
	}{
		{"one day", "start=2026-03-01&end=2026-03-01&tz=Europe/Berlin", true},
		{"366 days", "start=2025-01-01&end=2026-01-01&tz=UTC", true},
		{"367 days", "start=2025-01-01&end=2026-01-02&tz=UTC", false},
		{"end before start", "start=2026-03-02&end=2026-03-01&tz=UTC", false},
		{"no zone", "start=2026-03-01&end=2026-03-01", false},
		{"server zone", "start=2026-03-01&end=2026-03-01&tz=Local", false},
		{"unknown zone", "start=2026-03-01&end=2026-03-01&tz=Europe/Nowhere", false},
		{"no start", "end=2026-03-01&tz=UTC", false},
		{"timestamp", "start=2026-03-01T00:00:00Z&end=2026-03-01&tz=UTC", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := nutritionRange(q); (err == nil) != tc.ok {
				t.Fatalf("error %v, want ok = %v", err, tc.ok)
			}
		})
	}
}
