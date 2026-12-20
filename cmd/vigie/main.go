// Command vigie serves the Vigie API and is also its admin CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/auth"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/executor"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/llm"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/server"
	"github.com/mmornati/vigie/internal/signals"
	"github.com/mmornati/vigie/internal/store"
	"github.com/mmornati/vigie/internal/whois"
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
	case "eval":
		return evalCmd(args[1:])
	case "record":
		return recordCmd(args[1:])
	case "fingerprint":
		return fingerprintCmd(args[1:])
	case "stats":
		return statsCmd(args[1:])
	case "token":
		return tokenCmd(args[1:])
	case "executor":
		return executorCmd()
	case "executors":
		return executorsCmd()
	case "healthcheck":
		return healthcheck()
	case "version":
		fmt.Println(version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\nusage: vigie [serve|executor|executors|check [-json] [-refresh] [-lang fr|en] <url>|eval [-llm]|record -out <dir> <url>|fingerprint <url>|stats [-days N]|token add|executor|list|revoke|healthcheck|version]\n", cmd)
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
	// Tokens live in the database: without it nobody could be authenticated,
	// so the server does not start at all.
	if cfg.DBPath == "" {
		log.Error("VIGIE_DB_PATH is required to serve")
		return 2
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Error("cannot open the database", "error", err.Error())
		return 1
	}
	defer st.Close()
	c, err := newChecker(cfg, st)
	if err != nil {
		log.Error("cannot build the checker", "error", err.Error())
		return 1
	}
	// Remote executors, if any were given a token, take the sites this
	// server cannot read. Without one the hub answers at once that nobody
	// is there.
	hub := executor.NewHub()
	c.Remote = hub.Do
	verifier := &auth.Verifier{Store: st}
	api := &server.API{Checker: c, Verifier: verifier, TrustedProxies: cfg.TrustedProxies, Counter: st, Executors: hub, ExecutorVerifier: verifier, ExecutorLog: st}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("starting", "version", version, "smtp_probe", cfg.SMTPProbe, "history", cfg.History, "learn_networks", cfg.LearnNetworks, "decide", cfg.Decide, "extract", cfg.Extract, "llm_background", cfg.LLMBackground, "llm_summary", cfg.LLMSummary, "deny_ips", len(cfg.DenyIPs))
	if len(cfg.DenyIPs) == 0 {
		log.Warn("VIGIE_DENY_IPS is empty: set it to this server's own public addresses")
	}
	err = server.New(cfg, log, api).Run(ctx)
	// Background model work is bounded by its own timeout; let it finish
	// before the database closes.
	c.Wait()
	if err != nil {
		log.Error("server stopped", "error", err.Error())
		return 1
	}
	return 0
}

// executorCmd runs a remote executor: it asks the central server named by
// VIGIE_CENTRAL_URL for sites to read, with the token in
// VIGIE_EXECUTOR_TOKEN, reads them with its own guarded fetcher and sends
// the reports back. It listens on no port, keeps no database and calls no
// model.
func executorCmd() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.FromEnv()
	if err != nil {
		log.Error("invalid configuration", "error", err.Error())
		return 2
	}
	// An executor sits inside somebody's network. Two things no list of
	// private ranges covers are closed here: the network's own public
	// address (its router, seen from inside) and the global IPv6 addresses
	// of its devices.
	if len(cfg.DenyIPs) == 0 {
		log.Error("VIGIE_DENY_IPS is empty: set it to this network's own public addresses, the executor does not start without it")
		return 2
	}
	cfg.IPv4Only = os.Getenv("VIGIE_EXECUTOR_IPV6") != "on"
	c, err := newChecker(cfg, nil)
	if err != nil {
		log.Error("cannot build the checker", "error", err.Error())
		return 1
	}
	// The keys of the models stay on the central server.
	c.Decider, c.Extractor, c.Summariser, c.Remote = nil, nil, nil, nil
	// Page text leaves this network only if its owner says so.
	excerpts := os.Getenv("VIGIE_EXECUTOR_EXCERPTS") == "on"
	c.KeepPages = excerpts
	client, err := executor.NewClient(os.Getenv("VIGIE_CENTRAL_URL"), strings.TrimSpace(os.Getenv("VIGIE_EXECUTOR_TOKEN")), c.Check, log)
	if err != nil {
		log.Error("invalid configuration", "error", err.Error())
		return 2
	}
	client.Version, client.Excerpts = version, excerpts
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("starting executor", "version", version, "smtp_probe", cfg.SMTPProbe, "deny_ips", len(cfg.DenyIPs), "ipv4_only", cfg.IPv4Only, "excerpts", excerpts)
	client.Run(ctx)
	return 0
}

// executorsCmd lists the remote executors of this server and their state,
// from what the server notes in its database: it works from another process
// (docker exec) while the server runs.
func executorsCmd() int {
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
	ctx := context.Background()
	tokens, err := st.ListTokens(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	states, err := st.Executors(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	printExecutors(os.Stdout, tokens, states, time.Now(), version)
	return 0
}

// connectedFor is how long after its last poll an executor counts as
// connected: a poll is held 25 seconds and noted at both ends.
const connectedFor = 60 * time.Second

func printExecutors(w io.Writer, tokens []auth.Record, states map[string]store.ExecutorState, now time.Time, version string) {
	n := 0
	for _, t := range tokens {
		if !t.IsExecutor() {
			continue
		}
		n++
		name := strings.TrimPrefix(t.Name, "executor:")
		e, known := states[t.ID]
		state := "never connected"
		switch {
		case t.Revoked:
			state = "revoked"
		case known && now.Sub(e.LastSeen) < connectedFor:
			state = "connected"
		case known:
			state = "silent for " + since(now.Sub(e.LastSeen))
		}
		line := fmt.Sprintf("%s  %-20s  %s", t.ID, name, state)
		if known {
			line += fmt.Sprintf("  sites read %d, failed %d", e.Done, e.Failed)
			if e.Version != "" {
				line += "  version " + e.Version
				// A build without a number (from the sources, as Coolify
				// does) cannot be compared: only two numbered versions
				// that differ are worth a warning.
				if e.Version != version && version != "dev" && e.Version != "dev" {
					line += " (this server runs " + version + ": reports may be discarded)"
				}
			}
		}
		fmt.Fprintln(w, line)
	}
	if n == 0 {
		fmt.Fprintln(w, "No executor. Create a token for one with: vigie token executor <name>")
	}
}

// since renders a duration in the largest unit that fits.
func since(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

// personalLink is the address that opens the web page of the server at
// public with token already in place; "" when public is empty.
func personalLink(public, token string) (string, error) {
	public = strings.TrimSpace(public)
	if public == "" {
		return "", nil
	}
	u, err := url.Parse(public)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("must look like https://vigie.example")
	}
	return "https://" + u.Host + "/#token=" + token, nil
}

// tokenCmd manages the per-person API tokens. It is the only way to create
// one: there is no HTTP endpoint for it.
func tokenCmd(args []string) int {
	const usage = "usage: vigie token add <name> | executor <name> | list | revoke <id>"
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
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
	ctx := context.Background()
	switch {
	case args[0] == "add" && len(args) == 2:
		plain, rec, err := auth.Generate(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if err := st.AddToken(ctx, rec); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "Token %s created for %q. It is shown once and cannot be recovered:\n", rec.ID, rec.Name)
		fmt.Println(plain)
		// With the server's public address, also the link that sets a
		// device up in one tap. The token sits after "#", the part of an
		// address that is never sent to a server.
		if link, lerr := personalLink(os.Getenv("VIGIE_PUBLIC_URL"), plain); lerr != nil {
			fmt.Fprintln(os.Stderr, "VIGIE_PUBLIC_URL:", lerr)
		} else if link != "" {
			fmt.Fprintf(os.Stderr, "Personal link for the web page (send it to that person only):\n%s\n", link)
		}
		return 0
	case args[0] == "executor" && len(args) == 2:
		plain, rec, err := auth.GenerateExecutor(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if err := st.AddToken(ctx, rec); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Fprintf(os.Stderr, "Executor token %s created for %q. It runs no check: it only lets that executor take work. Shown once:\n", rec.ID, args[1])
		fmt.Println(plain)
		return 0
	case args[0] == "list" && len(args) == 1:
		list, err := st.ListTokens(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, t := range list {
			state, used := "active", t.LastUsedDay
			if t.Revoked {
				state = "revoked"
			}
			if used == "" {
				used = "never"
			}
			fmt.Printf("%s  %-8s created %s  last used %-10s  %s\n", t.ID, state, t.Created.Format("2006-01-02"), used, t.Name)
		}
		return 0
	case args[0] == "revoke" && len(args) == 2:
		done, err := st.RevokeToken(ctx, args[1], time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if !done {
			fmt.Fprintln(os.Stderr, "no active token with that id")
			return 1
		}
		fmt.Println("revoked", args[1])
		return 0
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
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
// cache may be nil.
func newChecker(cfg config.Config, cache *store.Store) (*check.Checker, error) {
	rc, err := rdap.NewClient(data.RDAPBootstrap, registrantSalt)
	if err != nil {
		return nil, err
	}
	f := netguard.NewFetcher(netguard.Options{
		Policy:    netguard.Policy{Extra: cfg.DenyIPs, IPv4Only: cfg.IPv4Only},
		UserAgent: "Vigie/" + version + " (+https://github.com/mmornati/vigie)",
	})
	c := check.NewChecker(f, rc, cfg.CheckDeadline)
	c.History = cfg.History
	wc, err := whois.NewClient(data.Whois, f.DialGuarded)
	if err != nil {
		return nil, err
	}
	c.Whois = wc.Lookup

	list := data.Networks
	if cfg.NetworksFile != "" {
		if list, err = os.ReadFile(cfg.NetworksFile); err != nil {
			return nil, fmt.Errorf("VIGIE_NETWORKS_FILE: %w", err)
		}
	}
	if c.Networks, err = networks.Parse(list); err != nil {
		return nil, err
	}

	c.Mail = &mailcheck.Checker{DNS: net.DefaultResolver}
	if cfg.SMTPProbe {
		c.Mail.Dial, c.Mail.HelloName, c.Mail.MailFrom = f.DialGuarded, cfg.SMTPHello, cfg.SMTPMailFrom
		c.MailProbes = true
	}

	if cache != nil {
		c.Cache = cache
		if cfg.LearnNetworks {
			c.Memory = cache
		}
	}

	// The optional model layer. Its HTTP client is not the guarded fetcher:
	// the provider address is operator configuration.
	client := llm.NewHTTPClient(cfg.LLMTimeout)
	if c.Decider, err = decider(cfg.Decide, client); err != nil {
		return nil, err
	}
	if cfg.Extract.Enabled() {
		model, err := completer(cfg.Extract, client)
		if err != nil {
			return nil, err
		}
		gen := &llm.Generative{Model: model, Retries: 1}
		c.Extractor = gen
		if cfg.LLMSummary {
			c.Summariser = gen
		}
	}
	c.Threshold, c.ModelTimeout = cfg.DecideThreshold, cfg.LLMTimeout
	// Background mode only makes sense with a cache to update.
	c.Background = cfg.LLMBackground && cache != nil
	c.ModelBudget = &llm.Budget{Max: cfg.LLMMaxCallsPerDay}
	c.OnModelError = func(role string, err error) {
		slog.Warn("model call failed", "role", role, "error", err.Error())
	}
	return c, nil
}

func decider(r config.LLMRole, client *http.Client) (llm.Decider, error) {
	switch {
	case !r.Enabled():
		return nil, nil
	case r.Provider == config.ProviderSystemOne:
		return &llm.SystemOne{BaseURL: r.BaseURL, Model: r.Model, Key: r.APIKey, Client: client}, nil
	}
	model, err := completer(r, client)
	if err != nil {
		return nil, err
	}
	return &llm.Generative{Model: model, Retries: 1}, nil
}

func completer(r config.LLMRole, client *http.Client) (llm.Completer, error) {
	switch r.Provider {
	case config.ProviderAnthropic:
		return llm.NewAnthropic(r.BaseURL, r.Model, r.APIKey, client), nil
	case config.ProviderOpenAI:
		return &llm.OpenAI{BaseURL: r.BaseURL, Model: r.Model, Key: r.APIKey, Client: client}, nil
	}
	return nil, fmt.Errorf("provider %q cannot generate text", r.Provider)
}

// checkCmd analyses one shop from the command line and prints the report.
// It is the operator's way to test the pipeline without the HTTP API.
func checkCmd(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the raw report as JSON")
	lang := fs.String("lang", "fr", "language of the text report: fr or en")
	refresh := fs.Bool("refresh", false, "read the site again even when a recent result is cached")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: vigie check [-json] [-refresh] [-lang fr|en] <url>")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		return 2
	}
	var cache *store.Store
	if cfg.DBPath != "" {
		if cache, err = store.Open(cfg.DBPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer cache.Close()
	}
	c, err := newChecker(cfg, cache)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// A one-shot command has no "next check": wait for the models.
	c.Background = false
	ctx := context.Background()
	if *refresh {
		ctx = check.WithRefresh(ctx)
	}
	rep, err := c.Check(ctx, fs.Arg(0))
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
	if rep.Unread != "" {
		fmt.Fprintf(w, "  %s\n", i18n.Message(lang, "unread_"+rep.Unread, nil))
	}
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
	if rep.Summary != nil {
		text := rep.Summary.EN
		if lang == "fr" {
			text = rep.Summary.FR
		}
		fmt.Fprintln(w, "\n"+text)
	}
}
