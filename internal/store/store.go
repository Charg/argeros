// Package store is the site's one SQLite database, <data>/site.db. Each app runs its own
// migrations in it and owns the tables they create, prefixed with its name (events_...).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // pure Go: the toolchain builds with CGO_ENABLED=0
)

// FileName is the database's file name in the data directory.
const FileName = "site.db"

// Store is the database. It holds a single connection, so writes never contend for the lock: a
// caller inside a transaction must use the transaction, never the Store, until it ends.
type Store struct {
	*sql.DB
}

// Open opens (creating it if needed) the database in dir, with WAL, foreign keys and a busy
// timeout.
func Open(ctx context.Context, dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	path := filepath.Join(dir, FileName)
	if strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("store: data directory %q contains ? or #", dir)
	}
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
	app        TEXT    NOT NULL,
	version    INTEGER NOT NULL,
	applied_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	PRIMARY KEY (app, version)
)`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	return &Store{DB: db}, nil
}

// Migrate brings app's tables up to date. migrations is the app's whole ordered history: the
// first is version 1, and a migration, once released, never changes. The ones not yet recorded
// in schema_migrations for app run in one transaction: all of them apply, or none.
func (s *Store) Migrate(ctx context.Context, app string, migrations []string) (err error) {
	if app == "" {
		return errors.New("store: migrate: no app name")
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: migrate %s: %w", app, err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var applied int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations WHERE app = ?`, app).Scan(&applied); err != nil {
		return fmt.Errorf("store: migrate %s: %w", app, err)
	}
	if applied > len(migrations) {
		return fmt.Errorf("store: migrate %s: the database is at version %d, newer than the code's %d",
			app, applied, len(migrations))
	}
	for i := applied; i < len(migrations); i++ {
		version := i + 1
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("store: migrate %s to version %d: %w", app, version, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (app, version) VALUES (?, ?)`, app, version); err != nil {
			return fmt.Errorf("store: migrate %s to version %d: %w", app, version, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: migrate %s: %w", app, err)
	}
	return nil
}

// Version is the last migration applied for app, 0 for none.
func (s *Store) Version(ctx context.Context, app string) (int, error) {
	var v int
	err := s.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations WHERE app = ?`, app).Scan(&v)
	return v, err
}
