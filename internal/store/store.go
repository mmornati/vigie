// Package store persists what Vigie keeps between requests, in SQLite.
// It stores a domain, a result and timestamps: never a client address, a
// full URL, or which token asked about which domain (plan 5.6).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// Store is a handle on the database.
type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS cache (
	domain     TEXT PRIMARY KEY,
	report     BLOB NOT NULL,
	checked_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS cache_expires ON cache(expires_at);
`

// Open opens (and creates if needed) the database at path. Use ":memory:"
// for an ephemeral store.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	if path == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	// One writer at a time keeps SQLite simple and avoids lock errors.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// GetReport returns the cached report for domain if it has not expired.
func (s *Store) GetReport(ctx context.Context, domain string, now time.Time) ([]byte, bool, error) {
	var report []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT report FROM cache WHERE domain = ? AND expires_at > ?`, domain, now.Unix()).Scan(&report)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: %w", err)
	}
	return report, true, nil
}

// PutReport stores a report for ttl and drops expired rows.
func (s *Store) PutReport(ctx context.Context, domain string, report []byte, now time.Time, ttl time.Duration) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cache(domain, report, checked_at, expires_at) VALUES(?, ?, ?, ?)
		 ON CONFLICT(domain) DO UPDATE SET report = excluded.report, checked_at = excluded.checked_at, expires_at = excluded.expires_at`,
		domain, report, now.Unix(), now.Add(ttl).Unix())
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM cache WHERE expires_at <= ?`, now.Unix())
	return nil
}
