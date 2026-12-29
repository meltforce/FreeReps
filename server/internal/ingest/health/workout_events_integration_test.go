//go:build integration

package health

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
)

// TestIngestStoresWorkoutEvents catches an ingest that drops workoutEvents
// while decoding, stores them only for newly inserted workouts, or loses them
// when the route pass re-sends the workout without events.
func TestIngestStoresWorkoutEvents(t *testing.T) {
	db := sleepTestDB(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`DELETE FROM workout_routes WHERE user_id = $1`,
		`DELETE FROM workouts WHERE user_id = $1`,
	} {
		if _, err := db.Pool.Exec(ctx, stmt, sleepTestUser); err != nil {
			t.Fatalf("clearing: %v", err)
		}
	}
	p := NewProvider(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	app := WithClient(ctx, ClientIOSApp)
	id := uuid.New()

	send := func(body string) {
		t.Helper()
		if _, err := p.Ingest(app, metricPayload(t, body), sleepTestUser); err != nil {
			t.Fatalf("ingest: %v", err)
		}
	}
	count := func() int {
		t.Helper()
		ev, err := db.WorkoutEvents(ctx, sleepTestUser, id)
		if err != nil {
			t.Fatal(err)
		}
		return len(ev)
	}

	// Stored before the app sent events, as workouts synced by an older app are.
	send(`{"data":{"workouts":[{"id":"` + id.String() + `","name":"High Intensity Interval Training",
	  "start":"2026-12-16 18:00:00 +0100","end":"2026-12-16 18:40:00 +0100","duration":2400}]}}`)
	if n := count(); n != 0 {
		t.Fatalf("events before any were sent: %d", n)
	}

	withEvents := `{"data":{"workouts":[{"id":"` + id.String() + `","name":"High Intensity Interval Training",
	  "start":"2026-12-16 18:00:00 +0100","end":"2026-12-16 18:40:00 +0100","duration":2400,
	  "workoutEvents":[
	    {"type":"segment","start":"2026-12-16 18:00:00 +0100","end":"2026-12-16 18:04:10 +0100","duration":250},
	    {"type":"segment","start":"2026-12-16 18:04:10 +0100","end":"2026-12-16 18:09:00 +0100","duration":290},
	    {"type":"marker","start":"2026-12-16 18:20:00 +0100","end":"2026-12-16 18:20:00 +0100","duration":0}]}]}}`
	send(withEvents)
	if n := count(); n != 3 {
		t.Fatalf("events after delivery with events: %d, want 3", n)
	}
	ev, err := db.WorkoutEvents(ctx, sleepTestUser, id)
	if err != nil {
		t.Fatal(err)
	}
	if ev[2].Type != "marker" || ev[0].DurationSec != 250 || ev[1].Start.UTC().Format("15:04:05") != "17:04:10" {
		t.Fatalf("stored events differ from the payload: %+v", ev)
	}

	// Route pass: same workout, route only, no events.
	send(`{"data":{"workouts":[{"id":"` + id.String() + `","name":"High Intensity Interval Training",
	  "start":"2026-12-16 18:00:00 +0100","end":"2026-12-16 18:40:00 +0100","duration":2400,
	  "route":[{"latitude":52.6,"longitude":13.2,"altitude":54,"timestamp":"2026-12-16 18:00:01 +0100"}]}]}}`)
	if n := count(); n != 3 {
		t.Fatalf("events after route pass: %d, want 3", n)
	}
}
