package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/store"
)

// statsCmd prints how much the server was used: answers given, by verdict.
// The database holds nothing else about use: no site and no person.
func statsCmd(args []string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	days := fs.Int("days", 30, "number of days to add up, today included")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *days < 1 || *days > 400 {
		fmt.Fprintln(os.Stderr, "usage: vigie stats [-days N]   (1 to 400)")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil || cfg.DBPath == "" {
		fmt.Fprintln(os.Stderr, "VIGIE_DB_PATH must point at the database")
		return 2
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer st.Close()
	now := time.Now().UTC()
	totals, remembered, err := st.Counts(context.Background(), now.AddDate(0, 0, -(*days-1)).Format("2006-01-02"), now)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	printStats(os.Stdout, *days, totals, remembered)
	return 0
}

func printStats(w io.Writer, days int, totals map[string]int, remembered int) {
	verdicts := []struct{ name, label string }{
		{"red", "high risk"}, {"orange", "caution"}, {"green", "no worrying signal"},
		{"established", "established site"}, {"unknown", "could not analyse"},
	}
	all := 0
	for _, v := range verdicts {
		all += totals["verdict."+v.name]
	}
	fmt.Fprintf(w, "Last %d days: %d answers", days, all)
	if all > 0 {
		fmt.Fprintf(w, ", %d of them from the cache", totals["cached"])
	}
	fmt.Fprintln(w, ".")
	for _, v := range verdicts {
		if n := totals["verdict."+v.name]; n > 0 {
			fmt.Fprintf(w, "  %-20s %d\n", v.label, n)
		}
	}
	if n := totals["remote"]; n > 0 {
		fmt.Fprintf(w, "  read by a remote executor: %d\n", n)
	}
	// Why sites could not be read: tells a server whose address shops
	// refuse from one whose network is at fault.
	for _, r := range []struct{ name, label string }{
		{"refused", "refused by the site"}, {"timeout", "no answer in time"}, {"no_connection", "no connection"},
		{"server_error", "error on the site"}, {"missing", "no home page"}, {"not_a_page", "not a page"},
	} {
		if n := totals["unread."+r.name]; n > 0 {
			fmt.Fprintf(w, "  not read, %-20s %d\n", r.label, n)
		}
	}
	fmt.Fprintf(w, "Shops remembered as found at high risk: %d.\n", remembered)
}
