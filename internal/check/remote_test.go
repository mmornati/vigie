package check

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mmornati/vigie/internal/llm"
	"github.com/mmornati/vigie/internal/signals"
)

const shopURL = "https://boutique-fixture.fr/"

// refusing is the fixture shop turning this server away from the given
// addresses.
func refusing(paths ...string) *fakeWeb {
	web := shellNL()
	web.routes = maps.Clone(web.routes)
	for _, p := range paths {
		web.routes["https://boutique-fixture.fr"+p] = route{status: 403}
	}
	return web
}

// farRead is what an executor that the shop does not refuse sends back, over
// the wire: what does not travel is lost.
func farRead(t *testing.T) RemoteRead {
	t.Helper()
	c := newChecker(t, shellNL())
	c.KeepPages = true
	rep := runCheck(t, c, shopURL)
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "retour") || len(rep.Pages) < 4 {
		t.Fatalf("page text belongs next to the report, not in it: %d pages", len(rep.Pages))
	}
	var out Report
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return RemoteRead{Report: &out, Pages: rep.Pages}
}

func sending(reads ...RemoteRead) func(context.Context, string, bool) ([]RemoteRead, error) {
	return func(_ context.Context, _ string, excerpts bool) ([]RemoteRead, error) {
		out := append([]RemoteRead(nil), reads...)
		for i := range out {
			if !excerpts {
				out[i].Pages = nil
			}
		}
		return out, nil
	}
}

var policyPages = []string{"/pages/mentions-legales", "/pages/politique-de-retour", "/pages/politique-d-expedition", "/pages/contact", "/pages/conditions-generales", "/products.json?limit=100"}

// A shop that shows its home page and refuses the rest is completed by an
// executor, signal by signal.
func TestAPartialReadIsCompleted(t *testing.T) {
	whole := runCheck(t, newChecker(t, shellNL()), shopURL)
	alone := runCheck(t, newChecker(t, refusing(policyPages...)), shopURL)
	if !alone.Reachable || alone.Remote || alone.Coverage >= whole.Coverage {
		t.Fatalf("the fixture must be read in part: %+v", alone)
	}
	c := newChecker(t, refusing(policyPages...))
	c.Remote = sending(farRead(t))
	rep := runCheck(t, c, shopURL)
	if !rep.Remote || rep.Coverage != whole.Coverage || rep.Score != whole.Score || rep.Verdict != whole.Verdict {
		t.Errorf("completed: %s %d %d%%, want %s %d %d%%", rep.Verdict, rep.Score, rep.Coverage, whole.Verdict, whole.Score, whole.Coverage)
	}

	// An executor that is wrong, or lies, about a warning this server has
	// read for itself does not remove it.
	liar := farRead(t)
	for i := range liar.Report.Signals {
		s := &liar.Report.Signals[i]
		if s.ID == "S10" {
			*s = signals.Result{ID: "S10", State: signals.Clear, Code: "no_closing_story"}
		}
	}
	c = newChecker(t, refusing(policyPages...))
	c.Remote = sending(liar)
	if s := byID(runCheck(t, c, shopURL))["S10"]; s.State != signals.Hit {
		t.Errorf("a warning read here was removed: %+v", s)
	}

	// Anything that is not a report leaves the local answer as it was.
	bad := farRead(t)
	bad.Report.Signals[4].Code = "call_0800123456"
	c = newChecker(t, refusing(policyPages...))
	c.Remote = sending(bad, RemoteRead{}, RemoteRead{Report: &Report{Reachable: true, Domain: "evil.example"}})
	if rep := runCheck(t, c, shopURL); rep.Remote || !reflect.DeepEqual(rep.Signals, alone.Signals) {
		t.Errorf("a malformed report was used: %+v", rep)
	}
}

// Executors are asked when the shop turned this server away, not whenever
// something is missing.
func TestExecutorsAreNotAskedWithoutARefusal(t *testing.T) {
	web := shellNL()
	web.routes = maps.Clone(web.routes)
	for _, p := range policyPages {
		delete(web.routes, "https://boutique-fixture.fr"+p)
	}
	c := newChecker(t, web)
	c.Remote = func(context.Context, string, bool) ([]RemoteRead, error) {
		t.Error("asked about pages the shop says it does not have")
		return nil, nil
	}
	runCheck(t, c, shopURL)
}

// Two executors that each saw a part are put together.
func TestTwoExecutorsAreCombined(t *testing.T) {
	whole := runCheck(t, newChecker(t, shellNL()), shopURL)
	half := func(blank ...string) RemoteRead {
		r := farRead(t)
		for i, s := range r.Report.Signals {
			for _, id := range blank {
				if s.ID == id {
					r.Report.Signals[i] = signals.All(signals.Evidence{})[i]
				}
			}
		}
		return r
	}
	c := newChecker(t, refusing("/"))
	c.Remote = sending(half("S5", "S8", "S9"), RemoteRead{Report: &Report{Domain: "boutique-fixture.fr"}}, half("S2", "S10", "S13"))
	if rep := runCheck(t, c, shopURL); !rep.Remote || rep.Score != whole.Score || rep.Coverage != whole.Coverage {
		t.Errorf("combined: %d %d%%, want %d %d%%", rep.Score, rep.Coverage, whole.Score, whole.Coverage)
	}
}

// The models are asked once, with the text an executor sent.
func TestModelsReadWhatAnExecutorSent(t *testing.T) {
	read := farRead(t)
	// The patterns of the executor saw nothing about returns: the model will.
	for i, s := range read.Report.Signals {
		if s.ID == "S8" {
			read.Report.Signals[i] = signals.Result{ID: "S8", State: signals.Clear, Code: "returns_policy_ok"}
		}
	}
	read.Pages = map[string]string{
		"returns":  "Pour renvoyer un article, notre service vous dira comment faire. Compte FR76 3000 6000 0112 3456 7890 189.\x00\x1b[31m",
		"legal":    strings.Repeat("é", 20000),
		"evil":     "a page this server does not know",
		"shipping": "Livraison en France.\xff\xfe",
	}
	m := &fakeModel{answers: llm.Answers{llm.QReturnAddressOnRequest: {Value: llm.Yes, Prob: 0.99}}}
	c := withModel(newChecker(t, refusing("/")), nil)
	plain := func() *Report { c.Remote = sending(read); return runCheck(t, c, shopURL) }()
	c = withModel(newChecker(t, refusing("/")), m)
	c.Remote = sending(read)
	rep := runCheck(t, c, shopURL)

	if s := byID(rep)["S8"]; s.State != signals.Hit || s.Params["probable"] != true {
		t.Errorf("S8 = %+v", s)
	}
	for id, s := range byID(plain) {
		if id != "S8" && !reflect.DeepEqual(s, byID(rep)[id]) {
			t.Errorf("%s changed from %+v to %+v: cut text is no evidence that something is missing", id, s, byID(rep)[id])
		}
	}
	decide := 0
	for _, doc := range m.docs {
		text := doc.Text()
		if len(text) > llm.MaxDocumentBytes+100 || strings.ContainsAny(text, "\x00\x1b") || !utf8.ValidString(text) || strings.Contains(text, "FR76") || strings.Contains(text, "does not know") {
			t.Errorf("text given to a model: %.200q", text)
		}
		if strings.Contains(text, "notre service vous dira") {
			decide++
		}
	}
	if decide != 1 {
		t.Errorf("the decision model was asked %d times", decide)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "notre service") {
		t.Error("page text is in the report")
	}
}

// A model that vouches for a shop changes nothing, whoever read the pages.
func TestAModelCannotClearWhatAnExecutorFound(t *testing.T) {
	c := withModel(newChecker(t, refusing("/")), nil)
	c.Remote = sending(farRead(t))
	plain := runCheck(t, c, shopURL)
	bought := &fakeModel{
		answers: llm.Answers{
			llm.QReturnAddressOnRequest: {Value: llm.No, Prob: 1}, llm.QShipsFromAsia: {Value: llm.No, Prob: 1},
			llm.QClosingStory: {Value: llm.No, Prob: 1}, llm.QEntityCountry: {Value: "FR", Prob: 1, Quote: "forged"},
		},
		facts: llm.Facts{CompanyName: "Maison Honnête SAS"},
	}
	c = withModel(newChecker(t, refusing("/")), bought)
	c.Remote = sending(farRead(t))
	rep := runCheck(t, c, shopURL)
	if len(bought.docs) == 0 {
		t.Fatal("the model was not consulted")
	}
	if !reflect.DeepEqual(rep.Signals, plain.Signals) || rep.Score != plain.Score {
		t.Errorf("a model changed the outcome:\n%+v\n%+v", rep.Signals, plain.Signals)
	}
}

// A report from the cache that is scored again, because the person looks at
// an article, keeps its coverage.
func TestACachedReportKeepsItsWeights(t *testing.T) {
	c := newChecker(t, shellNL())
	c.Cache = &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	first := runCheck(t, c, shopURL)
	ctx := context.WithValue(context.Background(), articleKey{}, []string{"Gucci"})
	rep, err := c.Check(ctx, shopURL)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Cached || rep.Coverage != first.Coverage || byID(rep)["S15"].State != signals.Hit {
		t.Errorf("cached=%v coverage %d, want %d; S15 %+v", rep.Cached, rep.Coverage, first.Coverage, byID(rep)["S15"])
	}
}

// Completing an answer is bounded: the person already has one.
func TestCompletingAnAnswerIsBounded(t *testing.T) {
	c := newChecker(t, refusing(policyPages...))
	c.Remote = func(ctx context.Context, _ string, _ bool) ([]RemoteRead, error) {
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > completeWait {
			t.Error("no bound on the wait")
		}
		return nil, context.DeadlineExceeded
	}
	if rep := runCheck(t, c, shopURL); !rep.Reachable || rep.Remote {
		t.Errorf("the local answer must stand: %+v", rep)
	}
}
