// Package config reads the server configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// Config holds every runtime setting. The only secrets in it are the model
// provider keys, which are redacted when a Config or an LLMRole is logged.
type Config struct {
	// ListenAddr is the address the HTTP server binds to.
	ListenAddr string
	// CheckDeadline bounds one whole shop analysis.
	CheckDeadline time.Duration
	// DenyIPs are extra addresses the fetcher must never contact, typically
	// this server's own public addresses (plan 5.2).
	DenyIPs []netip.Prefix
	// IPv4Only makes the fetcher ignore IPv6. Set by the executor.
	IPv4Only bool
	// DBPath is the SQLite file holding tokens and the cache. The server
	// refuses to start without it; "vigie check" runs without.
	DBPath string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed.
	TrustedProxies []netip.Prefix
	// Web serves the page where a person pastes a shop's address. The page
	// is public; a check still needs a personal token.
	Web bool
	// History lets a check ask the Wayback Machine and the Certificate
	// Transparency logs when a domain was first seen.
	History bool
	// LearnNetworks remembers digests of the fingerprints of the shops
	// found at high risk, so that the next shop of the same operator is
	// recognised (plan 3.6).
	LearnNetworks bool
	// NetworksFile replaces the bundled (empty) known-network list.
	NetworksFile string
	// SMTPProbe enables the SMTP dialogue of signal S7. It needs outbound
	// port 25 and a sending identity, so it is off by default.
	SMTPProbe bool
	// SMTPHello is the EHLO name; it should match this server's reverse DNS.
	SMTPHello string
	// SMTPMailFrom is the envelope sender of the probe.
	SMTPMailFrom string
	// Decide and Extract are the two roles of the optional model layer.
	Decide, Extract LLMRole
	// DecideThreshold is the minimum probability for a Decide answer to count.
	DecideThreshold float64
	// LLMTimeout bounds the model calls of one check.
	LLMTimeout time.Duration
	// LLMMaxCallsPerDay is the hard daily cap across both roles.
	LLMMaxCallsPerDay int
	// LLMBackground returns the rule-based result at once and lets the
	// models update the cached report afterwards.
	LLMBackground bool
	// LLMSummary lets the Extract model write a short notice of the findings.
	LLMSummary bool
}

// Model providers. A provider is a wire protocol, not a vendor.
const (
	ProviderNone      = "none"
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
	ProviderSystemOne = "systemone"
)

// DefaultAnthropicModel is used when no model is set for "anthropic". The
// questions asked are narrow (yes/no, one name): the small model answers
// them at a fraction of the cost of a large one.
const DefaultAnthropicModel = "claude-haiku-5-5"

// LLMRole configures one role of the model layer.
type LLMRole struct {
	Provider string
	Model    string
	// BaseURL is the provider's address. It comes from the operator only.
	BaseURL string
	APIKey  string
}

// Enabled reports whether the role is on.
func (r LLMRole) Enabled() bool { return r.Provider != "" && r.Provider != ProviderNone }

// LogValue keeps the key out of logs.
func (r LLMRole) LogValue() slog.Value {
	return slog.GroupValue(slog.String("provider", r.Provider), slog.String("model", r.Model),
		slog.String("base_url", r.BaseURL), slog.Bool("key_set", r.APIKey != ""))
}

// String keeps the key out of formatted output.
func (r LLMRole) String() string {
	return fmt.Sprintf("{provider:%s model:%s base_url:%s key_set:%t}", r.Provider, r.Model, r.BaseURL, r.APIKey != "")
}

// GoString keeps the key out of %#v output.
func (r LLMRole) GoString() string { return r.String() }

// LogValue keeps both keys out of logs.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(slog.String("listen", c.ListenAddr), slog.Any("decide", c.Decide), slog.Any("extract", c.Extract))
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
	switch v := os.Getenv("VIGIE_LEARN_NETWORKS"); v {
	case "", "on":
		c.LearnNetworks = true
	case "off":
	default:
		return Config{}, fmt.Errorf("VIGIE_LEARN_NETWORKS: must be \"on\" or \"off\"")
	}
	switch v := os.Getenv("VIGIE_WEB"); v {
	case "", "on":
		c.Web = true
	case "off":
	default:
		return Config{}, fmt.Errorf("VIGIE_WEB: must be \"on\" or \"off\"")
	}
	switch v := os.Getenv("VIGIE_HISTORY"); v {
	case "", "on":
		c.History = true
	case "off":
	default:
		return Config{}, fmt.Errorf("VIGIE_HISTORY: must be \"on\" or \"off\"")
	}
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
	if c.Decide, err = roleFromEnv("DECIDE", ProviderSystemOne, ProviderAnthropic, ProviderOpenAI); err != nil {
		return Config{}, err
	}
	if c.Extract, err = roleFromEnv("EXTRACT", ProviderAnthropic, ProviderOpenAI); err != nil {
		return Config{}, err
	}
	c.DecideThreshold = 0.85
	if v := os.Getenv("VIGIE_DECIDE_THRESHOLD"); v != "" {
		// Below 0.5 a "yes" would count while the model leans towards "no".
		if c.DecideThreshold, err = strconv.ParseFloat(v, 64); err != nil || !(c.DecideThreshold >= 0.5 && c.DecideThreshold <= 1) {
			return Config{}, fmt.Errorf("VIGIE_DECIDE_THRESHOLD: must be a number between 0.5 and 1")
		}
	}
	switch v := os.Getenv("VIGIE_LLM_MODE"); v {
	case "", "sync":
	case "background":
		c.LLMBackground = true
	default:
		return Config{}, fmt.Errorf("VIGIE_LLM_MODE: must be \"sync\" or \"background\"")
	}
	switch v := os.Getenv("VIGIE_LLM_SUMMARY"); v {
	case "", "off":
	case "on":
		if !c.Extract.Enabled() {
			return Config{}, fmt.Errorf("VIGIE_LLM_SUMMARY=on needs VIGIE_EXTRACT_PROVIDER: only a generative model can write")
		}
		c.LLMSummary = true
	default:
		return Config{}, fmt.Errorf("VIGIE_LLM_SUMMARY: must be \"on\" or \"off\"")
	}
	// A slow local model in background mode may need minutes.
	timeout, err := intEnv("VIGIE_LLM_TIMEOUT", 20, 1, 600)
	if err != nil {
		return Config{}, err
	}
	c.LLMTimeout = time.Duration(timeout) * time.Second
	if c.LLMMaxCallsPerDay, err = intEnv("VIGIE_LLM_MAX_CALLS_PER_DAY", 200, 1, 100000); err != nil {
		return Config{}, err
	}
	return c, nil
}

func intEnv(key string, def, lo, hi int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s: must be an integer between %d and %d", key, lo, hi)
	}
	return n, nil
}

// roleFromEnv reads VIGIE_<role>_PROVIDER, _MODEL, _BASE_URL and _API_KEY.
// Errors never include the key.
func roleFromEnv(role string, allowed ...string) (LLMRole, error) {
	prefix := "VIGIE_" + role + "_"
	r := LLMRole{
		Provider: getenv(prefix+"PROVIDER", ProviderNone),
		Model:    strings.TrimSpace(os.Getenv(prefix + "MODEL")),
		BaseURL:  strings.TrimSpace(os.Getenv(prefix + "BASE_URL")),
		APIKey:   strings.TrimSpace(os.Getenv(prefix + "API_KEY")),
	}
	if r.Provider == ProviderNone {
		return LLMRole{Provider: ProviderNone}, nil
	}
	ok := false
	for _, a := range allowed {
		ok = ok || a == r.Provider
	}
	if !ok {
		return LLMRole{}, fmt.Errorf("%sPROVIDER: must be \"none\" or one of %s", prefix, strings.Join(allowed, ", "))
	}
	if r.Provider == ProviderAnthropic && r.Model == "" {
		r.Model = DefaultAnthropicModel
	}
	if !reModel.MatchString(r.Model) {
		return LLMRole{}, fmt.Errorf("%sMODEL: required for provider %q (letters, digits and ./:_~@-)", prefix, r.Provider)
	}
	if r.BaseURL == "" && r.Provider != ProviderAnthropic {
		return LLMRole{}, fmt.Errorf("%sBASE_URL: required for provider %q", prefix, r.Provider)
	}
	if r.BaseURL != "" {
		if err := checkBaseURL(r.BaseURL); err != nil {
			return LLMRole{}, fmt.Errorf("%sBASE_URL: %w", prefix, err)
		}
	}
	// A hosted provider without a key cannot work; a local server needs none.
	if r.APIKey == "" && strings.HasPrefix(r.BaseURL, "https://") || r.APIKey == "" && r.Provider == ProviderAnthropic {
		return LLMRole{}, fmt.Errorf("%sAPI_KEY: required for this provider", prefix)
	}
	if strings.ContainsAny(r.APIKey, " \t\r\n") {
		return LLMRole{}, fmt.Errorf("%sAPI_KEY: must not contain spaces", prefix)
	}
	return r, nil
}

var reModel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/~@-]{0,127}$|^~[A-Za-z0-9][A-Za-z0-9._:/~@-]{0,126}$`)

// checkBaseURL accepts https anywhere, and plain http only towards a host
// that is plainly local (loopback, a private address, or a single-label
// name such as a container name), so a key never crosses the Internet in
// clear text.
func checkBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("must be a plain URL such as https://host/path")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip, err := netip.ParseAddr(host); err == nil {
			if ip.IsLoopback() || ip.IsPrivate() {
				return nil
			}
		} else if host == "localhost" || !strings.Contains(host, ".") {
			return nil
		}
		return fmt.Errorf("http is only accepted for a local host; use https")
	}
	return fmt.Errorf("scheme must be https (or http for a local host)")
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
