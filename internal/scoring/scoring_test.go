package scoring

import (
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/signals"
)

func h(id string, w, p int) signals.Result {
	return signals.Result{ID: id, State: signals.Hit, Weight: w, Penalty: p}
}
func c(id string, w int) signals.Result {
	return signals.Result{ID: id, State: signals.Clear, Weight: w}
}
func u(id string, w int) signals.Result {
	return signals.Result{ID: id, State: signals.Unknown, Weight: w}
}

func TestEvaluate(t *testing.T) {
	cases := []struct {
		name        string
		results     []signals.Result
		reachable   bool
		established bool
		verdict     Verdict
		score       int
	}{
		{"all clear", []signals.Result{c("S1", 30), c("S5", 20), c("S13", 25)}, true, false, Green, 100},
		{"one hard finding is never green", []signals.Result{h("S1", 30, 30), c("S5", 20), c("S13", 25), c("S7", 30)}, true, false, Orange, 70},
		{"a ceased company is never green", []signals.Result{h("S3", 25, 25), c("S1", 30), c("S13", 25), c("S7", 30)}, true, false, Orange, 75},
		{"a false origin claim is a hard finding", []signals.Result{h("S2", 20, 20), h("S1", 30, 20), c("S13", 25), c("S7", 30)}, true, false, Red, 60},
		{"a foreign entity without an origin claim is not", []signals.Result{h("S2", 20, 15), c("S1", 30), c("S13", 25), c("S7", 30)}, true, false, Green, 85},
		{"a score of 40 is red", []signals.Result{h("S5", 20, 20), h("S8", 15, 15), h("S10", 15, 15), h("S9", 10, 10), c("S1", 30)}, true, false, Red, 40},
		{"nothing wrong in too little is not green", []signals.Result{c("S1", 30), c("S13", 25), u("S5", 20), u("S7", 30)}, true, false, Unknown, 100},
		{"green needs six tenths of the weight", []signals.Result{c("S1", 30), c("S13", 25), c("S8", 15), u("S5", 20), u("S3", 25)}, true, false, Green, 100},
		{"one moderate issue", []signals.Result{h("S5", 20, 20), h("S8", 15, 15), c("S1", 30), c("S13", 25)}, true, false, Orange, 65},
		{"score below 40", []signals.Result{h("S5", 20, 20), h("S8", 15, 15), h("S10", 15, 15), h("S2", 20, 15), c("S1", 30)}, true, false, Red, 35},
		{"two strong signals beat a decent score", []signals.Result{h("S1", 30, 20), h("S13", 25, 25), c("S5", 20), c("S7", 30)}, true, false, Red, 55},
		{"an incomplete legal notice is not a hard finding", []signals.Result{h("S13", 25, 10), c("S1", 30), c("S5", 20), c("S7", 30)}, true, false, Green, 90},
		{"a 10-point S1 is not strong", []signals.Result{h("S1", 30, 10), h("S13", 25, 25), c("S5", 20), c("S7", 30)}, true, false, Orange, 65},
		{"soft S11 and weak S7 are not strong", []signals.Result{h("S11", 25, 5), h("S7", 30, 10), c("S1", 30), c("S13", 25)}, true, false, Green, 85},
		{"mostly unknown is never green", []signals.Result{c("S1", 30), u("S5", 20), u("S13", 25), u("S7", 30)}, true, false, Unknown, 100},
		{"unreachable site", []signals.Result{c("S1", 30), c("S2", 20)}, false, false, Unknown, 100},
		{"red wins over low coverage", []signals.Result{h("S1", 30, 30), h("S7", 30, 30), u("S5", 20), u("S13", 25), u("S3", 25), u("S8", 15)}, true, false, Red, 40},
		{"established site ignores heuristics", []signals.Result{h("S5", 20, 20), h("S10", 15, 15), h("S8", 15, 15), h("S9", 10, 10), h("S6", 5, 5)}, true, true, Established, 35},
		{"established does not excuse two strong signals", []signals.Result{h("S13", 25, 25), h("S7", 30, 30), c("S1", 30)}, true, true, Red, 45},
		{"score floors at zero", []signals.Result{h("S1", 30, 30), h("S7", 30, 30), h("S13", 25, 25), h("S3", 25, 25)}, true, false, Red, 0},
		{"no signal at all", nil, true, false, Unknown, 100},
	}
	for _, tc := range cases {
		got := Evaluate(tc.results, tc.reachable, tc.established)
		if got.Verdict != tc.verdict || got.Score != tc.score {
			t.Errorf("%s: got %s/%d (coverage %.2f), want %s/%d", tc.name, got.Verdict, got.Score, got.Coverage, tc.verdict, tc.score)
		}
	}
}

func TestCoverage(t *testing.T) {
	got := Evaluate([]signals.Result{c("a", 30), h("b", 20, 5), u("c", 50)}, true, false)
	if got.Coverage != 0.5 {
		t.Errorf("Coverage = %v", got.Coverage)
	}
}

func TestEstablished(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	old := now.AddDate(-10, 0, 0)
	if !InTopSites("google.com") || InTopSites("boutique-fixture.fr") || InTopSites("") {
		t.Fatal("top-sites lookup is wrong")
	}
	if !IsEstablished("google.com", old, now) {
		t.Error("google.com should be established")
	}
	if IsEstablished("google.com", now.AddDate(-1, 0, 0), now) {
		t.Error("a recently registered domain is never established")
	}
	if IsEstablished("google.com", time.Time{}, now) {
		t.Error("unknown registration date is never established")
	}
	if IsEstablished("boutique-fixture.fr", old, now) {
		t.Error("an old but obscure domain is not established")
	}
}
