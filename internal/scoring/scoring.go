// Package scoring turns signal results into a score, a coverage figure and a
// verdict (plan 3.7). It is plain deterministic code: no model takes part.
package scoring

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/signals"
)

// Verdict is the headline result.
type Verdict string

// Verdicts.
const (
	Green       Verdict = "green"
	Orange      Verdict = "orange"
	Red         Verdict = "red"
	Unknown     Verdict = "unknown"
	Established Verdict = "established"
)

// Outcome is the scored result.
type Outcome struct {
	Verdict Verdict
	// Score is 100 minus the penalties, floored at 0.
	Score int
	// Coverage is the share of signal weight that could be evaluated, 0..1.
	Coverage float64
}

// Thresholds.
const (
	// redUpTo is the highest score that is still red.
	redUpTo   = 40
	greenFrom = 70
	// minCoverage is the share of signal weight that must have been
	// evaluated for any verdict; greenCoverage is what green needs.
	minCoverage    = 0.5
	greenCoverage  = 0.6
	strongForRed   = 2
	establishedAge = 5 * 365 * 24 * time.Hour
)

// Evaluate applies the verdict rules in order; the first match wins.
func Evaluate(results []signals.Result, reachable, established bool) Outcome {
	score, total, known, strong := 100, 0, 0, 0
	for _, r := range results {
		total += r.Weight
		if r.State != signals.Unknown {
			known += r.Weight
		}
		if r.State == signals.Hit {
			score -= r.Penalty
			if isStrong(r) {
				strong++
			}
		}
	}
	out := Outcome{Score: max(score, 0)}
	if total > 0 {
		out.Coverage = float64(known) / float64(total)
	}
	switch {
	case strong >= strongForRed:
		// Hard evidence wins over reputation: an established domain does not
		// excuse a seller nobody can identify or reach.
		out.Verdict = Red
	case established:
		// Soft heuristics (discounts, return wording) misfire on large
		// retailers and are ignored for them.
		out.Verdict = Established
	case out.Score <= redUpTo:
		out.Verdict = Red
	case !reachable || out.Coverage < minCoverage:
		out.Verdict = Unknown
	case out.Score < greenFrom || strong > 0:
		// One hard finding (a domain a few weeks old, a company that has
		// ceased trading) is never green, whatever the total.
		out.Verdict = Orange
	case out.Coverage < greenCoverage:
		// Nothing wrong was found, in too little of what could be checked.
		out.Verdict = Unknown
	default:
		out.Verdict = Green
	}
	return out
}

// isStrong reports whether a hit is a hard finding: one of them rules out
// green, two make a shop red whatever the total.
func isStrong(r signals.Result) bool {
	switch r.ID {
	case "S1":
		return r.Penalty >= 20 // domain younger than six months
	case "S2":
		return r.Penalty >= 20 // claims a French origin, company abroad
	case "S3":
		return r.Penalty >= 20
	case "S7":
		return r.Penalty >= 30
	case "S11":
		return r.Penalty >= 25 // hard match only
	case "S13":
		return r.Penalty >= 25 // nobody named; an incomplete notice is not
	}
	return false
}

var (
	trancoOnce sync.Once
	tranco     []string
)

// InTopSites reports whether domain is in the bundled Tranco top 100 000.
func InTopSites(domain string) bool {
	trancoOnce.Do(func() {
		tranco = strings.Split(strings.TrimSpace(data.TrancoTop100k), "\n")
	})
	i := sort.SearchStrings(tranco, domain)
	return i < len(tranco) && tranco[i] == domain
}

// IsEstablished is the "established site" rule: a domain registered more
// than five years ago that is also among the most visited sites. Marketplace
// sellers are out of scope for such sites.
func IsEstablished(domain string, registered, now time.Time) bool {
	return !registered.IsZero() && now.Sub(registered) > establishedAge && InTopSites(domain)
}
