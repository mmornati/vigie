package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/eval"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/mailcheck"
)

// recordCmd checks one shop live and saves every answer it received as a
// fixture that "vigie eval -dir" replays offline. It is how a wrong verdict
// becomes a test case.
func recordCmd(args []string) int {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	out := fs.String("out", "", "directory to create for the fixture (required)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: vigie record -out <directory> <url>")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		return 2
	}
	// No cache, no model and no SMTP dialogue: a fixture replays what the
	// rules saw, and only DNS answers can be replayed for mail.
	cfg.Decide, cfg.Extract, cfg.LLMSummary, cfg.SMTPProbe = config.LLMRole{}, config.LLMRole{}, false, false
	c, err := newChecker(cfg, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	rec := eval.NewRecorder()
	live := c.NewSession
	c.NewSession = func(n int, b int64) check.Session { return rec.Session(live(n, b)) }
	c.Mail = &mailcheck.Checker{DNS: rec.DNS(net.DefaultResolver)}

	rep, err := c.Check(context.Background(), fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "refused:", err)
		return 1
	}
	if err := rec.Write(*out, fs.Arg(0), rep); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	printReport(os.Stdout, rep, i18n.Lang("en"))
	fmt.Fprintf(os.Stderr, "\nSaved to %s. Replay it with: vigie eval -dir %s\n"+
		"This is a real shop's pages and registration data. Keep it out of the repository:\n"+
		"rewrite it with invented names, numbers and addresses before committing anything.\n", *out, filepath.Dir(filepath.Clean(*out)))
	return 0
}
