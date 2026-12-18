// Package history asks two public archives when a domain was first seen: the
// Internet Archive's Wayback Machine and the Certificate Transparency logs
// (through crt.sh). Registries such as .de, .it or .es publish no
// registration date; a first sighting is the next best evidence of age.
//
// Only the domain name leaves the server, to two fixed hosts.
package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// Getter is the guarded fetch function (netguard.Session.Get).
type Getter func(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)

// Base URLs. They are constants, never user input.
const (
	waybackAPI = "https://web.archive.org/cdx/search/cdx"
	crtshAPI   = "https://crt.sh/"
)

// Info is what the archives know about a domain.
type Info struct {
	// Archived is the date of the oldest capture; zero when there is none.
	Archived time.Time
	// ArchiveAnswered is true when the archive answered, with or without a
	// capture.
	ArchiveAnswered bool
	// Certified is the start of validity of the oldest certificate seen;
	// zero when none was read.
	Certified time.Time
	// CertificatesAnswered is true when at least one certificate was read.
	CertificatesAnswered bool
}

// FirstSeen is the earliest date either archive gives, or zero.
func (i Info) FirstSeen() time.Time {
	switch {
	case i.Archived.IsZero():
		return i.Certified
	case i.Certified.IsZero() || i.Archived.Before(i.Certified):
		return i.Archived
	}
	return i.Certified
}

// Conclusive reports whether both archives answered: only then does a recent
// first sighting mean something. One archive alone may simply have missed
// the site.
func (i Info) Conclusive() bool { return i.ArchiveAnswered && i.CertificatesAnswered }

// ErrUnavailable means neither archive could be read.
var ErrUnavailable = errors.New("history: no archive answered")

// Lookup asks both archives about domain (a registrable domain in ASCII
// form). newGet returns a fresh budgeted getter for each host. With
// certificates false, only the Wayback Machine is asked.
func Lookup(ctx context.Context, newGet func() Getter, domain string, certificates bool) (Info, error) {
	var info Info
	type result struct {
		t  time.Time
		ok bool
	}
	wb, ct := make(chan result, 1), make(chan result, 1)
	go func() {
		t, ok := wayback(ctx, newGet(), domain)
		wb <- result{t, ok}
	}()
	if certificates {
		go func() {
			t, ok := crtsh(ctx, newGet(), domain)
			ct <- result{t, ok}
		}()
	} else {
		ct <- result{}
	}
	a, c := <-wb, <-ct
	info.Archived, info.ArchiveAnswered = a.t, a.ok
	info.Certified, info.CertificatesAnswered = c.t, c.ok
	if !a.ok && !c.ok {
		return info, ErrUnavailable
	}
	return info, nil
}

// wayback returns the date of the oldest capture of the domain's home page.
// The CDX server lists captures oldest first.
func wayback(ctx context.Context, get Getter, domain string) (time.Time, bool) {
	q := url.Values{"url": {domain}, "output": {"json"}, "limit": {"1"}, "fl": {"timestamp"}}
	resp, err := get(ctx, waybackAPI+"?"+q.Encode(), "application/json")
	if err != nil || resp.Status != 200 {
		return time.Time{}, false
	}
	var rows [][]string
	if json.Unmarshal(bytes.TrimSpace(resp.Body), &rows) != nil {
		// The server answers an empty body, not "[]", for no capture.
		return time.Time{}, len(bytes.TrimSpace(resp.Body)) == 0
	}
	// The first row is the header.
	if len(rows) < 2 || len(rows[1]) != 1 {
		return time.Time{}, true
	}
	t, err := time.Parse("20060102150405", rows[1][0])
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// crtsh returns the earliest "not before" among the certificates logged for
// the domain. The document is read entry by entry: a body cut by the size
// cap still yields the entries that arrived whole, and any of them is a
// valid proof that the domain existed then.
func crtsh(ctx context.Context, get Getter, domain string) (time.Time, bool) {
	q := url.Values{"q": {domain}, "output": {"json"}}
	resp, err := get(ctx, crtshAPI+"?"+q.Encode(), "application/json")
	if err != nil || resp.Status != 200 {
		return time.Time{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(resp.Body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return time.Time{}, false
	}
	var oldest time.Time
	for dec.More() {
		var entry struct {
			NotBefore string `json:"not_before"`
		}
		if dec.Decode(&entry) != nil {
			break
		}
		t, err := time.Parse("2006-01-02T15:04:05", entry.NotBefore)
		if err != nil {
			continue
		}
		if oldest.IsZero() || t.Before(oldest) {
			oldest = t.UTC()
		}
	}
	return oldest, !oldest.IsZero()
}
