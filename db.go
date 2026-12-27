// Package main implements QuestLog, a multi-user self-hosted student planner.
package main

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// DB holds the two SQLite pools: a single-connection writer and a small
// read-only pool. Every write goes through write so SQLite never hits a
// deferred-transaction upgrade failure.
type DB struct {
	write *sql.DB
	read  *sql.DB
}

func openDB(path string) (*DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if dir := filepath.Dir(abs); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	base := "file:" + strings.ReplaceAll(abs, `\`, "/")
	writeDSN := base + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

	write, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, err
	}
	write.SetMaxOpenConns(1)
	write.SetMaxIdleConns(1)
	write.SetConnMaxLifetime(0)
	if err := write.Ping(); err != nil {
		write.Close()
		return nil, fmt.Errorf("open db: %w", err)
	}
	if err := migrate(write); err != nil {
		write.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}

	readDSN := base + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=query_only(1)"
	read, err := sql.Open("sqlite", readDSN)
	if err != nil {
		write.Close()
		return nil, err
	}
	read.SetMaxOpenConns(4)
	read.SetMaxIdleConns(4)
	read.SetConnMaxLifetime(0)
	if err := read.Ping(); err != nil {
		read.Close()
		write.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	return &DB{write: write, read: read}, nil
}

func (d *DB) Close() {
	if d.read != nil {
		d.read.Close()
	}
	if d.write != nil {
		d.write.Close()
	}
}

// migrate applies embedded migrations in filename order, each inside its own
// transaction, and tracks them in schema_migrations.
func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(name, applied_at) VALUES(?, ?)`, name, nowStamp()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// sqliteSessionStore is the scs.Store implementation backed by the sessions table.
type sqliteSessionStore struct {
	db *sql.DB
}

func (s *sqliteSessionStore) Find(token string) ([]byte, bool, error) {
	var data []byte
	var expiry float64
	err := s.db.QueryRow(`SELECT data, expiry FROM sessions WHERE token = ?`, token).Scan(&data, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if float64(time.Now().Unix()) > expiry {
		_ = s.Delete(token)
		return nil, false, nil
	}
	return data, true, nil
}

func (s *sqliteSessionStore) Commit(token string, b []byte, expiry time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions(token, data, expiry) VALUES(?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET data = excluded.data, expiry = excluded.expiry`,
		token, b, float64(expiry.Unix()))
	return err
}

func (s *sqliteSessionStore) Delete(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *sqliteSessionStore) deleteExpired(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expiry < ?`, float64(now.Unix()))
	return err
}

// vacuumInto writes a consistent SQLite snapshot using VACUUM INTO. This is
// the only safe backup method in WAL mode; plain cp can capture a torn state.
func vacuumInto(db *sql.DB, dest string) error {
	if dir := filepath.Dir(dest); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create backup dir: %w", err)
		}
	}
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("backup destination already exists: %s", dest)
	}
	quoted := strings.ReplaceAll(dest, "'", "''")
	_, err := db.Exec(`VACUUM INTO '` + quoted + `'`)
	return err
}

// nowStamp returns the spec's UTC ISO-8601 timestamp format.
func nowStamp() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

func utcStamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// isUniqueErr reports whether err is a SQLite UNIQUE constraint violation.
func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed: UNIQUE")
}
