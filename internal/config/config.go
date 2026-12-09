// Package config reads the server configuration from environment variables.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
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
	// DBPath is the SQLite file holding tokens and the cache. The server
	// refuses to start without it; "vigie check" runs without.
	DBPath string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed.
	TrustedProxies []netip.Prefix
	// NetworksFile replaces the bundled (empty) known-network list.
	NetworksFile string
	// SMTPProbe enables the SMTP dialogue of signal S7. It needs outbound
	// port 25 and a sending identity, so it is off by default.
	SMTPProbe bool
	// SMTPHello is the EHLO name; it should match this server's reverse DNS.
	SMTPHello string
	// SMTPMailFrom is the envelope sender of the probe.
	SMTPMailFrom string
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
	c.DBPath = os.Getenv("VIGIE_DB_PATH")
	if c.TrustedProxies, err = netguard.ParseDenyList(os.Getenv("VIGIE_TRUSTED_PROXIES")); err != nil {
		return Config{}, fmt.Errorf("VIGIE_TRUSTED_PROXIES: %w", err)
	}
	c.NetworksFile = os.Getenv("VIGIE_NETWORKS_FILE")
	switch v := os.Getenv("VIGIE_SMTP_PROBE"); v {
	case "", "off":
	case "on":
		c.SMTPProbe = true
		c.SMTPHello, c.SMTPMailFrom = os.Getenv("VIGIE_SMTP_HELO"), os.Getenv("VIGIE_SMTP_MAIL_FROM")
		if !reHostname.MatchString(c.SMTPHello) || !reMailbox.MatchString(c.SMTPMailFrom) {
			return Config{}, fmt.Errorf("VIGIE_SMTP_PROBE=on needs VIGIE_SMTP_HELO (a host name) and VIGIE_SMTP_MAIL_FROM (an address)")
		}
	default:
		return Config{}, fmt.Errorf("VIGIE_SMTP_PROBE: must be \"on\" or \"off\"")
	}
	return c, nil
}

// Deliberately strict: these values are sent verbatim in SMTP commands.
var (
	reHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)
	reMailbox  = regexp.MustCompile(`^[a-zA-Z0-9._+-]+@[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)
)

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
