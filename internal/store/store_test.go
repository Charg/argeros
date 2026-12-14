package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func version(t *testing.T, s *Store, app string) int {
	t.Helper()
	v, err := s.Version(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func tableExists(t *testing.T, s *Store, name string) bool {
	t.Helper()
	var n int
	if err := s.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestOpenCreatesDatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data")
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Fatal(err)
	}
	var mode string
	var fk, timeout int
	if err := s.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode %q, %v", mode, err)
	}
	if err := s.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys %d, %v", fk, err)
	}
	if err := s.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout == 0 {
		t.Errorf("busy_timeout %d, %v", timeout, err)
	}
}

func TestMigrationsApplyInOrder(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	migrations := []string{
		`CREATE TABLE demo_things (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		`ALTER TABLE demo_things ADD COLUMN colour TEXT`,
		`INSERT INTO demo_things (name, colour) VALUES ('a', 'red'); INSERT INTO demo_things (name) VALUES ('b')`,
	}
	if err := s.Migrate(ctx, "demo", migrations); err != nil {
		t.Fatal(err)
	}
	if v := version(t, s, "demo"); v != 3 {
		t.Errorf("version %d, want 3", v)
	}
	var n int
	if err := s.QueryRow(`SELECT count(*) FROM demo_things`).Scan(&n); err != nil || n != 2 {
		t.Errorf("rows %d, %v", n, err)
	}

	// Rerunning applies nothing: the inserts would double the rows.
	if err := s.Migrate(ctx, "demo", migrations); err != nil {
		t.Fatal(err)
	}
	if err := s.QueryRow(`SELECT count(*) FROM demo_things`).Scan(&n); err != nil || n != 2 {
		t.Errorf("after rerun: rows %d, %v", n, err)
	}

	// A new migration applies alone.
	migrations = append(migrations, `INSERT INTO demo_things (name) VALUES ('c')`)
	if err := s.Migrate(ctx, "demo", migrations); err != nil {
		t.Fatal(err)
	}
	if err := s.QueryRow(`SELECT count(*) FROM demo_things`).Scan(&n); err != nil || n != 3 {
		t.Errorf("after a new migration: rows %d, %v", n, err)
	}
	if v := version(t, s, "demo"); v != 4 {
		t.Errorf("version %d, want 4", v)
	}
}

func TestAppsAreTrackedSeparately(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.Migrate(ctx, "one", []string{`CREATE TABLE one_a (x)`, `CREATE TABLE one_b (x)`}); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx, "two", []string{`CREATE TABLE two_a (x)`}); err != nil {
		t.Fatal(err)
	}
	if v := version(t, s, "one"); v != 2 {
		t.Errorf("one: version %d, want 2", v)
	}
	if v := version(t, s, "two"); v != 1 {
		t.Errorf("two: version %d, want 1", v)
	}
	if !tableExists(t, s, "two_a") {
		t.Error("two's first migration was skipped")
	}
}

func TestFailingMigrationRollsBack(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.Migrate(ctx, "demo", []string{`CREATE TABLE demo_a (x)`}); err != nil {
		t.Fatal(err)
	}
	err := s.Migrate(ctx, "demo", []string{
		`CREATE TABLE demo_a (x)`,
		`CREATE TABLE demo_b (x)`,
		`CREATE TABLE demo_c (x`, // syntax error
	})
	if err == nil {
		t.Fatal("a broken migration succeeded")
	}
	if tableExists(t, s, "demo_b") {
		t.Error("demo_b survived the rollback")
	}
	if v := version(t, s, "demo"); v != 1 {
		t.Errorf("version %d after a failed migration, want 1", v)
	}
	// The store still works.
	if err := s.Migrate(ctx, "demo", []string{`CREATE TABLE demo_a (x)`, `CREATE TABLE demo_b (x)`}); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesADowngrade(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.Migrate(ctx, "demo", []string{`CREATE TABLE demo_a (x)`, `CREATE TABLE demo_b (x)`}); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx, "demo", []string{`CREATE TABLE demo_a (x)`}); err == nil {
		t.Error("migrating to fewer versions than applied succeeded")
	}
}

func TestReopenKeepsData(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx, "demo", []string{`CREATE TABLE demo_a (x)`}); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if v := version(t, s, "demo"); v != 1 {
		t.Errorf("version %d after reopening, want 1", v)
	}
}
