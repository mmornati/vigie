// Package check runs one shop analysis end to end.
package check

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/products"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/registry"
	"github.com/mmornati/vigie/internal/scoring"
	"github.com/mmornati/vigie/internal/signals"
	"github.com/mmornati/vigie/internal/site"
)

// Budgets of plan 2.2.
const (
	siteRequests = 15
	siteBytes    = 5 << 20
	rdapRequests = 2
	rdapBytes    = 1 << 20
	// One request to one public register per check.
	registryRequests = 1
	registryBytes    = 256 << 10
)

// Cache stores finished reports by domain.
type Cache interface {
	GetReport(ctx context.Context, domain string, now time.Time) ([]byte, bool, error)
	PutReport(ctx context.Context, domain string, report []byte, now time.Time, ttl time.Duration) error
}

// Cache lifetimes: a shop that could not be analysed is retried sooner.
const (
	cacheTTL        = 24 * time.Hour
	cacheTTLUnknown = 30 * time.Minute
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
	// Mail checks the contact address; nil leaves S7 "unknown".
	Mail *mailcheck.Checker
	// MailProbes is true when Mail runs the SMTP dialogue.
	MailProbes bool
	// Networks is the known-network list; nil or empty is allowed.
	Networks *networks.List
	// Cache is optional.
	Cache Cache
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
	Domain    string          `json:"domain"`
	Reachable bool            `json:"reachable"`
	Platform  string          `json:"platform,omitempty"`
	Verdict   scoring.Verdict `json:"verdict"`
	Score     int             `json:"score"`
	// Coverage is the percentage of signal weight that could be evaluated.
	Coverage  int              `json:"coverage"`
	Signals   []signals.Result `json:"signals"`
	CheckedAt time.Time        `json:"checked_at"`
	// Cached is true when the report was served from the cache.
	Cached bool `json:"cached"`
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

	ev := signals.Evidence{Now: now().UTC(), Domain: target.Domain, Networks: c.Networks}
	if rep := c.cached(ctx, target.Domain, ev.Now); rep != nil {
		return rep, nil
	}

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
	if ev.Domain != target.Domain {
		if rep := c.cached(ctx, ev.Domain, ev.Now); rep != nil {
			return rep, nil
		}
	}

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
			var inner sync.WaitGroup
			inner.Add(2)
			go func() {
				defer inner.Done()
				ev.Company = c.company(ctx, ev.Legal)
			}()
			go func() {
				defer inner.Done()
				ev.Mail = c.mail(ctx, ev.Legal)
			}()
			if st, perr := products.Collect(ctx, sess.Get, snap.BaseURL, snap.Platform); perr == nil {
				ev.Products = &st
			}
			inner.Wait()
		}()
	}
	wg.Wait()

	rep := &Report{Domain: ev.Domain, Reachable: ev.Snapshot != nil, CheckedAt: ev.Now}
	if ev.Snapshot != nil {
		rep.Platform = ev.Snapshot.Platform
	}
	rep.Signals = signals.All(ev)
	established := ev.RDAP != nil && scoring.IsEstablished(ev.Domain, ev.RDAP.Registered, ev.Now)
	out := scoring.Evaluate(rep.Signals, rep.Reachable, established)
	rep.Verdict, rep.Score, rep.Coverage = out.Verdict, out.Score, int(math.Round(out.Coverage*100))
	c.store(ctx, rep)
	return rep, nil
}

// company asks the public registers about the identifiers found on the site.
// Only the identifier itself leaves the server, to a fixed official host.
func (c *Checker) company(ctx context.Context, f legal.Facts) signals.CompanyEvidence {
	var ev signals.CompanyEvidence
	switch {
	case len(f.SIREN) > 0:
		co, err := registry.LookupSIREN(ctx, c.NewSession(registryRequests, registryBytes).Get, f.SIREN[0])
		if err == nil {
			ev.French = &co
		}
	case len(f.VAT) > 0:
		valid, err := registry.CheckVAT(ctx, c.NewSession(registryRequests, registryBytes).Get, f.VAT[0])
		if err == nil {
			ev.VATValid = &valid
		}
	}
	return ev
}

// mail checks the first contact address found.
func (c *Checker) mail(ctx context.Context, f legal.Facts) signals.MailEvidence {
	if c.Mail == nil || len(f.Emails) == 0 {
		return signals.MailEvidence{}
	}
	return signals.MailEvidence{Checked: true, Probed: c.MailProbes, Outcome: c.Mail.Check(ctx, f.Emails[0])}
}

func (c *Checker) cached(ctx context.Context, domain string, now time.Time) *Report {
	if c.Cache == nil {
		return nil
	}
	raw, ok, err := c.Cache.GetReport(ctx, domain, now)
	if err != nil || !ok {
		return nil
	}
	var rep Report
	if json.Unmarshal(raw, &rep) != nil || rep.Domain != domain {
		return nil
	}
	rep.Cached = true
	return &rep
}

func (c *Checker) store(ctx context.Context, rep *Report) {
	if c.Cache == nil {
		return
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return
	}
	ttl := cacheTTL
	if rep.Verdict == scoring.Unknown {
		ttl = cacheTTLUnknown
	}
	// A cache failure must not fail the check.
	_ = c.Cache.PutReport(context.WithoutCancel(ctx), rep.Domain, raw, rep.CheckedAt, ttl)
}
