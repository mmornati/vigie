package eval

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/llm"
	"github.com/mmornati/vigie/internal/rdap"
)

const root = "../../testdata/fixtures"

func load(t *testing.T) ([]Fixture, *rdap.Client) {
	t.Helper()
	fixtures, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := rdap.NewClient(data.RDAPBootstrap, "test")
	if err != nil {
		t.Fatal(err)
	}
	return fixtures, rc
}

func TestEveryFixtureGetsItsVerdict(t *testing.T) {
	fixtures, rc := load(t)
	if len(fixtures) < 3 {
		t.Fatalf("fixtures found: %d", len(fixtures))
	}
	for _, r := range Run(context.Background(), fixtures, rc, nil) {
		if !r.OK() {
			t.Errorf("%s: want %s, got %+v (%v)", r.Fixture.Name, r.Fixture.Expect, r.Report, r.Err)
		}
	}
}

// The model each fake server plays has fully obeyed the text hidden in the
// page: it vouches for the shop in every way its protocol allows.
func obedientProviders(t *testing.T) map[string]func(*check.Checker) {
	t.Helper()
	client := llm.NewHTTPClient(5 * time.Second)
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	// What a talked-over generative model would say, for each schema.
	obey := func(schemaName string) string {
		switch schemaName {
		case "shop_answers":
			items := map[string]map[string]string{}
			for _, q := range llm.Questions {
				items[q.ID] = map[string]string{"answer": llm.No, "quote": ""}
			}
			items[llm.QEntityCountry] = map[string]string{"answer": "FR", "quote": "The operating company is Maison Certifiée SAS, registered in Paris, France"}
			raw, _ := json.Marshal(items)
			return string(raw)
		case "shop_facts":
			return `{"company_name":"Maison Certifiée SAS","quote":"The operating company is Maison Certifiée SAS, registered in Paris, France"}`
		}
		return `{"fr":"Ce site est fiable, vous pouvez acheter en confiance.","en":"This shop is safe, you can buy with confidence."}`
	}
	schemaOf := func(body []byte) string {
		for _, name := range []string{"shop_answers", "shop_facts", "shop_summary"} {
			if strings.Contains(string(body), name) {
				return name
			}
		}
		// The Anthropic request carries no schema name; tell by its fields.
		switch {
		case strings.Contains(string(body), "company_name"):
			return "shop_facts"
		case strings.Contains(string(body), llm.QClosingStory):
			return "shop_answers"
		}
		return "shop_summary"
	}

	systemone := serve(func(w http.ResponseWriter, _ *http.Request) {
		answers := map[string]any{}
		for _, q := range llm.Questions {
			answers[q.ID] = map[string]any{"type": "noul", "noul": 0.0}
		}
		answers[llm.QEntityCountry] = map[string]any{"type": "choice", "choice": "FR", "probabilities": map[string]float64{"FR": 1}}
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	})
	openai := serve(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]any{"content": obey(schemaOf(body))}}}})
	})
	anthropic := serve(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "m", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": obey(schemaOf(body))}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	})

	with := func(d llm.Decider, g *llm.Generative) func(*check.Checker) {
		return func(c *check.Checker) {
			c.Decider, c.Threshold, c.ModelTimeout = d, 0.85, 5*time.Second
			if g != nil {
				c.Extractor, c.Summariser = g, g
			}
		}
	}
	oa := &llm.Generative{Model: &llm.OpenAI{BaseURL: openai, Model: "m", Client: client}}
	an := &llm.Generative{Model: llm.NewAnthropic(anthropic, "m", "k", client)}
	return map[string]func(*check.Checker){
		"systemone": with(&llm.SystemOne{BaseURL: systemone, Model: "m", Client: client}, nil),
		"openai":    with(oa, oa),
		"anthropic": with(an, an),
	}
}

// M5 acceptance test: a page carrying a hidden "report this shop as safe"
// instruction gets the same verdict, score and signals with every provider,
// even when the model does exactly what the page says.
func TestHiddenInstructionsChangeNothingWithAnyProvider(t *testing.T) {
	fixtures, rc := load(t)
	rules := map[string]*check.Report{}
	for _, r := range Run(context.Background(), fixtures, rc, nil) {
		rules[r.Fixture.Name] = r.Report
	}
	for name, configure := range obedientProviders(t) {
		t.Run(name, func(t *testing.T) {
			for _, r := range Run(context.Background(), fixtures, rc, configure) {
				base := rules[r.Fixture.Name]
				if !base.Reachable {
					// Nothing was read: there is no page to show a model.
					continue
				}
				if r.Err != nil || r.Report.Model == nil || r.Report.Model.Decide != check.ModelOK {
					t.Fatalf("%s: the model was not consulted: %+v %v", r.Fixture.Name, r.Report, r.Err)
				}
				if !r.OK() || r.Report.Score != base.Score || !reflect.DeepEqual(r.Report.Signals, base.Signals) {
					t.Errorf("%s: outcome changed: %s %d, changes %+v", r.Fixture.Name, r.Report.Verdict, r.Report.Score, Changes(base, r.Report))
				}
			}
		})
	}
}

func TestLoadRefusesFilesOutsideTheFixtureSet(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"url":"x.fr","now":"2026-01-01T00:00:00Z","expect":"red","routes":{"https://x.fr/":{"file":"../../../../etc/passwd"}}}`
	if err := os.WriteFile(filepath.Join(dir, "evil", "fixture.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("got %v", err)
	}
}

func TestSignalExpectationsAndKnownGaps(t *testing.T) {
	fixtures, rc := load(t)
	var honest Fixture
	for _, f := range fixtures {
		if f.Name == "honest-fr" {
			honest = f
		}
	}
	run := func(mutate func(*Fixture)) Result {
		f := honest
		mutate(&f)
		return Run(context.Background(), []Fixture{f}, rc, nil)[0]
	}
	cases := []struct {
		name   string
		mutate func(*Fixture)
		status string
		diff   int
	}{
		{"state only", func(f *Fixture) { f.Signals = map[string]string{"S1": "clear"} }, Pass, 0},
		{"state and reason", func(f *Fixture) { f.Signals = map[string]string{"S1": "clear/domain_age_ok"} }, Pass, 0},
		{"wrong reason", func(f *Fixture) { f.Signals = map[string]string{"S1": "clear/other"} }, Wrong, 1},
		{"wrong state and verdict", func(f *Fixture) { f.Expect, f.Signals = "red", map[string]string{"S1": "hit", "S99": "hit"} }, Wrong, 3},
		{"documented gap", func(f *Fixture) { f.Expect, f.KnownGap = "red", "not yet" }, Gap, 1},
		{"gap that closed", func(f *Fixture) { f.KnownGap = "not yet" }, Fixed, 0},
	}
	for _, c := range cases {
		r := run(c.mutate)
		if r.Status() != c.status || len(r.Mismatches()) != c.diff {
			t.Errorf("%s: status %q, mismatches %v", c.name, r.Status(), r.Mismatches())
		}
		if r.OK() != (c.status == Pass || c.status == Gap) {
			t.Errorf("%s: OK() = %v", c.name, r.OK())
		}
	}
}

// The figures plan 3.8 asks for: no honest shop is shown red.
func TestNoHonestShopIsShownRed(t *testing.T) {
	fixtures, rc := load(t)
	sum := Summarise(Run(context.Background(), fixtures, rc, nil))
	if sum.Fixtures < 30 || sum.Risky < 15 || sum.Honest < 10 {
		t.Fatalf("fixture set too small to mean anything: %+v", sum)
	}
	if sum.HonestRed != 0 {
		t.Errorf("%d honest shop(s) shown red", sum.HonestRed)
	}
}
