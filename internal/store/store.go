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

	"github.com/mmornati/vigie/internal/auth"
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
CREATE TABLE IF NOT EXISTS tokens (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL,
	hash          BLOB NOT NULL,
	created_at    INTEGER NOT NULL,
	last_used_day TEXT NOT NULL DEFAULT '',
	revoked_at    INTEGER
) STRICT;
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

// AddToken stores a new token record (its hash, never the token).
func (s *Store) AddToken(ctx context.Context, rec auth.Record) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tokens(id, name, hash, created_at) VALUES(?, ?, ?, ?)`,
		rec.ID, rec.Name, rec.Hash, rec.Created.Unix())
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// TokenByID implements auth.Store.
func (s *Store) TokenByID(ctx context.Context, id string) (auth.Record, bool, error) {
	var rec auth.Record
	var created int64
	var revoked sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, hash, created_at, last_used_day, revoked_at FROM tokens WHERE id = ?`, id).
		Scan(&rec.ID, &rec.Name, &rec.Hash, &created, &rec.LastUsedDay, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Record{}, false, nil
	}
	if err != nil {
		return auth.Record{}, false, fmt.Errorf("store: %w", err)
	}
	rec.Created, rec.Revoked = time.Unix(created, 0).UTC(), revoked.Valid
	return rec, true, nil
}

// TouchToken implements auth.Store.
func (s *Store) TouchToken(ctx context.Context, id, day string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tokens SET last_used_day = ? WHERE id = ?`, day, id)
	return err
}

// RevokeToken marks a token unusable. It reports whether a live token was revoked.
func (s *Store) RevokeToken(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now.Unix(), id)
	if err != nil {
		return false, fmt.Errorf("store: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ListTokens returns every token record, oldest first, without hashes.
func (s *Store) ListTokens(ctx context.Context) ([]auth.Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_used_day, revoked_at FROM tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	defer rows.Close()
	var out []auth.Record
	for rows.Next() {
		var rec auth.Record
		var created int64
		var revoked sql.NullInt64
		if err := rows.Scan(&rec.ID, &rec.Name, &created, &rec.LastUsedDay, &revoked); err != nil {
			return nil, fmt.Errorf("store: %w", err)
		}
		rec.Created, rec.Revoked = time.Unix(created, 0).UTC(), revoked.Valid
		out = append(out, rec)
	}
	return out, rows.Err()
}
