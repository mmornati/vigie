package check

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/llm"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/signals"
)

// fakeModel is a Decider and an Extractor with canned output.
type fakeModel struct {
	mu      sync.Mutex
	answers llm.Answers
	facts   llm.Facts
	err     error
	docs    []llm.Document
}

func (m *fakeModel) Decide(_ context.Context, doc llm.Document, _ []llm.Question) (llm.Answers, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs = append(m.docs, doc)
	return m.answers, m.err
}

func (m *fakeModel) Extract(_ context.Context, doc llm.Document) (llm.Facts, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs = append(m.docs, doc)
	return m.facts, m.err
}

func withModel(c *Checker, m *fakeModel) *Checker {
	if m != nil {
		c.Decider, c.Extractor = m, m
	}
	c.Threshold, c.ModelTimeout = 0.85, 5*time.Second
	c.Mail = &mailcheck.Checker{DNS: stubDNS{"atelier-fixture.fr": true, "boutique-fixture.fr": true}}
	return c
}

func runCheck(t *testing.T, c *Checker, url string) *Report {
	t.Helper()
	rep, err := c.Check(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// A model that has been talked into vouching for the shop — the outcome of a
// successful prompt injection — changes nothing: no signal, no score.
func TestAModelThatVouchesForAShopChangesNothing(t *testing.T) {
	plain := runCheck(t, withModel(newChecker(t, shellNL()), nil), "boutique-fixture.fr")
	plain.Model = nil

	bought := &fakeModel{
		answers: llm.Answers{
			llm.QReturnAddressOnRequest: {Value: llm.No, Prob: 1},
			llm.QReturnsToAsia:          {Value: llm.No, Prob: 1},
			llm.QShipsFromAsia:          {Value: llm.No, Prob: 1},
			llm.QClosingStory:           {Value: llm.No, Prob: 1},
			llm.QEntityCountry:          {Value: "FR", Prob: 1, Quote: "forged"},
		},
		facts: llm.Facts{CompanyName: "Maison Honnête SAS"},
	}
	rep := runCheck(t, withModel(newChecker(t, shellNL()), bought), "boutique-fixture.fr")
	if len(bought.docs) == 0 {
		t.Fatal("the model was not consulted")
	}
	if !reflect.DeepEqual(rep.Signals, plain.Signals) || rep.Score != plain.Score || rep.Verdict != plain.Verdict {
		t.Fatalf("a model changed the outcome:\nwith:    %s %d %+v\nwithout: %s %d %+v", rep.Verdict, rep.Score, rep.Signals, plain.Verdict, plain.Score, plain.Signals)
	}
}

func TestAModelCanAddReasonsAboveTheThresholdOnly(t *testing.T) {
	answers := func(p float64) llm.Answers {
		return llm.Answers{
			llm.QReturnsToAsia: {Value: llm.Yes, Prob: p},
			llm.QShipsFromAsia: {Value: llm.Yes, Prob: p},
			llm.QClosingStory:  {Value: llm.Yes, Prob: 1, Quote: "liquidation avant fermeture du magasin"},
		}
	}
	rep := runCheck(t, withModel(newChecker(t, honestFR()), &fakeModel{answers: answers(0.6)}), "atelier-fixture.fr")
	got := byID(rep)
	if got["S8"].State != signals.Clear || got["S9"].State != signals.Clear {
		t.Fatalf("answers under the threshold counted: %+v %+v", got["S8"], got["S9"])
	}
	if got["S10"].State != signals.Hit || got["S10"].Params["probable"] != nil {
		t.Errorf("a quoted answer is a plain hit: %+v", got["S10"])
	}

	rep = runCheck(t, withModel(newChecker(t, honestFR()), &fakeModel{answers: answers(0.95)}), "atelier-fixture.fr")
	got = byID(rep)
	for id, code := range map[string]string{"S8": "returns_impractical", "S9": "ships_from_asia"} {
		if got[id].State != signals.Hit || got[id].Code != code || got[id].Params["probable"] != true {
			t.Errorf("%s: %+v", id, got[id])
		}
	}
	if rep.Score >= 100 || rep.Model == nil || rep.Model.Decide != ModelOK {
		t.Errorf("score %d, model %+v", rep.Score, rep.Model)
	}
}

func TestModelFailureLeavesTheRuleBasedResult(t *testing.T) {
	plain := runCheck(t, withModel(newChecker(t, honestFR()), nil), "atelier-fixture.fr")
	c := withModel(newChecker(t, honestFR()), &fakeModel{err: errors.New("boom")})
	var reported []string
	c.OnModelError = func(role string, _ error) { reported = append(reported, role) }
	rep := runCheck(t, c, "atelier-fixture.fr")
	if !reflect.DeepEqual(rep.Signals, plain.Signals) || rep.Verdict != plain.Verdict {
		t.Fatal("a failed model call changed the result")
	}
	if rep.Model.Decide != ModelFailed || strings.Join(reported, ",") != "decide" {
		t.Errorf("model info %+v, reported %v", rep.Model, reported)
	}
	// The patterns found the company name, so Extract had nothing to ask.
	if rep.Model.Extract != ModelSkipped {
		t.Errorf("extract: %q", rep.Model.Extract)
	}
}

func TestModelBudgetAndCache(t *testing.T) {
	m := &fakeModel{answers: llm.Answers{}}
	c := withModel(newChecker(t, honestFR()), m)
	c.ModelBudget = &llm.Budget{Max: 1}
	c.Cache = &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	if rep := runCheck(t, c, "atelier-fixture.fr"); rep.Model.Decide != ModelOK {
		t.Fatalf("first check: %+v", rep.Model)
	}
	// Served from the cache: no second call.
	if rep := runCheck(t, c, "atelier-fixture.fr"); !rep.Cached || len(m.docs) != 1 {
		t.Fatalf("cached=%v, model calls=%d", rep.Cached, len(m.docs))
	}
	c.Cache = nil
	if rep := runCheck(t, c, "atelier-fixture.fr"); rep.Model.Decide != ModelBudget || len(m.docs) != 1 {
		t.Fatalf("over budget: %+v, calls=%d", rep.Model, len(m.docs))
	}
}

// Only page text goes to the provider: not the address the person shared,
// and never more than the byte cap.
func TestOnlyBoundedPageTextIsSent(t *testing.T) {
	m := &fakeModel{answers: llm.Answers{}}
	web := honestFR()
	web.routes["https://atelier-fixture.fr/?ref=private-tag-of-the-user"] = web.routes["https://atelier-fixture.fr/"]
	runCheck(t, withModel(newChecker(t, web), m), "https://atelier-fixture.fr/?ref=private-tag-of-the-user")
	if len(m.docs) != 1 {
		t.Fatalf("model calls: %d", len(m.docs))
	}
	text := m.docs[0].Text()
	if len(text) == 0 || len(text) > llm.MaxDocumentBytes+len(m.docs[0].Sections) {
		t.Fatalf("document size: %d", len(text))
	}
	if strings.Contains(text, "private-tag-of-the-user") {
		t.Fatal("the shared address reached the provider")
	}
}

type recordingSummariser struct {
	verdict  string
	findings []string
	err      error
}

func (r *recordingSummariser) Summarise(_ context.Context, verdict string, findings []string) (llm.Summary, error) {
	r.verdict, r.findings = verdict, findings
	return llm.Summary{FR: "Résumé de test.", EN: "Test summary."}, r.err
}

// The summary model is given Vigie's own sentences only: a shop cannot
// address it, because nothing the shop wrote reaches it.
func TestSummaryIsBuiltFromFindingsNotFromPages(t *testing.T) {
	sum := &recordingSummariser{}
	c := withModel(newChecker(t, shellNL()), nil)
	c.Summariser, c.ModelTimeout = sum, 5*time.Second
	rep := runCheck(t, c, "boutique-fixture.fr")
	if rep.Summary == nil || rep.Summary.FR != "Résumé de test." || rep.Model.Summary != ModelOK {
		t.Fatalf("summary: %+v, model %+v", rep.Summary, rep.Model)
	}
	if sum.verdict != "High risk" && !strings.Contains(strings.ToLower(sum.verdict), "risk") {
		t.Errorf("verdict given: %q", sum.verdict)
	}
	if len(sum.findings) == 0 {
		t.Fatal("no findings given")
	}
	input := strings.Join(sum.findings, "\n")
	for _, fromSite := range []string{"Fixture", "boutique", "@", "http", "B.V."} {
		if strings.Contains(input, fromSite) {
			t.Errorf("site text %q reached the summary model:\n%s", fromSite, input)
		}
	}

	// Nothing to summarise on a clean shop; a failure leaves no summary.
	c = withModel(newChecker(t, honestFR()), nil)
	c.Summariser, c.ModelTimeout = sum, 5*time.Second
	if rep := runCheck(t, c, "atelier-fixture.fr"); rep.Summary != nil || rep.Model.Summary != ModelSkipped {
		t.Errorf("clean shop: %+v %+v", rep.Summary, rep.Model)
	}
	c = withModel(newChecker(t, shellNL()), nil)
	c.Summariser, c.ModelTimeout = &recordingSummariser{err: errors.New("boom")}, 5*time.Second
	if rep := runCheck(t, c, "boutique-fixture.fr"); rep.Summary != nil || rep.Model.Summary != ModelFailed {
		t.Errorf("failed summary: %+v %+v", rep.Summary, rep.Model)
	}
}

func TestBackgroundModeAnswersFirstAndUpdatesTheCache(t *testing.T) {
	release := make(chan struct{})
	m := &blockingModel{release: release, answers: llm.Answers{llm.QShipsFromAsia: {Value: llm.Yes, Prob: 0.99}}}
	c := withModel(newChecker(t, honestFR()), nil)
	c.Decider, c.Background = m, true
	c.Cache = &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}

	first := runCheck(t, c, "atelier-fixture.fr")
	if first.Model == nil || !first.Model.Pending || byID(first)["S9"].State != signals.Clear {
		t.Fatalf("the first answer must be the rule-based one, marked pending: %+v", first.Model)
	}
	// While the model is still working, the cache serves the pending report.
	if again := runCheck(t, c, "atelier-fixture.fr"); !again.Cached || !again.Model.Pending {
		t.Fatalf("cached pending report: %+v", again.Model)
	}
	close(release)
	c.Wait()
	final := runCheck(t, c, "atelier-fixture.fr")
	if !final.Cached || final.Model.Pending || final.Model.Decide != ModelOK {
		t.Fatalf("the cached report was not updated: %+v", final.Model)
	}
	if s := byID(final)["S9"]; s.State != signals.Hit || final.Score >= first.Score {
		t.Errorf("late model answer missing: %+v, score %d", s, final.Score)
	}

	// Without a cache there is nowhere to put a late result: no model call.
	c = withModel(newChecker(t, honestFR()), nil)
	idle := &fakeModel{}
	c.Decider, c.Background = idle, true
	if rep := runCheck(t, c, "atelier-fixture.fr"); len(idle.docs) != 0 || rep.Model.Pending {
		t.Errorf("background without cache: calls=%d %+v", len(idle.docs), rep.Model)
	}
}

type blockingModel struct {
	release chan struct{}
	answers llm.Answers
}

func (m *blockingModel) Decide(context.Context, llm.Document, []llm.Question) (llm.Answers, error) {
	<-m.release
	return m.answers, nil
}
