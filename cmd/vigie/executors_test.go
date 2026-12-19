package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/auth"
	"github.com/mmornati/vigie/internal/store"
)

func TestExecutorsCommandShowsWhoIsThere(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 18, 0, 0, 0, time.UTC)
	ids := map[string]string{}
	for _, name := range []string{"home", "office", "old", "spare"} {
		_, rec, err := auth.GenerateExecutor(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AddToken(ctx, rec); err != nil {
			t.Fatal(err)
		}
		ids[name] = rec.ID
	}
	_, person, _ := auth.Generate("Camille")
	_ = st.AddToken(ctx, person)

	_ = st.ExecutorSeen(ctx, ids["home"], "v0.5.0", now.Add(-10*time.Second))
	_ = st.ExecutorJob(ctx, ids["home"], true)
	_ = st.ExecutorJob(ctx, ids["home"], true)
	_ = st.ExecutorJob(ctx, ids["home"], false)
	_ = st.ExecutorSeen(ctx, ids["office"], "v0.4.0", now.Add(-3*time.Hour))
	_ = st.ExecutorSeen(ctx, ids["old"], "v0.5.0", now.Add(-5*time.Second))
	_, _ = st.RevokeToken(ctx, ids["old"], now)

	tokens, _ := st.ListTokens(ctx)
	states, err := st.Executors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printExecutors(&out, tokens, states, now, "v0.5.0")
	lines := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		lines[strings.Fields(l)[1]] = l
	}
	for name, want := range map[string][]string{
		"home":   {"connected", "sites read 2, failed 1", "version v0.5.0"},
		"office": {"silent for 3 h", "version v0.4.0 (this server runs v0.5.0"},
		"old":    {"revoked"},
		"spare":  {"never connected"},
	} {
		for _, w := range want {
			if !strings.Contains(lines[name], w) {
				t.Errorf("%s: %q lacks %q", name, lines[name], w)
			}
		}
	}
	if strings.Contains(lines["home"], "this server runs") || strings.Contains(out.String(), "Camille") || len(lines) != 4 {
		t.Errorf("unexpected output:\n%s", out.String())
	}

	// A server built from the sources has no number to compare with.
	out.Reset()
	printExecutors(&out, tokens, states, now, "dev")
	if strings.Contains(out.String(), "this server runs") {
		t.Errorf("an unnumbered build warns about versions:\n%s", out.String())
	}

	out.Reset()
	printExecutors(&out, []auth.Record{person}, nil, now, "v0.5.0")
	if !strings.Contains(out.String(), "No executor") {
		t.Errorf("no executor: %q", out.String())
	}
}
