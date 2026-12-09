// Package check runs one shop analysis end to end.
package check

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/products"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/signals"
	"github.com/mmornati/vigie/internal/site"
)

// Budgets of plan 2.2.
const (
	siteRequests = 15
	siteBytes    = 5 << 20
	rdapRequests = 2
	rdapBytes    = 1 << 20
)

// Session is the part of netguard.Session the pipeline needs.
type Session interface {
	Get(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)
	Restrict(domain string)
}

// Checker analyses shops.
type Checker struct {
	// NewSession starts a budgeted fetch session.
	NewSession func(maxRequests int, maxBytes int64) Session
	RDAP       *rdap.Client
	// Deadline bounds one whole analysis.
	Deadline time.Duration
	// Now is the clock; defaults to time.Now.
	Now func() time.Time
}

// NewChecker wires a Checker to a guarded fetcher.
func NewChecker(f *netguard.Fetcher, rc *rdap.Client, deadline time.Duration) *Checker {
	return &Checker{
		NewSession: func(n int, b int64) Session { return f.NewSession(n, b) },
		RDAP:       rc,
		Deadline:   deadline,
	}
}

// Report is the outcome of one analysis.
type Report struct {
	Domain    string           `json:"domain"`
	Reachable bool             `json:"reachable"`
	Platform  string           `json:"platform,omitempty"`
	Signals   []signals.Result `json:"signals"`
	CheckedAt time.Time        `json:"checked_at"`
}

// Check analyses the shop behind rawURL. It returns an error only when the
// input itself is refused; collection failures become "unknown" signals.
func (c *Checker) Check(ctx context.Context, rawURL string) (*Report, error) {
	target, err := netguard.ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	ctx, cancel := context.WithTimeout(ctx, c.Deadline)
	defer cancel()

	ev := signals.Evidence{Now: now().UTC(), Domain: target.Domain}

	// The first fetch may cross domains (ad links, shorteners); the analysed
	// domain is the one the redirects end on, and the session is then locked
	// to it.
	sess := c.NewSession(siteRequests, siteBytes)
	home, herr := sess.Get(ctx, target.URL.String(), "text/html")
	if herr != nil && errors.Is(herr, netguard.ErrBlocked) {
		return nil, herr
	}
	if herr == nil {
		if final, perr := netguard.ParseTarget(home.URL.String()); perr == nil {
			ev.Domain = final.Domain
		}
	}
	sess.Restrict(ev.Domain)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		info, rerr := c.RDAP.Lookup(ctx, c.NewSession(rdapRequests, rdapBytes).Get, ev.Domain)
		if rerr == nil {
			ev.RDAP = &info
		}
	}()
	if herr == nil && home.Status == 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap := site.Collect(ctx, sess.Get, ev.Domain, home)
			ev.Snapshot = snap
			ev.Legal = legal.Extract(snap.AllText(site.Legal, site.Terms, site.Contact))
			if st, perr := products.Collect(ctx, sess.Get, snap.BaseURL, snap.Platform); perr == nil {
				ev.Products = &st
			}
		}()
	}
	wg.Wait()

	rep := &Report{Domain: ev.Domain, Reachable: ev.Snapshot != nil, CheckedAt: ev.Now}
	if ev.Snapshot != nil {
		rep.Platform = ev.Snapshot.Platform
	}
	rep.Signals = []signals.Result{
		signals.DomainAge(ev),
		signals.DeceptiveLocality(ev),
		signals.Discounts(ev),
	}
	return rep, nil
}
