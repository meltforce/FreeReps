//go:build integration

// The duplicate rule and the resume of a backfill are SQL, so these tests run
// the syncer against the schema the migrations build and a fake Garmin server.
//
// Run with:
//
//	FREEREPS_TEST_DSN=postgres://user:pass@host:port/db?sslmode=disable \
//	  go test -tags integration ./internal/garmin/
package garmin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/claude/freereps/internal/ingest/health"
	"github.com/claude/freereps/internal/models"
	"github.com/claude/freereps/internal/storage"
	"github.com/google/uuid"
	"github.com/muktihari/fit/profile/typedef"
)

type fakeGarmin struct {
	mu        sync.Mutex
	files     map[int64][]byte // activity id to ZIP; the list is newest id first
	broken    map[int64]int    // activity id to status code
	downloads map[int64]int
	queries   []string
	onFile    func(id int64) // called before a file is sent
	pageTwo   string         // answer to every list page after the first; "" is an empty body
}

func (f *fakeGarmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == tokenPath:
		_, _ = fmt.Fprint(w, jwt(time.Now().Add(time.Hour), 1))
	case strings.HasPrefix(r.URL.Path, "/activitylist-service/"):
		f.queries = append(f.queries, r.URL.RawQuery)
		if r.URL.Query().Get("start") != "0" {
			_, _ = fmt.Fprint(w, f.pageTwo)
			return
		}
		var items []string
		for id := int64(99); id > 0; id-- {
			if f.files[id] != nil || f.broken[id] != 0 {
				items = append(items, fmt.Sprintf(`{"activityId":%d}`, id))
			}
		}
		_, _ = fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
	default:
		var id int64
		_, _ = fmt.Sscanf(filepath.Base(r.URL.Path), "%d", &id)
		f.downloads[id]++
		if f.onFile != nil {
			f.onFile(id)
		}
		if code := f.broken[id]; code != 0 {
			w.WriteHeader(code)
			return
		}
		_, _ = w.Write(f.files[id])
	}
}

type env struct {
	*testing.T
	db     *storage.DB
	uid    int
	garmin *fakeGarmin
	syncer *Syncer
	health *health.Provider
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("FREEREPS_TEST_DSN")
	if dsn == "" {
		t.Skip("FREEREPS_TEST_DSN not set")
	}
	migrations, err := filepath.Abs("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.RunMigrations(dsn, migrations); err != nil {
		t.Fatalf("running migrations: %v", err)
	}
	ctx := context.Background()
	db, err := storage.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(db.Close)
	var name string
	if err := db.Pool.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name == "freereps" {
		t.Fatalf("refusing to write to the database named %q — point FREEREPS_TEST_DSN at a scratch database", name)
	}
	uid, err := db.GetOrCreateUser(ctx, "garmin-integration-test", "")
	if err != nil {
		t.Fatal(err)
	}
	clean := func() {
		for _, table := range []string{"garmin_activities", "garmin_sync_state", "garmin_credentials",
			"workout_heart_rate", "workout_routes", "workouts", "import_logs", "ingest_checkpoints"} {
			if _, err := db.Pool.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1`, uid); err != nil {
				t.Fatalf("clearing %s: %v", table, err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	if err := db.UpsertGarminCredentials(ctx, uid, "good", time.Now().AddDate(0, 3, 0)); err != nil {
		t.Fatal(err)
	}

	fake := &fakeGarmin{files: map[int64][]byte{}, broken: map[int64]int{}, downloads: map[int64]int{}, pageTwo: "[]"}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &env{T: t, db: db, uid: uid, garmin: fake,
		syncer: NewSyncer(newTestClient(srv.URL), db, time.Hour, log),
		health: health.NewProvider(db, log)}
}

func (e *env) addRun(id int64, r testRun) {
	e.Helper()
	e.garmin.files[id] = zipped(e.T, fmt.Sprintf("%d_ACTIVITY.fit", id), buildFIT(e.T, r))
}

func (e *env) sync() { e.syncer.SyncUser(context.Background(), e.uid) }

func (e *env) count(query string) int {
	e.Helper()
	var n int
	if err := e.db.Pool.QueryRow(context.Background(), query, e.uid).Scan(&n); err != nil {
		e.Fatal(err)
	}
	return n
}

func (e *env) lastLog() (status string) {
	e.Helper()
	if err := e.db.Pool.QueryRow(context.Background(),
		`SELECT status FROM import_logs WHERE user_id = $1 AND source = 'garmin_sync' ORDER BY id DESC LIMIT 1`, e.uid).
		Scan(&status); err != nil {
		e.Fatal(err)
	}
	return status
}

func (e *env) state(id int64) string {
	e.Helper()
	states, err := e.db.GarminActivityStates(context.Background(), e.uid)
	if err != nil {
		e.Fatal(err)
	}
	return states[id]
}

const (
	countWorkouts = `SELECT count(*) FROM workouts WHERE user_id = $1`
	countHR       = `SELECT count(*) FROM workout_heart_rate WHERE user_id = $1`
	countRoute    = `SELECT count(*) FROM workout_routes WHERE user_id = $1`
)

// TestBackfillThenIncremental catches runs downloaded or stored a second time,
// other activities stored as runs, and a cycle that lists the whole history
// again after the backfill.
func TestBackfillThenIncremental(t *testing.T) {
	e := newEnv(t)
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
	e.addRun(2, testRun{start: testStart.AddDate(0, 0, 1), elapsed: 30 * time.Minute, sport: typedef.SportCycling})
	e.sync()
	e.addRun(3, testRun{start: testStart.AddDate(0, 0, 2), elapsed: 30 * time.Minute})
	e.sync()

	if n := e.count(countWorkouts); n != 2 {
		t.Errorf("%d workouts, want 2", n)
	}
	if hr, route := e.count(countHR), e.count(countRoute); hr != 722 || route != 722 {
		t.Errorf("%d heart rate and %d route points, want 722 each", hr, route)
	}
	if s := e.state(2); s != storage.GarminSkipped {
		t.Errorf("ride is %q, want skipped", s)
	}
	for id, n := range e.garmin.downloads {
		if n != 1 {
			t.Errorf("activity %d downloaded %d times", id, n)
		}
	}
	if n := e.count(`SELECT count(*) FROM garmin_activities WHERE user_id = $1 AND octet_length(fit) > 0`); n != 2 {
		t.Errorf("%d original files kept, want 2", n)
	}
	if q := e.garmin.queries; strings.Contains(q[0], "startDate") || !strings.Contains(q[len(q)-1], "startDate") {
		t.Errorf("queries %q: want the first without and the last with a start date", q)
	}
}

// TestDefectiveActivitiesDoNotBlock catches one bad file that keeps the backfill
// from ever finishing, a file retried forever, and an outage that uses up the
// attempts of every activity.
func TestDefectiveActivitiesDoNotBlock(t *testing.T) {
	e := newEnv(t)
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
	e.garmin.broken[2] = http.StatusNotFound
	for range maxFileAttempts + 2 {
		e.sync()
	}
	if e.count(countWorkouts) != 1 || e.lastLog() != "success" {
		t.Errorf("%d workouts, last run %q", e.count(countWorkouts), e.lastLog())
	}
	if s := e.state(2); s != storage.GarminFailed || e.garmin.downloads[2] != maxFileAttempts {
		t.Errorf("activity 2 is %q after %d downloads, want failed after %d", s, e.garmin.downloads[2], maxFileAttempts)
	}

	for id := int64(10); id < 20; id++ {
		e.garmin.broken[id] = http.StatusBadGateway
	}
	e.sync()
	tried := 0
	for id := int64(10); id < 20; id++ {
		tried += e.garmin.downloads[id]
	}
	if tried != abortAfter || e.lastLog() != "error" {
		t.Errorf("%d downloads during an outage and run %q, want %d and error", tried, e.lastLog(), abortAfter)
	}
}

// existing stores a run of another source with heart rate every `spacing`.
func (e *env) existing(source string, start time.Time, d, spacing time.Duration) uuid.UUID {
	e.Helper()
	ctx := context.Background()
	id := uuid.New()
	avg := 140.0
	if _, err := e.db.InsertWorkout(ctx, models.WorkoutRow{
		ID: id, UserID: e.uid, Name: "Running", Source: source,
		StartTime: start, EndTime: start.Add(d), DurationSec: d.Seconds(), AvgHeartRate: &avg,
	}); err != nil {
		e.Fatal(err)
	}
	var rows []models.WorkoutHRRow
	for at := time.Duration(0); at < d; at += spacing {
		rows = append(rows, models.WorkoutHRRow{Time: start.Add(at + time.Second), WorkoutID: id, UserID: e.uid,
			MinBPM: &avg, AvgBPM: &avg, MaxBPM: &avg, Source: source})
	}
	if _, err := e.db.InsertWorkoutHeartRate(ctx, rows); err != nil {
		e.Fatal(err)
	}
	return id
}

// TestRunJoinsExistingWorkout catches a run counted twice in the statistics, a
// complete series of another device overwritten or interleaved, and a sparse one
// left in place.
func TestRunJoinsExistingWorkout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  string
		spacing time.Duration
		wantHR  int
		wantAvg float64
	}{
		{"dense series stays", "", 5 * time.Second, 360, 140},
		{"series per minute stays", "", time.Minute, 30, 140},
		{"sparse series is replaced", "Oura", 10 * time.Minute, 361, 159.47},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			// Ten seconds earlier is another five-minute window, so the list would
			// show both.
			id := e.existing(tc.source, testStart.Add(-10*time.Second), 30*time.Minute, tc.spacing)
			e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
			e.sync()

			if n := e.count(countWorkouts); n != 1 {
				t.Fatalf("%d workouts, want 1", n)
			}
			if s := e.state(1); s != storage.GarminMerged {
				t.Errorf("activity is %q, want merged", s)
			}
			w, err := e.db.GetWorkout(context.Background(), id, e.uid)
			if err != nil {
				t.Fatal(err)
			}
			if len(w.HeartRateData) != tc.wantHR || len(w.RouteData) != 361 {
				t.Errorf("%d heart rate and %d route points, want %d and 361", len(w.HeartRateData), len(w.RouteData), tc.wantHR)
			}
			if d := *w.AvgHeartRate - tc.wantAvg; d > 0.01 || d < -0.01 {
				t.Errorf("average heart rate %.2f, want %.2f", *w.AvgHeartRate, tc.wantAvg)
			}
			if w.Distance == nil || *w.Distance != 5000 || w.DistanceUnits != "m" {
				t.Errorf("distance %v %q, want 5000 m", w.Distance, w.DistanceUnits)
			}
		})
	}
}

// TestSeparateRunsStaySeparate catches a short run swallowed by a longer one
// that contains it, and a run merged into a ride of the same time.
func TestSeparateRunsStaySeparate(t *testing.T) {
	e := newEnv(t)
	e.existing("", testStart.Add(-20*time.Minute), 90*time.Minute, time.Minute)
	if _, err := e.db.InsertWorkout(context.Background(), models.WorkoutRow{
		ID: uuid.New(), UserID: e.uid, Name: "Cycling", StartTime: testStart, EndTime: testStart.Add(30 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
	e.sync()
	if n := e.count(countWorkouts); n != 3 {
		t.Errorf("%d workouts, want 3", n)
	}
}

func (e *env) ingestApple(name, points string) {
	e.Helper()
	start, end := testStart.Add(3*time.Second), testStart.Add(30*time.Minute)
	const layout = "2006-01-02 15:04:05 -0700"
	payload := fmt.Sprintf(`{"data":{"workouts":[{"id":"6ea3accf-579b-4648-966e-5bf62ba5e72d","name":%q,
	  "start":%q,"end":%q,"duration":1797,"source_bundle":"com.garmin.connect.mobile","source_name":"Connect",
	  "heartRateData":[{"date":%q,"Min":90,"Avg":100,"Max":110,"units":"bpm"}]%s}]}}`,
		name, start.Format(layout), end.Format(layout), start.Add(time.Second).Format(layout), points)
	var p models.HealthPayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		e.Fatal(err)
	}
	if _, err := e.health.Ingest(health.WithClient(context.Background(), health.ClientIOSApp), &p, e.uid); err != nil {
		e.Fatalf("ingest: %v", err)
	}
}

// TestAppleCopyJoinsGarminRun catches the copy Garmin Connect writes into Apple
// Health stored as a second run when it arrives after the sync, and its two heart
// rate values mixed into the full series. A ride has no counterpart in the sync
// and has to be stored.
func TestAppleCopyJoinsGarminRun(t *testing.T) {
	e := newEnv(t)
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute, noGPS: true})
	e.sync()

	route := `,"route":[{"latitude":10,"longitude":20,"altitude":35,"timestamp":"2021-05-01 06:01:00 +0000"}]`
	e.ingestApple("Running", route)
	if w, hr := e.count(countWorkouts), e.count(countHR); w != 1 || hr != 361 {
		t.Errorf("%d workouts and %d heart rate points, want 1 and 361", w, hr)
	}
	if n := e.count(countRoute); n != 1 {
		t.Errorf("%d route points, want the one Garmin did not have", n)
	}

	e.ingestApple("Cycling", "")
	if n := e.count(countWorkouts); n != 2 {
		t.Errorf("%d workouts after a ride, want 2", n)
	}
}

// TestLateRouteDoesNotMix catches Apple Health route points added to a route
// Garmin filled in: the map would zigzag between two recordings. The iOS app
// sends routes in a pass of its own, days later when a sync was interrupted.
func TestLateRouteDoesNotMix(t *testing.T) {
	e := newEnv(t)
	e.ingestApple("Running", "")
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
	e.sync()
	e.ingestApple("Running", `,"route":[{"latitude":11,"longitude":21,"altitude":35,"timestamp":"2021-05-01 06:01:01 +0000"}]`)
	if w, r, hr := e.count(countWorkouts), e.count(countRoute), e.count(countHR); w != 1 || r != 361 || hr != 361 {
		t.Errorf("%d workouts, %d route and %d heart rate points, want 1, 361 and 361", w, r, hr)
	}
}

// TestDisconnectKeepsRuns catches a disconnect that deletes runs or leaves the
// key behind, and a second download of the history after connecting again.
func TestDisconnectKeepsRuns(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
	e.sync()
	if err := e.db.DeleteGarminCredentials(ctx, e.uid); err != nil {
		t.Fatal(err)
	}
	if creds, err := e.db.GetGarminCredentials(ctx, e.uid); err != nil || creds != nil {
		t.Errorf("credentials %v error %v after disconnecting", creds, err)
	}
	if err := e.db.UpsertGarminCredentials(ctx, e.uid, "good", time.Now().AddDate(0, 3, 0)); err != nil {
		t.Fatal(err)
	}
	e.sync()
	if e.count(countWorkouts) != 1 || e.garmin.downloads[1] != 1 {
		t.Errorf("%d workouts, %d downloads, want 1 and 1", e.count(countWorkouts), e.garmin.downloads[1])
	}
}

// TestDisconnectDuringLastDownload catches a cycle that records the import as
// complete after its key was removed: the next connection would list only the
// last days, and the rest of the history would never arrive.
func TestDisconnectDuringLastDownload(t *testing.T) {
	ctx := context.Background()
	for _, reconnect := range []bool{false, true} {
		t.Run(fmt.Sprintf("reconnect during the cycle %v", reconnect), func(t *testing.T) {
			e := newEnv(t)
			e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
			connect := func() {
				if err := e.db.UpsertGarminCredentials(ctx, e.uid, "good", time.Now().AddDate(0, 3, 0)); err != nil {
					t.Error(err)
				}
			}
			e.garmin.onFile = func(int64) {
				if err := e.db.DeleteGarminCredentials(ctx, e.uid); err != nil {
					t.Error(err)
				}
				if reconnect {
					connect()
				}
			}
			e.sync()
			if !reconnect {
				if state, err := e.db.GetGarminSyncState(ctx, e.uid); err != nil || state != nil {
					t.Fatalf("state %+v error %v after disconnecting", state, err)
				}
				connect()
				e.sync()
			}
			listings := 0
			for _, q := range e.garmin.queries {
				if strings.Contains(q, "startDate") {
					t.Errorf("query %q lists only the last days", q)
				}
				if strings.Contains(q, "start=0") {
					listings++
				}
			}
			if listings != 2 {
				t.Errorf("%d listings, want one per connection", listings)
			}
		})
	}
}

// TestConcurrentImports catches a run stored twice because Apple Health or Oura
// and Garmin looked for it at the same moment, and points of two sources in one
// series.
func TestConcurrentImports(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const rounds = 40
	for i := range rounds {
		start := testStart.AddDate(0, 0, i)
		run, err := ParseRun(buildFIT(t, testRun{start: start, elapsed: 30 * time.Minute}), e.uid, int64(i+1))
		if err != nil {
			t.Fatal(err)
		}
		source := []string{"", "Oura"}[i%2]
		id := uuid.New()
		bpm := 100.0
		at := start.Add(1500 * time.Millisecond) // between Garmin's points

		var wg sync.WaitGroup
		begin := make(chan struct{})
		wg.Go(func() {
			<-begin
			if _, err := e.db.StoreGarminRun(ctx, e.uid, run); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			<-begin
			target, _, _, err := e.db.StoreWorkout(ctx, models.WorkoutRow{ID: id, UserID: e.uid, Name: "Running", Source: source,
				StartTime: start, EndTime: start.Add(30 * time.Minute), DurationSec: 1800})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := e.db.AddWorkoutHeartRate(ctx, e.uid, target, []models.WorkoutHRRow{
				{Time: at, WorkoutID: target, UserID: e.uid, AvgBPM: &bpm, Source: "other"}}); err != nil {
				t.Error(err)
			}
			if _, err := e.db.AddWorkoutRoute(ctx, e.uid, target, []models.WorkoutRouteRow{
				{Time: at, WorkoutID: target, UserID: e.uid, Latitude: 1, Longitude: 1}}); err != nil {
				t.Error(err)
			}
		})
		close(begin)
		wg.Wait()
	}
	if n := e.count(countWorkouts); n != rounds {
		t.Errorf("%d workouts, want %d", n, rounds)
	}
	if n := e.count(`SELECT count(*) FROM (SELECT workout_id FROM workout_heart_rate WHERE user_id = $1
		GROUP BY workout_id HAVING count(DISTINCT source) > 1) x`); n != 0 {
		t.Errorf("%d heart rate series of two sources", n)
	}
	if n := e.count(`SELECT count(*) FROM (SELECT workout_id FROM workout_routes WHERE user_id = $1
		GROUP BY workout_id HAVING bool_or(latitude = 1) AND bool_or(latitude <> 1)) x`); n != 0 {
		t.Errorf("%d routes of two sources", n)
	}
}

// TestMalformedPageDoesNotEndTheImport catches an empty or null answer taken for
// the end of the list: the import would count as complete, and older runs lie
// outside the days later cycles list.
func TestMalformedPageDoesNotEndTheImport(t *testing.T) {
	for _, body := range []string{"", "null"} {
		t.Run(fmt.Sprintf("body %q", body), func(t *testing.T) {
			e := newEnv(t)
			e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
			e.garmin.pageTwo = body
			e.sync()
			if state, err := e.db.GetGarminSyncState(context.Background(), e.uid); err != nil || state != nil || e.lastLog() != "error" {
				t.Fatalf("state %+v error %v, last run %q", state, err, e.lastLog())
			}
			e.garmin.pageTwo = "[]"
			e.sync()
			for _, q := range e.garmin.queries {
				if strings.Contains(q, "startDate") {
					t.Errorf("query %q lists only the last days", q)
				}
			}
			if n := e.count(countWorkouts); n != 1 || e.lastLog() != "success" {
				t.Errorf("%d workouts, last run %q", n, e.lastLog())
			}
		})
	}
}

// TestThirdSourceJoinsMergedRun catches a run stored again by a third source
// after Garmin was merged into the row of the first, which keeps its source.
func TestThirdSourceJoinsMergedRun(t *testing.T) {
	for _, order := range [][2]string{{"", "Oura"}, {"Oura", ""}} {
		t.Run(fmt.Sprintf("%q then Garmin then %q", order[0], order[1]), func(t *testing.T) {
			e := newEnv(t)
			first := e.existing(order[0], testStart, 30*time.Minute, time.Minute)
			e.addRun(1, testRun{start: testStart, elapsed: 30 * time.Minute})
			e.sync()
			id, garmin, inserted, err := e.db.StoreWorkout(context.Background(), models.WorkoutRow{
				ID: uuid.New(), UserID: e.uid, Name: "Running", Source: order[1],
				StartTime: testStart.Add(5 * time.Second), EndTime: testStart.Add(30 * time.Minute), DurationSec: 1795})
			if err != nil || id != first || !garmin || inserted {
				t.Errorf("id %s garmin %v inserted %v error %v, want the first row %s", id, garmin, inserted, err, first)
			}
			if n := e.count(countWorkouts); n != 1 {
				t.Errorf("%d workouts, want 1", n)
			}
		})
	}
}
