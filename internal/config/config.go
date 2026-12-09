// Package config reads the server configuration from environment variables.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// Config holds every runtime setting. Secrets never live here in M0.
type Config struct {
	// ListenAddr is the address the HTTP server binds to.
	ListenAddr string
	// CheckDeadline bounds one whole shop analysis.
	CheckDeadline time.Duration
	// DenyIPs are extra addresses the fetcher must never contact, typically
	// this server's own public addresses (plan 5.2).
	DenyIPs []netip.Prefix
}

// FromEnv builds a Config from VIGIE_* variables, applying defaults and
// rejecting values that would make the server unsafe or unusable.
func FromEnv() (Config, error) {
	c := Config{
		ListenAddr:    getenv("VIGIE_LISTEN_ADDR", ":8080"),
		CheckDeadline: 15 * time.Second,
	}
	if _, _, err := net.SplitHostPort(c.ListenAddr); err != nil {
		return Config{}, fmt.Errorf("VIGIE_LISTEN_ADDR: %w", err)
	}
	if v := os.Getenv("VIGIE_CHECK_DEADLINE_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 60 {
			return Config{}, fmt.Errorf("VIGIE_CHECK_DEADLINE_SECONDS: must be an integer between 1 and 60")
		}
		c.CheckDeadline = time.Duration(n) * time.Second
	}
	deny, err := netguard.ParseDenyList(os.Getenv("VIGIE_DENY_IPS"))
	if err != nil {
		return Config{}, fmt.Errorf("VIGIE_DENY_IPS: %w", err)
	}
	c.DenyIPs = deny
	return c, nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
