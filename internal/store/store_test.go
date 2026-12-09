package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheRoundTripAndExpiry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vigie.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)

	if _, ok, err := s.GetReport(ctx, "a.fr", now); err != nil || ok {
		t.Fatalf("empty cache: ok=%v err=%v", ok, err)
	}
	if err := s.PutReport(ctx, "a.fr", []byte(`{"v":1}`), now, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := s.GetReport(ctx, "a.fr", now.Add(59*time.Minute)); !ok || string(got) != `{"v":1}` {
		t.Fatalf("hit expected: %s %v", got, ok)
	}
	if _, ok, _ := s.GetReport(ctx, "a.fr", now.Add(time.Hour)); ok {
		t.Fatal("entry must expire at its TTL")
	}
	// Overwrite, and check a domain with SQL metacharacters is just data.
	_ = s.PutReport(ctx, "a.fr", []byte(`{"v":2}`), now, time.Hour)
	_ = s.PutReport(ctx, `x'; DROP TABLE cache;--`, []byte(`{}`), now, time.Hour)
	if got, ok, _ := s.GetReport(ctx, "a.fr", now); !ok || string(got) != `{"v":2}` {
		t.Fatalf("overwrite: %s %v", got, ok)
	}
	s.Close()

	// Data survives a reopen.
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, _ := s.GetReport(ctx, "a.fr", now); !ok {
		t.Fatal("cache lost after reopen")
	}
	// Expired rows are purged on write.
	_ = s.PutReport(ctx, "b.fr", []byte(`{}`), now.Add(2*time.Hour), time.Hour)
	var n int
	_ = s.db.QueryRow(`SELECT count(*) FROM cache`).Scan(&n)
	if n != 1 {
		t.Fatalf("expected 1 live row after purge, got %d", n)
	}
}

func TestSchemaHoldsNoPersonalColumns(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info('cache')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	allowed := map[string]bool{"domain": true, "report": true, "checked_at": true, "expires_at": true}
	for rows.Next() {
		var name string
		_ = rows.Scan(&name)
		if !allowed[name] {
			t.Errorf("unexpected column %q in cache: only domain, result and timestamps may be stored", name)
		}
	}
}
