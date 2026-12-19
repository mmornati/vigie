// Package whois reads the date a domain was created from its registry's
// WHOIS service (RFC 3912), for the top-level domains that have no RDAP
// service. It keeps the date and the registrar's name and nothing else: the
// rest of the answer, which may name the holder, is dropped on parsing.
package whois

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/rdap"
)

// ErrNoServer means the list has no WHOIS server for the TLD.
var ErrNoServer = errors.New("whois: no server for this TLD")

// ErrNoDate means the registry answered without a creation date: the domain
// is not registered, or the answer has a shape this package does not read.
var ErrNoDate = errors.New("whois: no creation date in the answer")

// Dialer opens a guarded TCP connection (netguard.Fetcher.DialGuarded).
type Dialer func(ctx context.Context, host string, port uint16) (net.Conn, error)

const (
	port     = 43
	maxBytes = 64 << 10
	timeout  = 6 * time.Second
)

// Client looks domains up.
type Client struct {
	servers map[string]string // TLD -> server
	dial    Dialer
	now     func() time.Time
}

// NewClient parses a list of "tld = server" lines; "#" starts a comment.
func NewClient(list string, dial Dialer) (*Client, error) {
	c := &Client{servers: map[string]string{}, dial: dial, now: time.Now}
	for n, line := range strings.Split(list, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		tld, server, ok := strings.Cut(line, "=")
		tld, server = strings.ToLower(strings.TrimSpace(tld)), strings.ToLower(strings.TrimSpace(server))
		if !ok || !reLabel.MatchString(tld) || !reHost.MatchString(server) {
			return nil, fmt.Errorf("whois: list line %d is not \"tld = server\"", n+1)
		}
		c.servers[tld] = server
	}
	return c, nil
}

var (
	reLabel = regexp.MustCompile(`^[a-z0-9-]{2,63}$`)
	reHost  = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	// reDomain is what may be written on the wire: a query is one line, so
	// nothing that could add a second one or an option is let through.
	reDomain = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
)

// Covers reports whether the list has a server for domain's TLD.
func (c *Client) Covers(domain string) bool {
	return c != nil && c.servers[tld(domain)] != ""
}

func tld(domain string) string {
	return strings.ToLower(domain[strings.LastIndexByte(domain, '.')+1:])
}

// Lookup asks the registry about domain (a registrable domain in ASCII form).
func (c *Client) Lookup(ctx context.Context, domain string) (rdap.Info, error) {
	domain = strings.ToLower(domain)
	server := c.servers[tld(domain)]
	if server == "" || c.dial == nil {
		return rdap.Info{}, ErrNoServer
	}
	if !reDomain.MatchString(domain) {
		return rdap.Info{}, fmt.Errorf("whois: %q is not a domain name", domain)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := c.dial(ctx, server, port)
	if err != nil {
		return rdap.Info{}, fmt.Errorf("whois: %w", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := io.WriteString(conn, domain+"\r\n"); err != nil {
		return rdap.Info{}, fmt.Errorf("whois: %w", err)
	}
	// A registry that closes late still gave what it had: parse what came.
	body, _ := io.ReadAll(io.LimitReader(conn, maxBytes))
	info, ok := Parse(string(body), c.now())
	if !ok {
		return rdap.Info{}, ErrNoDate
	}
	return info, nil
}

// The labels registries give the creation date, lower-case. "registered" is
// last: some answers use it for a status line as well.
var dateLabels = []string{"creation date", "created", "created on", "registration time", "registered on", "registered"}

// Parse reads the creation date and the registrar's name from a WHOIS
// answer. now bounds the date: a registry cannot have created a domain later.
func Parse(body string, now time.Time) (rdap.Info, bool) {
	var info rdap.Info
	found := map[string]time.Time{}
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 0, 4096), maxBytes)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		label, value := split(line)
		if label == "" || value == "" {
			continue
		}
		if label == "registrar" && info.Registrar == "" {
			info.Registrar = clip(value, 120)
			continue
		}
		for _, l := range dateLabels {
			if label != l {
				continue
			}
			if _, seen := found[l]; seen {
				break
			}
			if t, ok := parseDate(value); ok && t.Year() >= 1985 && !t.After(now.Add(24*time.Hour)) {
				found[l] = t
			}
		}
	}
	for _, l := range dateLabels {
		if t, ok := found[l]; ok {
			info.Registered = t
			return info, true
		}
	}
	return rdap.Info{}, false
}

// reLead reads the answers that put the label before the value with no
// colon ("Registered on 26th February 2015 at 22:52").
var reLead = regexp.MustCompile(`(?i)^(registered on|created on)\s+(.+)$`)

// split cuts "Label: value" (or "Label<tab>value") and lower-cases the label.
func split(line string) (label, value string) {
	if m := reLead.FindStringSubmatch(line); m != nil {
		return strings.ToLower(m[1]), m[2]
	}
	if l, v, ok := strings.Cut(line, ":"); ok && len(l) <= 40 {
		return strings.ToLower(strings.TrimSpace(l)), strings.TrimSpace(v)
	}
	return "", ""
}

var (
	reOrdinal = regexp.MustCompile(`(\d)(st|nd|rd|th)\b`)
	reAt      = regexp.MustCompile(`(?i)\s+at\s.*$`)
	layouts   = []string{
		time.RFC3339Nano, "2006-01-02T15:04:05.9Z", "2006-01-02 15:04:05", "2006-01-02T15:04:05",
		"2006-01-02", "2006.01.02", "02-Jan-2006", "2 January 2006", "Mon Jan 2 2006", "02/01/2006",
	}
)

func parseDate(v string) (time.Time, bool) {
	v = reOrdinal.ReplaceAllString(v, "$1")
	v = strings.TrimSpace(reAt.ReplaceAllString(v, ""))
	for _, l := range layouts {
		if t, err := time.Parse(l, v); err == nil {
			return t.UTC(), true
		}
	}
	// A date followed by something else ("2003-03-17 12:20:05 CST").
	if f := strings.Fields(v); len(f) > 0 {
		if t, err := time.Parse("2006-01-02", f[0]); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
