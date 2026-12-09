// Command vigie serves the Vigie API and is also its admin CLI.
package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/server"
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
		fmt.Fprintf(os.Stderr, "unknown command %q\nusage: vigie [serve|check <url>|healthcheck|version]\n", cmd)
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

// newChecker builds the analysis pipeline from the configuration.
func newChecker(cfg config.Config) (*check.Checker, error) {
	rc, err := rdap.NewClient(data.RDAPBootstrap, registrantSalt)
	if err != nil {
		return nil, err
	}
	f := netguard.NewFetcher(netguard.Options{
		Policy:    netguard.Policy{Extra: cfg.DenyIPs},
		UserAgent: "Vigie/" + version + " (+https://github.com/mmornati/vigie)",
	})
	return check.NewChecker(f, rc, cfg.CheckDeadline), nil
}

// checkCmd analyses one shop from the command line and prints the report.
// It is the operator's way to test the pipeline without the HTTP API.
func checkCmd(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: vigie check <url>")
		return 2
	}
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid configuration:", err)
		return 2
	}
	c, err := newChecker(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	rep, err := c.Check(context.Background(), args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "refused:", err)
		return 1
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
	return 0
}
