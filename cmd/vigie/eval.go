package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/eval"
	"github.com/mmornati/vigie/internal/rdap"
)

// evalCmd replays the fixture set, offline. With -llm it replays it a second
// time through the configured models and shows what they changed. Fixture
// pages are the only thing sent to a provider.
func evalCmd(args []string) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	dir := fs.String("dir", "testdata/fixtures", "directory holding one sub-directory per fixture")
	withModels := fs.Bool("llm", false, "also run with the models configured in VIGIE_DECIDE_* / VIGIE_EXTRACT_*")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: vigie eval [-llm] [-dir testdata/fixtures]")
		return 2
	}
	fixtures, err := eval.Load(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	rc, err := rdap.NewClient(data.RDAPBootstrap, registrantSalt)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx := context.Background()
	rules := eval.Run(ctx, fixtures, rc, nil)
	failed := 0

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "FIXTURE\tEXPECTED\tRULES ONLY\tSCORE\tCOVERAGE\tUNKNOWN\t")
	for _, r := range rules {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t\n", r.Fixture.Name, r.Fixture.Expect, outcome(r), figures(r))
		if !r.OK() {
			failed++
		}
	}
	w.Flush()
	explain(rules)
	sum := eval.Summarise(rules)
	fmt.Printf("\n%d fixtures. Risky shops flagged (red or orange): %d/%d. Honest shops shown red: %d/%d. Known gaps: %d.\n",
		sum.Fixtures, sum.Flagged, sum.Risky, sum.HonestRed, sum.Honest, sum.Gaps)

	if *withModels {
		cfg, err := config.FromEnv()
		if err != nil {
			fmt.Fprintln(os.Stderr, "invalid configuration:", err)
			return 2
		}
		if !cfg.Decide.Enabled() && !cfg.Extract.Enabled() {
			fmt.Fprintln(os.Stderr, "no model configured: set VIGIE_DECIDE_PROVIDER or VIGIE_EXTRACT_PROVIDER")
			return 2
		}
		src, err := newChecker(cfg, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		models := eval.Run(ctx, fixtures, rc, func(c *check.Checker) {
			c.Decider, c.Extractor, c.Summariser = src.Decider, src.Extractor, src.Summariser
			c.Threshold, c.ModelTimeout, c.ModelBudget, c.OnModelError = src.Threshold, src.ModelTimeout, src.ModelBudget, src.OnModelError
		})
		fmt.Printf("\nWith models (decide: %s %s, extract: %s %s)\n", cfg.Decide.Provider, cfg.Decide.Model, cfg.Extract.Provider, cfg.Extract.Model)
		w = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "FIXTURE\tEXPECTED\tWITH MODELS\tSCORE\tCOVERAGE\tUNKNOWN\tTIME\tMODEL CALLS\tSIGNALS MOVED\t")
		for i, r := range models {
			var moved []string
			calls := "-"
			if r.Err == nil {
				for _, c := range eval.Changes(rules[i].Report, r.Report) {
					moved = append(moved, fmt.Sprintf("%s %s -> %s", c.ID, c.From, c.To))
				}
				if m := r.Report.Model; m != nil {
					calls = strings.TrimSpace(fmt.Sprintf("decide=%s extract=%s summary=%s", dash(m.Decide), dash(m.Extract), dash(m.Summary)))
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", r.Fixture.Name, r.Fixture.Expect, outcome(r), figures(r),
				r.Elapsed.Round(10*time.Millisecond), calls, strings.Join(moved, "; "))
			if !r.OK() {
				failed++
			}
		}
		w.Flush()
		for _, r := range models {
			if r.Err == nil && r.Report.Summary != nil {
				fmt.Printf("\n%s\n  fr: %s\n  en: %s\n", r.Fixture.Name, r.Report.Summary.FR, r.Report.Summary.EN)
			}
		}
	}
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "\n%d result(s) differ from what the fixtures expect\n", failed)
		return 1
	}
	return 0
}

func outcome(r eval.Result) string {
	if r.Err != nil {
		return "error"
	}
	switch r.Status() {
	case eval.Pass:
		return string(r.Report.Verdict)
	case eval.Gap:
		return string(r.Report.Verdict) + " (known gap)"
	case eval.Fixed:
		return string(r.Report.Verdict) + " (GAP CLOSED: remove known_gap)"
	}
	return string(r.Report.Verdict) + " (WRONG)"
}

// explain prints, under the table, what differs for each fixture that does
// not get what it expects.
func explain(results []eval.Result) {
	for _, r := range results {
		diff := r.Mismatches()
		if len(diff) == 0 {
			continue
		}
		fmt.Printf("\n%s (%s)\n", r.Fixture.Name, r.Status())
		if r.Fixture.KnownGap != "" {
			fmt.Printf("  gap: %s\n", r.Fixture.KnownGap)
		}
		for _, d := range diff {
			fmt.Printf("  %s\n", d)
		}
	}
}

func figures(r eval.Result) string {
	if r.Err != nil {
		return "-\t-\t-"
	}
	unknown := 0
	for _, s := range r.Report.Signals {
		if s.State == "unknown" {
			unknown++
		}
	}
	return fmt.Sprintf("%d\t%d %%\t%d", r.Report.Score, r.Report.Coverage, unknown)
}

func dash(s string) string {
	if s == "" {
		return "off"
	}
	return s
}
