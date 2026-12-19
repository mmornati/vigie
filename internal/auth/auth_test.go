package auth_test

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/auth"
	"github.com/mmornati/vigie/internal/store"
	_ "modernc.org/sqlite"
)

func open(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestTokenLifecycle(t *testing.T) {
	s, path := open(t)
	ctx := context.Background()
	plain, rec, err := auth.Generate("Maman")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "vg_"+rec.ID+"_") || len(plain) != 3+8+1+43 {
		t.Fatalf("unexpected token shape (length %d)", len(plain))
	}
	if err := s.AddToken(ctx, rec); err != nil {
		t.Fatal(err)
	}
	v := &auth.Verifier{Store: s, Now: func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }}
	if id, ok := v.Verify(ctx, plain); !ok || id != rec.ID {
		t.Fatal("valid token refused")
	}
	// Last use is recorded as a day only.
	got, _, _ := s.TokenByID(ctx, rec.ID)
	if got.LastUsedDay != "2026-12-09" {
		t.Errorf("LastUsedDay = %q", got.LastUsedDay)
	}

	// The plaintext is nowhere in the database file.
	s.Close()
	db, _ := sql.Open("sqlite", "file:"+path)
	var stored []byte
	_ = db.QueryRow(`SELECT hash FROM tokens WHERE id = ?`, rec.ID).Scan(&stored)
	db.Close()
	if len(stored) != 32 || bytes.Contains(stored, []byte(plain)) {
		t.Fatal("the store must hold a 32-byte hash")
	}
	// The secret is base64url: it may itself contain "_", so it is cut by
	// position, after "vg_", the 8-character id and "_".
	secret := plain[len("vg_")+len(rec.ID)+1:]
	if len(secret) != 43 {
		t.Fatalf("secret of %d characters", len(secret))
	}
	for _, f := range []string{path, path + "-wal"} {
		raw, _ := readFile(f)
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("token secret found in %s", f)
		}
	}
}

func TestRejectedTokens(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	plain, rec, _ := auth.Generate("Papa")
	_ = s.AddToken(ctx, rec)
	other, _, _ := auth.Generate("Nobody") // well-formed, never stored
	v := &auth.Verifier{Store: s}

	flipped := plain[:len(plain)-1] + "A"
	if flipped == plain {
		flipped = plain[:len(plain)-1] + "B"
	}
	for name, tok := range map[string]string{
		"empty":            "",
		"garbage":          "hello",
		"unknown id":       other,
		"wrong secret":     flipped,
		"truncated":        plain[:len(plain)-5],
		"extra suffix":     plain + "x",
		"sql in id":        "vg_' OR 1=1_" + strings.Repeat("a", 43),
		"another's secret": "vg_" + rec.ID + other[11:],
	} {
		if _, ok := v.Verify(ctx, tok); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, ok := v.Verify(ctx, plain); !ok {
		t.Fatal("control: valid token refused")
	}
	if done, err := s.RevokeToken(ctx, rec.ID, time.Now()); err != nil || !done {
		t.Fatalf("revoke: %v %v", done, err)
	}
	if _, ok := v.Verify(ctx, plain); ok {
		t.Fatal("revoked token accepted")
	}
	if done, _ := s.RevokeToken(ctx, rec.ID, time.Now()); done {
		t.Error("revoking twice should report nothing done")
	}
	list, err := s.ListTokens(ctx)
	if err != nil || len(list) != 1 || !list[0].Revoked || list[0].Name != "Papa" || list[0].Hash != nil {
		t.Errorf("list = %+v, err = %v", list, err)
	}
}

func TestNamesAndBearer(t *testing.T) {
	for _, bad := range []string{"", " ", "a\nb", strings.Repeat("x", 41), "<script>", "-x"} {
		if _, _, err := auth.Generate(bad); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	for _, good := range []string{"Maman", "Papa iPhone", "Élodie_2", "tante.jo-1"} {
		if _, _, err := auth.Generate(good); err != nil {
			t.Errorf("name %q refused", good)
		}
	}
	a, _, _ := auth.Generate("x")
	b, _, _ := auth.Generate("x")
	if a == b {
		t.Fatal("tokens must be unique")
	}
	if tok, ok := auth.Bearer("Bearer abc"); !ok || tok != "abc" {
		t.Error("Bearer")
	}
	if tok, ok := auth.Bearer("bearer  abc "); !ok || tok != "abc" {
		t.Error("bearer, case-insensitive")
	}
	for _, bad := range []string{"", "Bearer", "Bearer ", "Basic abc", "abc"} {
		if _, ok := auth.Bearer(bad); ok && bad != "Bearer " {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestExecutorTokensAndPersonTokensNeverMix(t *testing.T) {
	st, _ := open(t)
	ctx := context.Background()
	person, prec, err := auth.Generate("Camille")
	if err != nil {
		t.Fatal(err)
	}
	exec, erec, err := auth.GenerateExecutor("maison")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []auth.Record{prec, erec} {
		if err := st.AddToken(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	v := &auth.Verifier{Store: st}
	if !strings.HasPrefix(exec, "vx_") || !erec.IsExecutor() || prec.IsExecutor() {
		t.Fatalf("shapes: %q %+v", exec[:3], erec.Name)
	}
	if _, ok := v.Verify(ctx, person); !ok {
		t.Error("a person's token must run checks")
	}
	if _, ok := v.VerifyExecutor(ctx, exec); !ok {
		t.Error("an executor's token must be accepted as one")
	}
	// Neither passes for the other, as it is or with the other's prefix.
	for name, tok := range map[string]string{
		"executor as person":  exec,
		"executor relabelled": "vg_" + exec[3:],
	} {
		if _, ok := v.Verify(ctx, tok); ok {
			t.Errorf("%s runs checks", name)
		}
	}
	for name, tok := range map[string]string{
		"person as executor": person,
		"person relabelled":  "vx_" + person[3:],
	} {
		if _, ok := v.VerifyExecutor(ctx, tok); ok {
			t.Errorf("%s is accepted as an executor", name)
		}
	}
	if _, _, err := auth.Generate("executor:maison"); err == nil {
		t.Error("a person's token name cannot carry the executor mark")
	}
}
