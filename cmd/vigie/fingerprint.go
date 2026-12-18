package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/mmornati/vigie/internal/config"
)

// fingerprintCmd checks a shop and prints what could tie it to others, as
// an entry for a known-network list (docs/NETWORKS.md). It is a tool for
// the operator: nothing of it is served by the API, and it reads and writes
// no database.
func fingerprintCmd(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: vigie fingerprint <url>")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		return 2
	}
	c, err := newChecker(cfg, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Only the pages and the registry are needed.
	c.Decider, c.Extractor, c.Summariser = nil, nil, nil
	rep, err := c.Check(context.Background(), args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "refused:", err)
		return 1
	}
	if !rep.Reachable {
		fmt.Fprintln(os.Stderr, "the site could not be read")
		return 1
	}
	entry := rep.Fingerprints.Entry()
	entry.ID, entry.Source = "name-this-network", "https://where-the-network-is-described.example"
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(entry); err != nil {
		return 1
	}
	fmt.Fprintf(os.Stderr, "%s: verdict %s. Keep what identifies the operator, drop the rest (see docs/NETWORKS.md).\n", rep.Domain, rep.Verdict)
	return 0
}
