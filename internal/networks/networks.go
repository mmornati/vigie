// Package networks matches a shop's fingerprints against a list of known
// shop networks (signal S11).
package networks

import (
	"encoding/json"
	"fmt"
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
		try("company", fp.Company) ||
		try("email", fp.EmailDomains...)
	return id, kind
}

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
