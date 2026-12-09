// Command vigie serves the Vigie API and is also its admin CLI.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/server"
	"github.com/mmornati/vigie/internal/signals"
	"github.com/mmornati/vigie/internal/store"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve()
	case "check":
		return checkCmd(args[1:])
	case "healthcheck":
		return healthcheck()
	case "version":
		fmt.Println(version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\nusage: vigie [serve|check [-json] [-lang fr|en] <url>|healthcheck|version]\n", cmd)
		return 2
	}
}

func serve() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.FromEnv()
	if err != nil {
		log.Error("invalid configuration", "error", err.Error())
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("starting", "version", version)
	if err := server.New(cfg, log).Run(ctx); err != nil {
		log.Error("server stopped", "error", err.Error())
		return 1
	}
	return 0
}

// healthcheck lets the container health check run without a shell or curl.
func healthcheck() int {
	cfg, err := config.FromEnv()
	if err != nil {
		return 1
	}
	_, port, _ := net.SplitHostPort(cfg.ListenAddr)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// registrantSalt keys the hashes of registrant e-mail addresses. It is a
// fixed, public value: the hashes only need to be comparable across
// instances, and they keep raw addresses out of storage and of the repo.
const registrantSalt = "vigie-registrant-v1"

// newChecker builds the analysis pipeline from the configuration. The
// returned function releases what it opened.
func newChecker(cfg config.Config) (*check.Checker, func(), error) {
	rc, err := rdap.NewClient(data.RDAPBootstrap, registrantSalt)
	if err != nil {
		return nil, nil, err
	}
	f := netguard.NewFetcher(netguard.Options{
		Policy:    netguard.Policy{Extra: cfg.DenyIPs},
		UserAgent: "Vigie/" + version + " (+https://github.com/mmornati/vigie)",
	})
	c := check.NewChecker(f, rc, cfg.CheckDeadline)

	list := data.Networks
	if cfg.NetworksFile != "" {
		if list, err = os.ReadFile(cfg.NetworksFile); err != nil {
			return nil, nil, fmt.Errorf("VIGIE_NETWORKS_FILE: %w", err)
		}
	}
	if c.Networks, err = networks.Parse(list); err != nil {
		return nil, nil, err
	}

	c.Mail = &mailcheck.Checker{DNS: net.DefaultResolver}
	if cfg.SMTPProbe {
		c.Mail.Dial, c.Mail.HelloName, c.Mail.MailFrom = f.DialGuarded, cfg.SMTPHello, cfg.SMTPMailFrom
		c.MailProbes = true
	}

	closeFn := func() {}
	if cfg.DBPath != "" {
		st, err := store.Open(cfg.DBPath)
		if err != nil {
			return nil, nil, err
		}
		c.Cache, closeFn = st, func() { _ = st.Close() }
	}
	return c, closeFn, nil
}

// checkCmd analyses one shop from the command line and prints the report.
// It is the operator's way to test the pipeline without the HTTP API.
func checkCmd(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the raw report as JSON")
	lang := fs.String("lang", "fr", "language of the text report: fr or en")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: vigie check [-json] [-lang fr|en] <url>")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		return 2
	}
	c, closeFn, err := newChecker(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer closeFn()
	rep, err := c.Check(context.Background(), fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "refused:", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return 0
	}
	printReport(os.Stdout, rep, i18n.Lang(*lang))
	return 0
}

// printReport writes the human-readable report: verdict, then what was
// found, then what could not be checked.
func printReport(w io.Writer, rep *check.Report, lang string) {
	fmt.Fprintf(w, "%s — %s (score %d/100, coverage %d %%)\n", rep.Domain, i18n.Verdict(lang, string(rep.Verdict)), rep.Score, rep.Coverage)
	for _, group := range []struct {
		state signals.State
		mark  string
	}{{signals.Hit, "!"}, {signals.Unknown, "?"}, {signals.Clear, "+"}} {
		for _, s := range rep.Signals {
			if s.State != group.state {
				continue
			}
			line := fmt.Sprintf("  %s %-3s %s", group.mark, s.ID, i18n.Message(lang, s.Code, s.Params))
			if s.Penalty > 0 {
				line += fmt.Sprintf(" (-%d)", s.Penalty)
			}
			fmt.Fprintln(w, line)
		}
	}
}
