// Package store persists what Vigie keeps between requests, in SQLite.
// It stores a domain, a result and timestamps: never a client address, a
// full URL, or which token asked about which domain (plan 5.6). Of the shops
// found at high risk it keeps digests only (plan 3.6).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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
CREATE TABLE IF NOT EXISTS flagged (
	fingerprint TEXT NOT NULL,
	host        TEXT NOT NULL,
	expires_at  INTEGER NOT NULL,
	PRIMARY KEY (fingerprint, host)
) STRICT, WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS flagged_host ON flagged(host);
CREATE TABLE IF NOT EXISTS executors (
	id        TEXT PRIMARY KEY,
	last_seen INTEGER NOT NULL,
	version   TEXT NOT NULL DEFAULT '',
	done      INTEGER NOT NULL DEFAULT 0,
	failed    INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE IF NOT EXISTS counters (
	day  TEXT NOT NULL,
	name TEXT NOT NULL,
	n    INTEGER NOT NULL,
	PRIMARY KEY (day, name)
) STRICT, WITHOUT ROWID;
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

// maxFingerprints bounds what one shop can add to, or ask of, the memory.
const maxFingerprints = 16

// Flag remembers the fingerprints of a shop found at high risk, for ttl. host
// and fingerprints are digests: the table holds no readable value. What was
// remembered of the same shop before is replaced.
func (s *Store) Flag(ctx context.Context, host string, fingerprints []string, now time.Time, ttl time.Duration) error {
	if len(fingerprints) > maxFingerprints {
		fingerprints = fingerprints[:maxFingerprints]
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM flagged WHERE host = ? OR expires_at <= ?`, host, now.Unix()); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	for _, fp := range fingerprints {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO flagged(fingerprint, host, expires_at) VALUES(?, ?, ?)`,
			fp, host, now.Add(ttl).Unix()); err != nil {
			return fmt.Errorf("store: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Unflag forgets a shop that is no longer found at high risk.
func (s *Store) Unflag(ctx context.Context, host string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM flagged WHERE host = ?`, host); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Flagged counts the other shops, found at high risk and not yet expired,
// that share one of the fingerprints. known is false when nothing at all is
// remembered: there is then nothing to compare a shop with.
func (s *Store) Flagged(ctx context.Context, host string, fingerprints []string, now time.Time) (shops int, known bool, err error) {
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flagged WHERE expires_at > ? AND host != ?)`, now.Unix(), host).Scan(&known); err != nil {
		return 0, false, fmt.Errorf("store: %w", err)
	}
	if !known || len(fingerprints) == 0 {
		return 0, known, nil
	}
	if len(fingerprints) > maxFingerprints {
		fingerprints = fingerprints[:maxFingerprints]
	}
	args := make([]any, 0, len(fingerprints)+2)
	for _, fp := range fingerprints {
		args = append(args, fp)
	}
	args = append(args, host, now.Unix())
	q := `SELECT COUNT(DISTINCT host) FROM flagged WHERE fingerprint IN (?` + strings.Repeat(",?", len(fingerprints)-1) + `) AND host != ? AND expires_at > ?`
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&shops); err != nil {
		return 0, false, fmt.Errorf("store: %w", err)
	}
	return shops, true, nil
}

// countersKept is how long daily counts are kept.
const countersKept = 400

// Count adds one to the count called name for day ("2006-01-02"). Counts
// say how many answers of each kind were given: never for which site, nor
// to whom.
func (s *Store) Count(ctx context.Context, day, name string) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO counters(day, name, n) VALUES(?, ?, 1) ON CONFLICT(day, name) DO UPDATE SET n = n + 1`, day, name); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if t, err := time.Parse("2006-01-02", day); err == nil {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM counters WHERE day < ?`, t.AddDate(0, 0, -countersKept).Format("2006-01-02"))
	}
	return nil
}

// Counts returns the totals per name from day since on, and the number of
// shops currently remembered as found at high risk.
func (s *Store) Counts(ctx context.Context, since string, now time.Time) (totals map[string]int, remembered int, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, SUM(n) FROM counters WHERE day >= ? GROUP BY name`, since)
	if err != nil {
		return nil, 0, fmt.Errorf("store: %w", err)
	}
	defer rows.Close()
	totals = map[string]int{}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, 0, fmt.Errorf("store: %w", err)
		}
		totals[name] = n
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT host) FROM flagged WHERE expires_at > ?`, now.Unix()).Scan(&remembered); err != nil {
		return nil, 0, fmt.Errorf("store: %w", err)
	}
	return totals, remembered, nil
}

// ExecutorState is what the server noted about a remote executor: when it
// last asked for work, the version it runs and how its jobs ended. It holds
// nothing about the sites it read.
type ExecutorState struct {
	ID       string
	LastSeen time.Time
	Version  string
	Done     int
	Failed   int
}

// ExecutorSeen notes that the executor with this token id asked for work.
func (s *Store) ExecutorSeen(ctx context.Context, id, version string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO executors(id, last_seen, version) VALUES(?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET last_seen = excluded.last_seen, version = excluded.version`, id, now.Unix(), version)
	return err
}

// ExecutorJob counts a job the executor returned, read (ok) or failed.
func (s *Store) ExecutorJob(ctx context.Context, id string, ok bool) error {
	col := "failed"
	if ok {
		col = "done"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE executors SET `+col+` = `+col+` + 1 WHERE id = ?`, id)
	return err
}

// Executors returns what was noted about every executor that ever connected.
func (s *Store) Executors(ctx context.Context) (map[string]ExecutorState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, last_seen, version, done, failed FROM executors`)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	defer rows.Close()
	out := map[string]ExecutorState{}
	for rows.Next() {
		var e ExecutorState
		var seen int64
		if err := rows.Scan(&e.ID, &seen, &e.Version, &e.Done, &e.Failed); err != nil {
			return nil, fmt.Errorf("store: %w", err)
		}
		e.LastSeen = time.Unix(seen, 0).UTC()
		out[e.ID] = e
	}
	return out, rows.Err()
}
