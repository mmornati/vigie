// Package rdap reads domain registration data (RFC 9083) from the registry
// designated by the IANA bootstrap file.
package rdap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// ErrNoServer means the TLD has no RDAP service; the caller reports "unknown".
var ErrNoServer = errors.New("rdap: no server for this TLD")

// ErrNotFound means the registry does not know the domain.
var ErrNotFound = errors.New("rdap: domain not found")

// Getter is the guarded fetch function (netguard.Session.Get).
type Getter func(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)

// Info is the subset of registration data Vigie uses. It deliberately holds
// no e-mail address or phone number: personal data is reduced on parsing
// (plan 5.6).
type Info struct {
	// Registered is the registration date; zero when the registry gives none.
	Registered time.Time
	// Registrar is the sponsoring registrar's name.
	Registrar string
	// Registrant is nil when the registry redacts it.
	Registrant *Registrant
}

// Registrant describes the domain holder.
type Registrant struct {
	// Names are the organisation and formatted names as published. They are
	// used in memory for matching and are never stored or returned to clients.
	Names []string
	// Country is an ISO 3166-1 alpha-2 code, upper-case, or "".
	Country string
	// EmailHash is a salted SHA-256 of the contact e-mail, or "".
	EmailHash string
}

// Client looks domains up.
type Client struct {
	servers map[string]string // TLD -> base URL
	salt    string
}

// NewClient parses the IANA bootstrap document. salt keys the e-mail hashes.
func NewClient(bootstrap []byte, salt string) (*Client, error) {
	var doc struct {
		Services [][][]string `json:"services"`
	}
	if err := json.Unmarshal(bootstrap, &doc); err != nil {
		return nil, fmt.Errorf("rdap: bootstrap: %w", err)
	}
	c := &Client{servers: map[string]string{}, salt: salt}
	for _, svc := range doc.Services {
		if len(svc) != 2 {
			continue
		}
		base := pickHTTPS(svc[1])
		if base == "" {
			continue
		}
		for _, tld := range svc[0] {
			c.servers[strings.ToLower(tld)] = base
		}
	}
	if len(c.servers) == 0 {
		return nil, errors.New("rdap: bootstrap lists no service")
	}
	return c, nil
}

func pickHTTPS(urls []string) string {
	for _, u := range urls {
		if strings.HasPrefix(u, "https://") {
			return strings.TrimSuffix(u, "/") + "/"
		}
	}
	return ""
}

// server returns the base URL for the longest matching suffix of domain.
func (c *Client) server(domain string) string {
	labels := strings.Split(strings.ToLower(domain), ".")
	for i := 1; i < len(labels); i++ {
		if base, ok := c.servers[strings.Join(labels[i:], ".")]; ok {
			return base
		}
	}
	return ""
}

// Lookup queries the registry for domain (a registrable domain in ASCII form).
func (c *Client) Lookup(ctx context.Context, get Getter, domain string) (Info, error) {
	base := c.server(domain)
	if base == "" {
		return Info{}, ErrNoServer
	}
	resp, err := get(ctx, base+"domain/"+url.PathEscape(domain), "application/rdap+json", "application/json")
	if err != nil {
		return Info{}, fmt.Errorf("rdap: %w", err)
	}
	switch {
	case resp.Status == 404:
		return Info{}, ErrNotFound
	case resp.Status != 200:
		return Info{}, fmt.Errorf("rdap: status %d", resp.Status)
	}
	return c.parse(resp.Body)
}

type rdapEntity struct {
	Roles      []string          `json:"roles"`
	VCardArray []json.RawMessage `json:"vcardArray"`
}

func (c *Client) parse(body []byte) (Info, error) {
	var doc struct {
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
		Entities []rdapEntity `json:"entities"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Info{}, fmt.Errorf("rdap: response: %w", err)
	}
	var info Info
	for _, e := range doc.Events {
		if e.Action == "registration" {
			if t, err := time.Parse(time.RFC3339, e.Date); err == nil {
				info.Registered = t.UTC()
			}
		}
	}
	for _, e := range doc.Entities {
		card := parseVCard(e.VCardArray)
		switch {
		case hasRole(e.Roles, "registrant"):
			info.Registrant = c.registrant(card)
		case hasRole(e.Roles, "registrar"):
			info.Registrar = clip(card.fn, 120)
		}
	}
	return info, nil
}

func (c *Client) registrant(card vcard) *Registrant {
	r := &Registrant{Country: card.country}
	for _, n := range []string{card.org, card.fn} {
		n = strings.TrimSpace(n)
		if n != "" && !isRedacted(n) {
			r.Names = append(r.Names, clip(n, 120))
		}
	}
	if card.email != "" && !isRedacted(card.email) {
		sum := sha256.Sum256([]byte(c.salt + "\x00" + strings.ToLower(card.email)))
		r.EmailHash = hex.EncodeToString(sum[:])
	}
	if len(r.Names) == 0 && r.Country == "" && r.EmailHash == "" {
		return nil
	}
	return r
}

type vcard struct{ fn, org, email, country string }

// parseVCard reads a jCard (RFC 7095): ["vcard", [[name, params, type, value], ...]].
func parseVCard(arr []json.RawMessage) vcard {
	var v vcard
	if len(arr) != 2 {
		return v
	}
	var props [][]json.RawMessage
	if json.Unmarshal(arr[1], &props) != nil {
		return v
	}
	for _, p := range props {
		if len(p) < 4 {
			continue
		}
		var name string
		if json.Unmarshal(p[0], &name) != nil {
			continue
		}
		switch strings.ToLower(name) {
		case "fn":
			v.fn = firstString(p[3])
		case "org":
			v.org = firstString(p[3])
		case "email":
			v.email = firstString(p[3])
		case "adr":
			var params struct {
				CC string `json:"cc"`
			}
			_ = json.Unmarshal(p[1], &params)
			if len(params.CC) == 2 {
				v.country = strings.ToUpper(params.CC)
			}
		}
	}
	return v
}

// firstString returns raw as a string, or its first string element.
func firstString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		return list[0]
	}
	return ""
}

func hasRole(roles []string, want string) bool {
	for _, r := range roles {
		if strings.EqualFold(r, want) {
			return true
		}
	}
	return false
}

func isRedacted(s string) bool {
	l := strings.ToLower(s)
	for _, w := range []string{"redacted", "privacy", "private", "whoisguard", "data protected", "not disclosed", "withheld", "gdpr", "anonym", "proxy"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
