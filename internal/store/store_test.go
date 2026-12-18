package store

import (
	"context"
	"fmt"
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

func TestFlaggedShopsAreRecognisedByOthersOnly(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)

	if _, known, err := s.Flagged(ctx, "host-b", []string{"fp1"}, now); err != nil || known {
		t.Fatalf("an empty memory knows nothing: %v, %v", known, err)
	}
	if err := s.Flag(ctx, "host-a", []string{"fp1", "fp2"}, now, time.Hour); err != nil {
		t.Fatal(err)
	}
	// The shop itself is not "another shop".
	if shops, known, _ := s.Flagged(ctx, "host-a", []string{"fp1"}, now); shops != 0 || known {
		t.Errorf("itself: %d, %v", shops, known)
	}
	if shops, known, _ := s.Flagged(ctx, "host-b", []string{"fp0", "fp2"}, now); shops != 1 || !known {
		t.Errorf("another shop sharing one: %d, %v", shops, known)
	}
	if shops, known, _ := s.Flagged(ctx, "host-b", []string{"fp9"}, now); shops != 0 || !known {
		t.Errorf("nothing shared: %d, %v", shops, known)
	}
	if shops, known, _ := s.Flagged(ctx, "host-b", nil, now); shops != 0 || !known {
		t.Errorf("no fingerprint: %d, %v", shops, known)
	}
	// Two shops sharing two fingerprints are still two shops.
	_ = s.Flag(ctx, "host-c", []string{"fp1", "fp2"}, now, time.Hour)
	if shops, _, _ := s.Flagged(ctx, "host-b", []string{"fp1", "fp2"}, now); shops != 2 {
		t.Errorf("got %d shops", shops)
	}
	// Flagging again replaces; unflagging forgets; time forgets too.
	_ = s.Flag(ctx, "host-c", []string{"fp7"}, now, time.Hour)
	_ = s.Unflag(ctx, "host-a")
	if shops, _, _ := s.Flagged(ctx, "host-b", []string{"fp1", "fp2"}, now); shops != 0 {
		t.Errorf("after replace and unflag: %d", shops)
	}
	if shops, known, _ := s.Flagged(ctx, "host-b", []string{"fp7"}, now.Add(2*time.Hour)); shops != 0 || known {
		t.Errorf("after expiry: %d, %v", shops, known)
	}
	// More fingerprints than one shop may have are cut, not refused.
	many := make([]string, 100)
	for i := range many {
		many[i] = fmt.Sprint("fp-", i)
	}
	if err := s.Flag(ctx, "host-d", many, now, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Flagged(ctx, "host-b", many, now); err != nil {
		t.Fatal(err)
	}
}

func TestCountersAddUpPerDayAndName(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, now := context.Background(), time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, c := range [][2]string{{"2026-12-09", "verdict.red"}, {"2026-12-09", "verdict.red"}, {"2026-12-08", "verdict.red"},
		{"2026-12-09", "cached"}, {"2026-11-01", "verdict.green"}} {
		if err := s.Count(ctx, c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Flag(ctx, "host-a", []string{"fp1", "fp2"}, now, time.Hour)
	totals, remembered, err := s.Counts(ctx, "2026-12-08", now)
	if err != nil {
		t.Fatal(err)
	}
	if totals["verdict.red"] != 3 || totals["cached"] != 1 || totals["verdict.green"] != 0 || remembered != 1 {
		t.Errorf("got %v, %d remembered", totals, remembered)
	}
	// Old days are dropped as new ones are counted.
	_ = s.Count(ctx, "2028-06-01", "verdict.red")
	if totals, _, _ = s.Counts(ctx, "2000-01-01", now); totals["verdict.green"] != 0 || totals["verdict.red"] != 1 {
		t.Errorf("after pruning: %v", totals)
	}
}
