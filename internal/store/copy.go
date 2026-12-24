package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
)

// CopyTo writes a consistent copy of the database to a new file and checks
// it. It reads through its own connection: the server's single one stays
// free, and with the write-ahead log a reader does not block writers.
func (s *Store) CopyTo(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(s.path)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return err
	}
	return Check(path)
}

// Check verifies that a file is an intact Dockyard database.
func Check(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var result string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	var version int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		return errors.New("not a Dockyard database")
	}
	return nil
}
