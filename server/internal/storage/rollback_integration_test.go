//go:build integration

package storage

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// TestRunMigrationsAfterRollback starts a build that lacks the newest
// migration on a database that has it. That is what an image rollback leaves
// behind; before 2026-12-25 the older build exited with "no migration found
// for version N", so a rollback turned a failed deploy into an outage.
func TestRunMigrationsAfterRollback(t *testing.T) {
	dsn := os.Getenv("FREEREPS_TEST_DSN")
	if dsn == "" {
		t.Skip("FREEREPS_TEST_DSN not set")
	}
	all := filepath.Join("..", "..", "migrations")
	current, err := RunMigrations(dsn, all)
	if err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob(filepath.Join(all, "*.sql"))
	if err != nil || len(files) < 4 {
		t.Fatalf("migrations not found: %v (%d files)", err, len(files))
	}
	sort.Strings(files)
	older := t.TempDir()
	for _, f := range files[:len(files)-2] { // without the newest up/down pair
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(older, filepath.Base(f)), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := RunMigrations(dsn, older)
	if err != nil {
		t.Fatalf("the older build does not start on the newer schema: %v", err)
	}
	if !got.Ahead || got.Version != current.Version || got.Latest >= current.Version {
		t.Errorf("got %+v, want Ahead at version %d", got, current.Version)
	}
}
