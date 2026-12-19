// Package check runs one shop analysis end to end.
package check

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/brands"
	"github.com/mmornati/vigie/internal/history"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/llm"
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
	// One request to each public archive, when the registry gives no usable
	// date. A domain with many certificates has a long list: what does not
	// fit is simply not read.
	historyRequests = 1
	historyBytes    = 1 << 20
)

// Cache stores finished reports by domain.
type Cache interface {
	GetReport(ctx context.Context, domain string, now time.Time) ([]byte, bool, error)
	PutReport(ctx context.Context, domain string, report []byte, now time.Time, ttl time.Duration) error
}

type refreshKey struct{}

// WithRefresh asks for the site to be read again even when a recent report
// is cached. The new report replaces the cached one.
func WithRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshKey{}, true)
}

// Refreshing reports whether ctx asks for the site to be read again.
func Refreshing(ctx context.Context) bool {
	fresh, _ := ctx.Value(refreshKey{}).(bool)
	return fresh
}

type articleKey struct{}

// Article is what a client says about the article a person is looking at:
// its title and the brand its page declares. Only the names of listed
// brands are kept from it; the text itself is not stored, cached or logged.
type Article struct {
	Name  string
	Brand string
}

// WithArticle attaches the article being looked at to a check. It can add
// one finding to the answer of this check; the cached report of the shop is
// never changed by it.
func WithArticle(ctx context.Context, a Article) context.Context {
	named := brands.Match(a.Brand + " " + a.Name)
	if len(named) == 0 {
		return ctx
	}
	return context.WithValue(ctx, articleKey{}, named)
}

// ArticleNamed reports whether ctx carries an article of a listed brand.
func ArticleNamed(ctx context.Context) bool {
	named, _ := ctx.Value(articleKey{}).([]string)
	return len(named) > 0
}

// Memory is what a server remembers of the shops it found at high risk:
// digests of their fingerprints, so that the next shop of the same operator
// is recognised. Hosts and fingerprints are digests, never readable values.
type Memory interface {
	Flagged(ctx context.Context, host string, fingerprints []string, now time.Time) (shops int, known bool, err error)
	Flag(ctx context.Context, host string, fingerprints []string, now time.Time, ttl time.Duration) error
	Unflag(ctx context.Context, host string) error
}

// memoryTTL is how long a shop found at high risk is remembered without
// being checked again.
const memoryTTL = 180 * 24 * time.Hour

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
	// Whois reads the registration date of the domains whose registry has
	// no RDAP service; nil leaves their age to the archives.
	Whois func(ctx context.Context, domain string) (rdap.Info, error)
	// Remote, when set, has another Vigie on a different network read a
	// site this one could not read. Its report is not trusted as it is:
	// see adopt.
	Remote func(ctx context.Context, rawURL string) (*Report, error)
	// Deadline bounds one whole analysis.
	Deadline time.Duration
	// Now is the clock; defaults to time.Now.
	Now func() time.Time
	// Mail checks the contact address; nil leaves S7 "unknown".
	Mail *mailcheck.Checker
	// MailProbes is true when Mail runs the SMTP dialogue.
	MailProbes bool
	// History asks the public archives when a domain was first seen, for
	// the domains whose registry gives no date or a recent one.
	History bool
	// Networks is the known-network list; nil or empty is allowed.
	Networks *networks.List
	// Cache is optional.
	Cache Cache
	// Memory is optional: without it S11 only knows the curated list.
	Memory Memory

	// Decider and Extractor are the optional model layer (plan 4); nil turns
	// a role off. They can only add reasons for suspicion.
	Decider   llm.Decider
	Extractor llm.Extractor
	// Summariser, when set, rewrites the findings as a short notice.
	Summariser llm.Summariser
	// Background returns the rule-based result at once and lets the model
	// layer update the cached report afterwards. It needs a Cache.
	Background bool
	bgOnce     sync.Once
	bgSlots    chan struct{}
	bg         sync.WaitGroup
	// Threshold is the minimum probability for a Decide answer to count.
	Threshold float64
	// ModelTimeout bounds the model calls of one check, on top of Deadline.
	ModelTimeout time.Duration
	// ModelBudget caps model calls per day; nil means no cap.
	ModelBudget *llm.Budget
	// OnModelError, when set, is told why a model call failed. The errors
	// carry a status or a fixed message: no page text and no key.
	OnModelError func(role string, err error)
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
	Domain string `json:"domain"`
	// Host is the analysed host without a leading "www.". Reports are cached
	// per host: a subdomain never inherits its parent's result.
	Host      string `json:"host"`
	Reachable bool   `json:"reachable"`
	// Unread says why the site could not be read, as one of the Unread*
	// codes; "" when it was read. It never holds anything the site sent.
	Unread string `json:"unread,omitempty"`
	// Remote is true when the site was read by a remote executor.
	Remote   bool            `json:"remote,omitempty"`
	Platform string          `json:"platform,omitempty"`
	Verdict  scoring.Verdict `json:"verdict"`
	Score    int             `json:"score"`
	// Coverage is the percentage of signal weight that could be evaluated.
	Coverage  int              `json:"coverage"`
	Signals   []signals.Result `json:"signals"`
	CheckedAt time.Time        `json:"checked_at"`
	// Established is true when the domain is old and widely visited, which
	// sets soft findings aside. Kept so that a report can be scored again.
	Established bool `json:"established,omitempty"`
	// Cached is true when the report was served from the cache.
	Cached bool `json:"cached"`
	// Model says what the optional model layer did; nil when it is off.
	Model *ModelInfo `json:"model,omitempty"`
	// Summary is a short notice written by a model from the findings above
	// (never from page text); nil when there is none.
	Summary *llm.Summary `json:"summary,omitempty"`
	// Fingerprints are what could tie the shop to others. They are for the
	// operator's `vigie fingerprint` only: never serialised, never cached.
	Fingerprints networks.Fingerprints `json:"-"`
}

// Why a site could not be read.
const (
	// UnreadRefused: the site answered that it does not serve this client
	// (401, 403, 429, 451), which is what a bot filter or a rate limit says.
	UnreadRefused = "refused"
	// UnreadMissing: the site answered that it has no such page (404, 410).
	UnreadMissing = "missing"
	// UnreadServerError: the site answered with an error of its own (5xx).
	UnreadServerError = "server_error"
	// UnreadTimeout: no answer in time.
	UnreadTimeout = "timeout"
	// UnreadNoConnection: no connection: unknown name, closed port, TLS.
	UnreadNoConnection = "no_connection"
	// UnreadNotAPage: an answer that is not a page that can be read.
	UnreadNotAPage = "not_a_page"
)

// unreadReason classifies the failure to read the home page.
func unreadReason(home *netguard.Response, err error) string {
	var timeout interface{ Timeout() bool }
	switch {
	case err != nil && (errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())):
		return UnreadTimeout
	case err != nil || home == nil:
		return UnreadNoConnection
	}
	switch s := home.Status; {
	case s == 401 || s == 403 || s == 429 || s == 451:
		return UnreadRefused
	case s == 404 || s == 410:
		return UnreadMissing
	case s >= 500:
		return UnreadServerError
	}
	return UnreadNotAPage
}

var (
	reRemoteCode     = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	reRemotePlatform = regexp.MustCompile(`^[a-z0-9_-]{0,24}$`)
	reRemoteParam    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)
)

// adopt copies into rep what a remote executor read, when the answer is
// about the same site and has the shape of a report. The executor is another
// machine: it is believed about what it found, never about what a report
// is. Ids, order and weights are this server's; states, codes and parameters
// are checked one by one; the verdict is computed here from the result.
func adopt(rep, remote *Report) bool {
	if remote == nil || !remote.Reachable || remote.Domain != rep.Domain ||
		len(remote.Signals) != len(rep.Signals) || !reRemotePlatform.MatchString(remote.Platform) {
		return false
	}
	out := make([]signals.Result, len(rep.Signals))
	for i, local := range rep.Signals {
		r := remote.Signals[i]
		// A code this server has no sentence for would be shown as written:
		// an executor does not get to write to the people who ask.
		if r.ID != local.ID || !reRemoteCode.MatchString(r.Code) || !i18n.Has(r.Code) || r.Penalty < 0 || r.Penalty > local.Weight {
			return false
		}
		switch r.State {
		case signals.Hit:
		case signals.Clear, signals.Unknown:
			if r.Penalty != 0 {
				return false
			}
		default:
			return false
		}
		params, ok := remoteParams(r.Params)
		if !ok {
			return false
		}
		out[i] = signals.Result{ID: local.ID, State: r.State, Penalty: r.Penalty, Code: r.Code, Params: params, Weight: local.Weight}
		// The age of the domain was read here, from the registry: a remote
		// answer does not replace it.
		if local.ID == "S1" && local.State != signals.Unknown {
			out[i] = local
		}
	}
	rep.Signals, rep.Platform = out, remote.Platform
	rep.Reachable, rep.Unread, rep.Remote = true, "", true
	return true
}

// remoteParams keeps numbers, booleans, short plain strings and short lists
// of those; anything else refuses the report.
func remoteParams(in map[string]any) (map[string]any, bool) {
	if len(in) == 0 {
		return nil, true
	}
	if len(in) > 8 {
		return nil, false
	}
	plain := func(v any) bool {
		switch x := v.(type) {
		case float64, bool, int:
			return true
		case string:
			// A short token (a country, a platform) or a brand this
			// server knows: nothing that reads as an address or a phrase.
			return reRemoteParam.MatchString(x) || brands.Listed(x)
		}
		return false
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if !reRemoteCode.MatchString(k) {
			return nil, false
		}
		if list, ok := v.([]any); ok {
			if len(list) > 8 {
				return nil, false
			}
			for _, e := range list {
				if !plain(e) {
					return nil, false
				}
			}
		} else if !plain(v) {
			return nil, false
		}
		out[k] = v
	}
	return out, true
}

// Outcomes of a model role for one check.
const (
	ModelOK      = "ok"
	ModelFailed  = "failed"
	ModelBudget  = "budget_exhausted"
	ModelSkipped = "not_needed"
	ModelBusy    = "busy"
)

// backgroundJobs bounds the model work running behind finished checks.
const backgroundJobs = 2

// ModelInfo reports the model layer's part in a check. It never contains
// model output.
type ModelInfo struct {
	Decide  string `json:"decide,omitempty"`
	Extract string `json:"extract,omitempty"`
	Summary string `json:"summary,omitempty"`
	// Pending is true while background model work has not finished: the
	// next check of the same site will include it.
	Pending bool `json:"pending,omitempty"`
	// Truncated is true when a page was cut before being sent.
	Truncated bool `json:"truncated,omitempty"`
}

// Check analyses the shop behind rawURL. It returns an error only when the
// input itself is refused; collection failures become "unknown" signals.
func (c *Checker) Check(ctx context.Context, rawURL string) (*Report, error) {
	rep, err := c.check(ctx, rawURL)
	named, _ := ctx.Value(articleKey{}).([]string)
	if err != nil || rep == nil || !rep.Reachable {
		return rep, err
	}
	results, changed := signals.WithArticle(rep.Signals, named)
	if !changed {
		return rep, nil
	}
	// A copy: the report may be the one a background model call completes.
	out := *rep
	out.Signals = results
	ev := scoring.Evaluate(out.Signals, out.Reachable, out.Established)
	out.Verdict, out.Score, out.Coverage = ev.Verdict, ev.Score, int(math.Round(ev.Coverage*100))
	// The notice a model wrote describes the report without this finding.
	out.Summary = nil
	return &out, nil
}

// check is Check without what the article being looked at adds.
func (c *Checker) check(ctx context.Context, rawURL string) (*Report, error) {
	target, err := netguard.ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, c.Deadline)
	defer cancel()

	ev := signals.Evidence{Now: now().UTC(), Domain: target.Domain, Networks: c.Networks}
	// The cache may answer before any fetch only for a bare site address: a
	// deeper URL can be a redirector (ad link, shortener) whose destination
	// is unknown until it has been followed.
	host := hostKey(target.Host)
	bare := (target.URL.Path == "" || target.URL.Path == "/") && target.URL.RawQuery == ""
	fresh := Refreshing(ctx)
	if bare && !fresh {
		if rep := c.cached(ctx, host, ev.Now); rep != nil {
			return rep, nil
		}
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
	if final := finalHost(home, host); final != host || !bare {
		host = final
		if rep := c.cached(ctx, host, ev.Now); rep != nil && !fresh {
			return rep, nil
		}
	}
	// A shop may refuse the page it was asked for (product pages are often
	// rate-limited or kept from automated clients) and still serve its home
	// page: the shop is what is assessed, so the check starts from there.
	if !bare && (herr != nil || home.Status != http.StatusOK) {
		root := &url.URL{Scheme: target.URL.Scheme, Host: target.URL.Host, Path: "/"}
		if herr == nil && home.URL != nil {
			root.Scheme, root.Host = home.URL.Scheme, home.URL.Host
		}
		if r, rerr := sess.Get(ctx, root.String(), "text/html"); rerr == nil && r.Status == http.StatusOK {
			home, herr = r, nil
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
		// No RDAP service for this TLD, or an answer without a date: the
		// registry's WHOIS service may still give one.
		if c.Whois != nil && (ev.RDAP == nil || ev.RDAP.Registered.IsZero()) {
			if w, werr := c.Whois(ctx, ev.Domain); werr == nil && !w.Registered.IsZero() {
				if ev.RDAP == nil {
					ev.RDAP = &rdap.Info{}
				}
				ev.RDAP.Registered = w.Registered
				if ev.RDAP.Registrar == "" {
					ev.RDAP.Registrar = w.Registrar
				}
			}
		}
		ev.History = c.history(ctx, ev.Domain, ev.RDAP, ev.Now)
	}()
	if herr == nil && home.Status == 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap := site.Collect(ctx, sess.Get, ev.Domain, home)
			ev.Snapshot = snap
			ev.Legal = legal.Extract(snap.AllText(site.Legal, site.Terms, site.Contact))
			// Contact details often sit in the home page footer only.
			ev.Legal.AddContacts(snap.Text(site.Home))
			// What the pages declare about their publisher in schema.org
			// markup fills what the patterns did not find.
			ev.Legal.AddStructured(snap.JSONLD)
			var inner sync.WaitGroup
			inner.Add(2)
			go func() {
				defer inner.Done()
				ev.Company = c.company(ctx, ev.Legal)
			}()
			go func() {
				defer inner.Done()
				ev.Mail = c.mail(ctx, ev.Domain, ev.Legal)
			}()
			if st, perr := products.Collect(ctx, sess.Get, snap.BaseURL, snap.Platform, products.Listing{Home: home.Body, Catalogue: snap.Catalogue}); perr == nil {
				ev.Products = &st
			}
			inner.Wait()
		}()
	}
	wg.Wait()

	rep := &Report{Domain: ev.Domain, Host: host, Reachable: ev.Snapshot != nil, CheckedAt: ev.Now}
	if !rep.Reachable {
		rep.Unread = unreadReason(home, herr)
	}
	var strong []string
	if ev.Snapshot != nil {
		rep.Platform = ev.Snapshot.Platform
		rep.Fingerprints = signals.Fingerprints(ev)
		held, claimed := rep.Fingerprints.Digests()
		strong = append(append(strong, held...), claimed...)
		if c.Memory != nil {
			// A memory that fails is a memory that knows nothing.
			shops, known, err := c.Memory.Flagged(ctx, digest(host), held, ev.Now)
			byNumber, _, err2 := c.Memory.Flagged(ctx, digest(host), claimed, ev.Now)
			if err == nil && err2 == nil {
				ev.Flagged = &signals.FlaggedEvidence{Known: known, Shops: shops, ByNumber: byNumber}
			}
		}
	}
	rep.Signals = signals.All(ev)
	// A site that does not answer this server may answer another network:
	// a shop that filters hosting providers, a route that fails from here.
	// A site that says it has no such page would say so anywhere.
	if c.Remote != nil && !rep.Reachable && rep.Unread != UnreadMissing && parent.Err() == nil {
		if remote, rerr := c.Remote(parent, rawURL); rerr == nil && adopt(rep, remote) {
			// The local deadline may have passed while this server waited
			// for its own attempt; the rest runs on the caller's context.
			ctx = parent
		}
	}
	// Only the site's main host can be "established": a subdomain of a famous
	// domain may be rented out or user-controlled.
	established := host == ev.Domain && ev.RDAP != nil && scoring.IsEstablished(ev.Domain, ev.RDAP.Registered, ev.Now)
	score := func(r *Report) {
		out := scoring.Evaluate(r.Signals, r.Reachable, established)
		r.Verdict, r.Score, r.Coverage = out.Verdict, out.Score, int(math.Round(out.Coverage*100))
	}
	rep.Established = established
	score(rep)
	// A caller that went away mid-check (a phone that closed the connection)
	// cancelled the fetches still running: the report describes part of the
	// site only. It is returned as it is and never cached, so the next check
	// reads the site again instead of being served this one.
	if errors.Is(ctx.Err(), context.Canceled) {
		return rep, nil
	}
	// The memory follows the rules alone: what a model adds afterwards
	// never decides which shops the next ones are compared with.
	c.remember(ctx, rep, strong)
	modelled := ev.Snapshot != nil && (c.Decider != nil || c.Extractor != nil || c.Summariser != nil)
	switch {
	case !modelled:
	case !c.Background:
		c.enrich(ctx, ev, rep, score)
	case c.Cache == nil:
		// Nowhere to put a late result.
		rep.Model = &ModelInfo{}
	case !c.reserveBackground():
		rep.Model = &ModelInfo{Decide: ModelBusy}
	default:
		// The person gets the rule-based result now; the model layer
		// updates the cached report for the next check of this site.
		// The pending report is stored first, so the late one always
		// replaces it and never the other way round.
		rep.Model = &ModelInfo{Pending: true}
		c.store(ctx, rep)
		later := *rep
		go func() {
			defer c.releaseBackground()
			c.enrich(context.WithoutCancel(ctx), ev, &later, score)
			c.store(context.WithoutCancel(ctx), &later)
		}()
		return rep, nil
	}
	c.store(ctx, rep)
	return rep, nil
}

func (c *Checker) reserveBackground() bool {
	c.bgOnce.Do(func() { c.bgSlots = make(chan struct{}, backgroundJobs) })
	select {
	case c.bgSlots <- struct{}{}:
		c.bg.Add(1)
		return true
	default:
		return false
	}
}

func (c *Checker) releaseBackground() {
	<-c.bgSlots
	c.bg.Done()
}

// Wait blocks until background model work has finished.
func (c *Checker) Wait() { c.bg.Wait() }

// enrich runs the model layer on a scored report: the Decide and Extract
// roles, which may add hits, then the optional summary of the final
// findings. It has its own deadline: the collection deadline may be nearly
// spent, and a slow shop must not silently disable the models.
func (c *Checker) enrich(ctx context.Context, ev signals.Evidence, rep *Report, score func(*Report)) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.ModelTimeout)
	defer cancel()
	rep.Model = &ModelInfo{}
	if c.Decider != nil || c.Extractor != nil {
		rep.Signals, rep.Model = c.model(ctx, ev, rep.Signals)
		score(rep)
	}
	c.summarise(ctx, rep)
}

// summarise asks for a short notice built from the findings. The model is
// given Vigie's own fixed sentences and the verdict, never page text.
func (c *Checker) summarise(ctx context.Context, rep *Report) {
	if c.Summariser == nil {
		return
	}
	var findings []string
	for _, s := range rep.Signals {
		if s.State == signals.Hit {
			findings = append(findings, i18n.Message("en", s.Code, s.Params))
		}
	}
	switch {
	case len(findings) == 0:
		rep.Model.Summary = ModelSkipped
	case !c.ModelBudget.Take():
		rep.Model.Summary = ModelBudget
	default:
		sum, err := c.Summariser.Summarise(ctx, i18n.Verdict("en", string(rep.Verdict)), findings)
		if err != nil {
			rep.Model.Summary = ModelFailed
			c.modelError("summary", err)
			return
		}
		rep.Model.Summary, rep.Summary = ModelOK, &sum
	}
}

// history asks the public archives about a domain, and only when their
// answer can change something: the registry gave no date (both archives are
// asked), or a date under a year old (the Wayback Machine alone can tell a
// name that was in use before).
func (c *Checker) history(ctx context.Context, domain string, reg *rdap.Info, now time.Time) *history.Info {
	if !c.History {
		return nil
	}
	dated := reg != nil && !reg.Registered.IsZero()
	if dated && now.Sub(reg.Registered) >= 365*24*time.Hour {
		return nil
	}
	newGet := func() history.Getter { return c.NewSession(historyRequests, historyBytes).Get }
	info, err := history.Lookup(ctx, newGet, domain, !dated)
	if err != nil {
		return nil
	}
	return &info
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
		vat, err := registry.CheckVAT(ctx, c.NewSession(registryRequests, registryBytes).Get, f.VAT[0])
		if err == nil {
			ev.VATValid, ev.VATName = &vat.Valid, vat.Name
		}
	}
	return ev
}

// publicMailboxes are large mailbox providers. Shops with no mail of their
// own use them, and they answer RCPT precisely, so probing them is useful.
var publicMailboxes = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "outlook.fr": true,
	"hotmail.com": true, "hotmail.fr": true, "live.com": true, "live.fr": true, "msn.com": true,
	"yahoo.com": true, "yahoo.fr": true, "icloud.com": true, "me.com": true, "proton.me": true,
	"protonmail.com": true, "gmx.com": true, "gmx.fr": true, "orange.fr": true, "wanadoo.fr": true,
	"free.fr": true, "sfr.fr": true, "laposte.net": true,
}

// mail checks the shop's contact address: the one on its own domain when
// there is one, else the first found. The SMTP dialogue is only
// opened towards the shop's own domain or a large public mailbox provider:
// a page must not be able to point Vigie's probe at an arbitrary third
// party's mail server. Other domains get the DNS check alone.
func (c *Checker) mail(ctx context.Context, shopDomain string, f legal.Facts) signals.MailEvidence {
	if c.Mail == nil || len(f.Emails) == 0 {
		return signals.MailEvidence{}
	}
	address := f.ContactEmail(shopDomain)
	domain := strings.ToLower(address[strings.LastIndexByte(address, '@')+1:])
	probe := c.MailProbes && (domain == shopDomain || strings.HasSuffix(domain, "."+shopDomain) || publicMailboxes[domain])
	checker := *c.Mail
	if !probe {
		checker.Dial = nil
	}
	return signals.MailEvidence{Checked: true, Probed: probe, Outcome: checker.Check(ctx, address)}
}

// hostKey is the cache key of a host: lower case, without a leading "www.".
func hostKey(host string) string {
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}

// finalHost is the host the first fetch ended on, or fallback when the
// fetch failed.
func finalHost(home *netguard.Response, fallback string) string {
	if home == nil || home.URL == nil {
		return fallback
	}
	if t, err := netguard.ParseTarget(home.URL.String()); err == nil {
		return hostKey(t.Host)
	}
	return fallback
}

// remember keeps the fingerprints of a shop found at high risk, and forgets
// a shop that no longer is. A shop that could not be read changes nothing.
func (c *Checker) remember(ctx context.Context, rep *Report, strong []string) {
	if c.Memory == nil || !rep.Reachable {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if rep.Verdict == scoring.Red && len(strong) > 0 {
		_ = c.Memory.Flag(ctx, digest(rep.Host), strong, rep.CheckedAt, memoryTTL)
		return
	}
	if rep.Verdict != scoring.Unknown {
		_ = c.Memory.Unflag(ctx, digest(rep.Host))
	}
}

func digest(s string) string {
	sum := sha256.Sum256([]byte("host:" + s))
	return hex.EncodeToString(sum[:])
}

func (c *Checker) cached(ctx context.Context, host string, now time.Time) *Report {
	if c.Cache == nil {
		return nil
	}
	raw, ok, err := c.Cache.GetReport(ctx, host, now)
	if err != nil || !ok {
		return nil
	}
	var rep Report
	if json.Unmarshal(raw, &rep) != nil || rep.Host != host {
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
	_ = c.Cache.PutReport(context.WithoutCancel(ctx), rep.Host, raw, rep.CheckedAt, ttl)
}

// Per-page byte budgets of the text given to a model. Their sum stays under
// llm.MaxDocumentBytes.
var (
	decideBudgets = map[string]int{
		string(site.Returns): 6000, string(site.Shipping): 5000, string(site.Terms): 7000,
		string(site.Legal): 5000, string(site.Home): 4000, string(site.About): 3000,
	}
	extractBudgets = map[string]int{
		string(site.Legal): 9000, string(site.Terms): 9000, string(site.Contact): 4000, string(site.About): 4000,
	}
)

func document(snap *site.Snapshot, budgets map[string]int, kinds ...site.Kind) llm.Document {
	sections := make([]llm.Section, 0, len(kinds))
	for _, k := range kinds {
		sections = append(sections, llm.Section{Name: string(k), Text: snap.Text(k)})
	}
	return llm.NewDocument(budgets, sections...)
}

// model runs the optional model layer and returns the signals it is allowed
// to change. Only public page text is sent: nothing about the person who
// asked, and not the address they shared. Any failure leaves the rule-based
// signals untouched.
func (c *Checker) model(ctx context.Context, ev signals.Evidence, base []signals.Result) ([]signals.Result, *ModelInfo) {
	info := &ModelInfo{}
	var (
		wg      sync.WaitGroup
		answers llm.Answers
		facts   llm.Facts
	)
	if c.Decider != nil {
		doc := document(ev.Snapshot, decideBudgets, site.Returns, site.Shipping, site.Terms, site.Legal, site.Home, site.About)
		info.Truncated = info.Truncated || doc.Truncated
		switch {
		case doc.Empty():
			info.Decide = ModelSkipped
		case !c.ModelBudget.Take():
			info.Decide = ModelBudget
		default:
			wg.Add(1)
			go func() {
				defer wg.Done()
				var err error
				if answers, err = c.Decider.Decide(ctx, doc, llm.Questions); err != nil {
					info.Decide, answers = ModelFailed, nil
					c.modelError("decide", err)
					return
				}
				info.Decide = ModelOK
			}()
		}
	}
	if c.Extractor != nil {
		doc := document(ev.Snapshot, extractBudgets, site.Legal, site.Terms, site.Contact, site.About)
		switch {
		// The patterns already found a name: nothing to ask.
		case ev.Legal.CompanyName != "" || doc.Empty():
			info.Extract = ModelSkipped
		case !c.ModelBudget.Take():
			info.Extract = ModelBudget
		default:
			info.Truncated = info.Truncated || doc.Truncated
			wg.Add(1)
			go func() {
				defer wg.Done()
				var err error
				if facts, err = c.Extractor.Extract(ctx, doc); err != nil {
					info.Extract, facts = ModelFailed, llm.Facts{}
					c.modelError("extract", err)
					return
				}
				info.Extract = ModelOK
			}()
		}
	}
	wg.Wait()

	// probable lists the signals that would rest on an answer given without
	// a quote (a decision model's).
	probable := map[string]bool{}
	yes := func(id string, signalIDs ...string) bool {
		if !answers.Is(id, llm.Yes, c.Threshold) {
			return false
		}
		if answers[id].Quote == "" {
			for _, s := range signalIDs {
				probable[s] = true
			}
		}
		return true
	}
	ev.Model = signals.ModelEvidence{
		ReturnAddressOnRequest: yes(llm.QReturnAddressOnRequest, "S8"),
		ReturnsToAsia:          yes(llm.QReturnsToAsia, "S8"),
		ShipsFromAsia:          yes(llm.QShipsFromAsia, "S9"),
		ClosingStory:           yes(llm.QClosingStory, "S10"),
	}
	// A country is only taken where the patterns found none, and only a
	// two-letter code from the fixed list.
	if a, ok := answers[llm.QEntityCountry]; ok && ev.Legal.Country == "" && len(a.Value) == 2 && a.Prob >= c.Threshold {
		ev.Legal.Country = a.Value
		if a.Quote == "" {
			probable["S2"], probable["S4"] = true, true
		}
	}
	if ev.Legal.CompanyName == "" {
		ev.Legal.CompanyName = facts.CompanyName
	}
	return signals.Merge(base, signals.All(ev), probable), info
}

func (c *Checker) modelError(role string, err error) {
	if c.OnModelError != nil {
		c.OnModelError(role, err)
	}
}
