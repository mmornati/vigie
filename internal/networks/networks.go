// Package networks matches a shop's fingerprints against a list of known
// shop networks (signal S11).
package networks

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Network is one list entry. See docs/NETWORKS.md.
type Network struct {
	ID                  string   `json:"id"`
	Source              string   `json:"source"`
	Companies           []string `json:"companies"`
	RegistrationNumbers []string `json:"registration_numbers"`
	RegistrantHashes    []string `json:"registrant_hashes"`
	EmailDomains        []string `json:"email_domains"`
	MyShopify           []string `json:"myshopify"`
	// Trackers are advertising account identifiers, as printed by
	// `vigie fingerprint`: "meta:1234567890", "tiktok:…", "googleads:AW-…".
	Trackers []string `json:"trackers,omitempty"`
}

// List is an indexed set of networks.
type List struct {
	index map[string]string // "kind:value" -> network id
	size  int
}

// Fingerprints are the values of one shop that can identify a network.
type Fingerprints struct {
	Company             string
	RegistrationNumbers []string
	RegistrantHash      string
	EmailDomains        []string
	MyShopify           string
	// Trackers are the advertising accounts the home page reports to.
	Trackers []string
}

// Entry is the shop's fingerprints as a list entry, ready to be completed
// with an id and a source and pasted into a networks file.
func (fp Fingerprints) Entry() Network {
	n := Network{
		ID: "", Source: "",
		Companies:           []string{},
		RegistrationNumbers: append([]string{}, fp.RegistrationNumbers...),
		RegistrantHashes:    []string{},
		EmailDomains:        append([]string{}, fp.EmailDomains...),
		MyShopify:           []string{},
		Trackers:            append([]string{}, fp.Trackers...),
	}
	if fp.Company != "" {
		n.Companies = append(n.Companies, fp.Company)
	}
	if fp.RegistrantHash != "" {
		n.RegistrantHashes = append(n.RegistrantHashes, fp.RegistrantHash)
	}
	if fp.MyShopify != "" {
		n.MyShopify = append(n.MyShopify, fp.MyShopify)
	}
	return n
}

// Digests returns what a server remembers of a shop it found at high risk:
// the SHA-256 of each "kind:value", so that a value is recognised again
// without being kept.
//
// held are the fingerprints a shop cannot simply borrow: the domain holder
// the registry reports, the Shopify store behind the domain, the advertising
// accounts its pages report to. claimed are the company numbers printed on
// its pages: fraudulent shops print the number of a real, unrelated company,
// so sharing one proves much less. A company name or an e-mail domain is
// shared too easily to be remembered at all.
func (fp Fingerprints) Digests() (held, claimed []string) {
	digests := func(pairs ...[]string) []string {
		seen := map[string]bool{}
		for _, p := range pairs {
			for _, v := range p[1:] {
				if v = normalize(v); v != "" {
					sum := sha256.Sum256([]byte(p[0] + ":" + v))
					seen[hex.EncodeToString(sum[:])] = true
				}
			}
		}
		out := make([]string, 0, len(seen))
		for h := range seen {
			out = append(out, h)
		}
		sort.Strings(out)
		return out
	}
	held = digests([]string{"registrant", fp.RegistrantHash}, []string{"myshopify", fp.MyShopify}, append([]string{"tracker"}, fp.Trackers...))
	claimed = digests(append([]string{"number"}, fp.RegistrationNumbers...))
	return held, claimed
}

// Parse loads a list document.
func Parse(doc []byte) (*List, error) {
	var raw struct {
		Version  int       `json:"version"`
		Networks []Network `json:"networks"`
	}
	if err := json.Unmarshal(doc, &raw); err != nil {
		return nil, fmt.Errorf("networks: %w", err)
	}
	if raw.Version != 1 {
		return nil, fmt.Errorf("networks: unsupported version %d", raw.Version)
	}
	l := &List{index: map[string]string{}, size: len(raw.Networks)}
	for _, n := range raw.Networks {
		if n.ID == "" {
			return nil, fmt.Errorf("networks: entry without id")
		}
		add := func(kind string, values []string) {
			for _, v := range values {
				if v = normalize(v); v != "" {
					l.index[kind+":"+v] = n.ID
				}
			}
		}
		add("company", n.Companies)
		add("number", n.RegistrationNumbers)
		add("registrant", n.RegistrantHashes)
		add("email", n.EmailDomains)
		add("myshopify", n.MyShopify)
		add("tracker", n.Trackers)
	}
	return l, nil
}

// Len is the number of networks in the list.
func (l *List) Len() int {
	if l == nil {
		return 0
	}
	return l.size
}

// Match returns the id of the first network sharing a fingerprint with the
// shop and the kind of fingerprint that matched, or "", "".
func (l *List) Match(fp Fingerprints) (id, kind string) {
	if l == nil || len(l.index) == 0 {
		return "", ""
	}
	try := func(k string, values ...string) bool {
		for _, v := range values {
			if v = normalize(v); v == "" {
				continue
			}
			if found, ok := l.index[k+":"+v]; ok {
				id, kind = found, k
				return true
			}
		}
		return false
	}
	_ = try("number", fp.RegistrationNumbers...) ||
		try("registrant", fp.RegistrantHash) ||
		try("myshopify", fp.MyShopify) ||
		try("tracker", fp.Trackers...) ||
		try("company", fp.Company) ||
		try("email", fp.EmailDomains...)
	return id, kind
}

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
