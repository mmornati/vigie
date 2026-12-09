package netguard

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// maxURLLength bounds any URL accepted from a client or from a redirect.
const maxURLLength = 2048

// Target is a validated destination.
type Target struct {
	// URL is the canonical URL: http or https, ASCII lower-case host,
	// no credentials, no fragment, default port only.
	URL *url.URL
	// Host is the ASCII (punycode) hostname.
	Host string
	// Domain is the registrable domain (eTLD+1) of Host.
	Domain string
}

// ParseTarget validates a user-supplied URL or bare hostname.
// A missing scheme defaults to https.
func ParseTarget(raw string) (Target, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxURLLength {
		return Target{}, fmt.Errorf("%w: empty or oversized URL", ErrBlocked)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, fmt.Errorf("%w: unparsable URL", ErrBlocked)
	}
	return validateURL(u)
}

// validateURL applies every URL-level rule. It is used for the initial URL
// and again for each redirect hop.
func validateURL(u *url.URL) (Target, error) {
	if len(u.String()) > maxURLLength {
		return Target{}, fmt.Errorf("%w: oversized URL", ErrBlocked)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return Target{}, fmt.Errorf("%w: scheme %q", ErrBlocked, u.Scheme)
	}
	if u.User != nil {
		return Target{}, fmt.Errorf("%w: credentials in URL", ErrBlocked)
	}
	if u.Opaque != "" {
		return Target{}, fmt.Errorf("%w: opaque URL", ErrBlocked)
	}
	if port := u.Port(); port != "" && !defaultPort(scheme, port) {
		return Target{}, fmt.Errorf("%w: port %s", ErrBlocked, port)
	}
	host, domain, err := normalizeHost(u.Hostname())
	if err != nil {
		return Target{}, err
	}
	clean := &url.URL{Scheme: scheme, Host: host, Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	if clean.Path == "" {
		clean.Path = "/"
	}
	return Target{URL: clean, Host: host, Domain: domain}, nil
}

func defaultPort(scheme, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}

// normalizeHost returns the ASCII hostname and its registrable domain, or an
// error for anything that is not a public DNS name.
func normalizeHost(h string) (host, domain string, err error) {
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if h == "" || len(h) > 253 {
		return "", "", fmt.Errorf("%w: empty or oversized host", ErrBlocked)
	}
	// IP literals in any textual form are refused: shops have names.
	if _, perr := netip.ParseAddr(h); perr == nil || strings.ContainsAny(h, ":[]%") {
		return "", "", fmt.Errorf("%w: IP literal host", ErrBlocked)
	}
	ascii, ierr := idna.Lookup.ToASCII(h)
	if ierr != nil {
		return "", "", fmt.Errorf("%w: invalid host name", ErrBlocked)
	}
	labels := strings.Split(ascii, ".")
	if len(labels) < 2 {
		return "", "", fmt.Errorf("%w: single-label host", ErrBlocked)
	}
	// A numeric last label means a dotted, decimal, octal or hex IPv4 form
	// ("127.1", "0x7f.0.0.1", "2130706433."); no TLD is numeric.
	if last := labels[len(labels)-1]; isNumericLabel(last) {
		return "", "", fmt.Errorf("%w: numeric host", ErrBlocked)
	}
	// Special-use names (RFC 6761, 6762, 8375) never designate a public shop.
	if reservedTLD[labels[len(labels)-1]] {
		return "", "", fmt.Errorf("%w: special-use domain", ErrBlocked)
	}
	suffix, icann := publicsuffix.PublicSuffix(ascii)
	// Unknown TLDs ("local", "internal", "lan", "localhost") come back as a
	// single-label, non-ICANN suffix.
	if !icann && !strings.Contains(suffix, ".") {
		return "", "", fmt.Errorf("%w: not a public domain", ErrBlocked)
	}
	domain, derr := publicsuffix.EffectiveTLDPlusOne(ascii)
	if derr != nil {
		return "", "", fmt.Errorf("%w: no registrable domain", ErrBlocked)
	}
	return ascii, domain, nil
}

func isNumericLabel(l string) bool {
	if l == "" {
		return false
	}
	if strings.HasPrefix(l, "0x") {
		return true
	}
	for _, r := range l {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

var reservedTLD = map[string]bool{
	"arpa": true, "local": true, "localhost": true, "test": true, "invalid": true,
	"example": true, "onion": true, "internal": true, "lan": true, "home": true,
	"corp": true, "intranet": true, "alt": true,
}
