package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/store"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/scoring"
	"github.com/mmornati/vigie/internal/signals"
)

// fakeWeb serves fixture files by URL and records what was requested.
type fakeWeb struct {
	mu     sync.Mutex
	routes map[string]route
	asked  []string
}

type route struct {
	file   string
	status int
	header http.Header
}

type fakeSession struct {
	web    *fakeWeb
	domain string
}

func (s *fakeSession) Restrict(d string) { s.domain = d }

func (s *fakeSession) Get(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
	s.web.mu.Lock()
	s.web.asked = append(s.web.asked, rawURL)
	s.web.mu.Unlock()
	tg, err := netguard.ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	if s.domain != "" && tg.Domain != s.domain {
		return nil, netguard.ErrOffDomain
	}
	r, ok := s.web.routes[rawURL]
	if !ok {
		return &netguard.Response{Status: 404, URL: tg.URL, Header: http.Header{}}, nil
	}
	var body []byte
	if r.file != "" {
		if body, err = os.ReadFile(r.file); err != nil {
			return nil, err
		}
	}
	h := r.header
	if h == nil {
		h = http.Header{}
	}
	u, _ := url.Parse(rawURL)
	return &netguard.Response{Status: r.status, URL: u, Header: h, Body: body}, nil
}

const fx = "../../testdata/fixtures/shell-nl/"

func shellNL() *fakeWeb {
	base := "https://boutique-fixture.fr"
	page := func(f string) route { return route{file: fx + f, status: 200} }
	return &fakeWeb{routes: map[string]route{
		base + "/":                                       {file: fx + "home.html", status: 200, header: http.Header{"Powered-By": {"Shopify"}}},
		base + "/pages/mentions-legales":                 page("mentions-legales.html"),
		base + "/pages/politique-de-retour":              page("politique-de-retour.html"),
		base + "/pages/politique-d-expedition":           page("politique-d-expedition.html"),
		base + "/pages/contact":                          page("contact.html"),
		base + "/pages/conditions-generales":             page("conditions-generales.html"),
		base + "/pages/about-us":                         page("about-us.html"),
		base + "/products.json?limit=100":                page("products.json"),
		"https://rdap.nic.fr/domain/boutique-fixture.fr": page("rdap.json"),
	}}
}

func newChecker(t *testing.T, web *fakeWeb) *Checker {
	t.Helper()
	rc, err := rdap.NewClient(data.RDAPBootstrap, "test")
	if err != nil {
		t.Fatal(err)
	}
	return &Checker{
		NewSession: func(int, int64) Session { return &fakeSession{web: web} },
		RDAP:       rc,
		Deadline:   5 * time.Second,
		Now:        func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	}
}

func byID(rep *Report) map[string]signals.Result {
	m := map[string]signals.Result{}
	for _, s := range rep.Signals {
		m[s.ID] = s
	}
	return m
}

// TestShellNLFixture is the M1 acceptance test: the origin-case pattern must
// raise S1, S2 and S5.
func TestShellNLFixture(t *testing.T) {
	web := shellNL()
	rep, err := newChecker(t, web).Check(context.Background(), "boutique-fixture.fr")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Domain != "boutique-fixture.fr" || !rep.Reachable || rep.Platform != "shopify" {
		t.Fatalf("report header: %+v", rep)
	}
	got := byID(rep)
	want := map[string]struct {
		code    string
		penalty int
	}{
		"S1": {"domain_age_lt_6m", 20},
		"S2": {"french_presentation_foreign_entity", 15},
		"S5": {"most_products_discounted", 20},
	}
	for id, w := range want {
		s := got[id]
		if s.State != signals.Hit || s.Code != w.code || s.Penalty != w.penalty {
			t.Errorf("%s: got %+v, want hit %s (%d)", id, s, w.code, w.penalty)
		}
	}
	if p := got["S2"].Params; p["country"] != "NL" || p["source"] != "legal_notice" {
		t.Errorf("S2 params: %v", p)
	}
	if p := got["S5"].Params; p["discounted_pct"] != 87 || p["median_pct"] != 50 || p["sampled"] != 30 {
		t.Errorf("S5 params: %v", p)
	}
	// No URL outside the shop and its registry was requested.
	for _, u := range web.asked {
		if !strings.HasPrefix(u, "https://boutique-fixture.fr/") && !strings.HasPrefix(u, "https://rdap.nic.fr/") {
			t.Errorf("unexpected request to %s", u)
		}
	}
}

func TestBlockedProductFeedGivesUnknownNotClear(t *testing.T) {
	web := shellNL()
	web.routes["https://boutique-fixture.fr/products.json?limit=100"] = route{status: 429}
	rep, err := newChecker(t, web).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(rep)["S5"]; s.State != signals.Unknown || s.Code != "no_product_data" {
		t.Errorf("S5 with a blocked feed: %+v", s)
	}
}

func TestUnreachableSiteGivesUnknowns(t *testing.T) {
	web := &fakeWeb{routes: map[string]route{}}
	rep, err := newChecker(t, web).Check(context.Background(), "https://nothing-here.com/")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Reachable {
		t.Error("site should be unreachable")
	}
	for _, s := range rep.Signals {
		if s.State != signals.Unknown || s.Penalty != 0 {
			t.Errorf("%s should be unknown when nothing can be fetched: %+v", s.ID, s)
		}
	}
}

func TestRefusedInput(t *testing.T) {
	c := newChecker(t, shellNL())
	for _, in := range []string{"http://127.0.0.1/", "http://169.254.169.254/latest/", "file:///etc/passwd", "http://localhost:8080/", ""} {
		if _, err := c.Check(context.Background(), in); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%q: expected ErrBlocked, got %v", in, err)
		}
	}
}

func TestRedirectorChangesAnalysedDomain(t *testing.T) {
	web := shellNL()
	c := newChecker(t, web)
	c.NewSession = func(int, int64) Session { return &redirectingSession{fakeSession{web: web}} }
	rep, err := c.Check(context.Background(), "https://short.example.com/abc")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Domain != "boutique-fixture.fr" {
		t.Errorf("Domain = %q, want the redirect's final domain", rep.Domain)
	}
}

// redirectingSession simulates an ad link that lands on the fixture shop.
type redirectingSession struct{ fakeSession }

func (s *redirectingSession) Get(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error) {
	if strings.HasPrefix(rawURL, "https://short.example.com/") {
		return s.fakeSession.Get(ctx, "https://boutique-fixture.fr/", accept...)
	}
	return s.fakeSession.Get(ctx, rawURL, accept...)
}

const hfx = "../../testdata/fixtures/honest-fr/"

func honestFR() *fakeWeb {
	base := "https://atelier-fixture.fr"
	page := func(f string) route { return route{file: hfx + f, status: 200} }
	return &fakeWeb{routes: map[string]route{
		base + "/":                                      page("home.html"),
		base + "/mentions-legales":                      page("mentions-legales.html"),
		base + "/conditions-generales-de-vente":         page("cgv.html"),
		base + "/livraison":                             page("livraison.html"),
		base + "/retours":                               page("retours.html"),
		base + "/contact":                               page("contact.html"),
		base + "/a-propos":                              page("a-propos.html"),
		"https://rdap.nic.fr/domain/atelier-fixture.fr": page("rdap.json"),
		"https://recherche-entreprises.api.gouv.fr/search?per_page=1&q=123456782": page("registre.json"),
	}}
}

// stubDNS answers MX lookups for the mail check.
type stubDNS map[string]bool

func (d stubDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if d[name] {
		return []*net.MX{{Host: "mx." + name + ".", Pref: 10}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (d stubDNS) LookupHost(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

// TestFixtureVerdicts is the M2 acceptance test: the shell-company pattern
// is red, the honest shop is green.
func TestFixtureVerdicts(t *testing.T) {
	dns := stubDNS{"atelier-fixture.fr": true, "boutique-fixture.fr": true}

	c := newChecker(t, shellNL())
	c.Mail = &mailcheck.Checker{DNS: dns}
	rep, err := c.Check(context.Background(), "boutique-fixture.fr")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != scoring.Red {
		t.Errorf("shell fixture: verdict %s, score %d, coverage %d\n%+v", rep.Verdict, rep.Score, rep.Coverage, rep.Signals)
	}

	web := honestFR()
	c = newChecker(t, web)
	c.Mail = &mailcheck.Checker{DNS: dns}
	rep, err = c.Check(context.Background(), "https://atelier-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != scoring.Green || rep.Score != 100 || rep.Coverage < 50 {
		t.Errorf("honest fixture: verdict %s, score %d, coverage %d", rep.Verdict, rep.Score, rep.Coverage)
	}
	got := byID(rep)
	for id, code := range map[string]string{"S1": "domain_age_ok", "S2": "entity_in_france", "S3": "company_verified",
		"S4": "registrant_matches", "S6": "phone_present", "S7": "email_domain_ok", "S8": "returns_policy_ok",
		"S9": "shipping_ok", "S10": "no_closing_story", "S13": "legal_entity_named"} {
		if got[id].State != signals.Clear || got[id].Code != code {
			t.Errorf("%s: got %s/%s, want clear/%s", id, got[id].State, got[id].Code, code)
		}
	}
	// Only the identifier went to the register; nothing else left for a third party.
	for _, u := range web.asked {
		ok := strings.HasPrefix(u, "https://atelier-fixture.fr/") || strings.HasPrefix(u, "https://rdap.nic.fr/") ||
			u == "https://recherche-entreprises.api.gouv.fr/search?per_page=1&q=123456782"
		if !ok {
			t.Errorf("unexpected request to %s", u)
		}
	}
}

func TestDeadMailDomainAndFailedRegisterLookups(t *testing.T) {
	web := honestFR()
	delete(web.routes, "https://recherche-entreprises.api.gouv.fr/search?per_page=1&q=123456782")
	c := newChecker(t, web)
	c.Mail = &mailcheck.Checker{DNS: stubDNS{}}
	rep, err := c.Check(context.Background(), "atelier-fixture.fr")
	if err != nil {
		t.Fatal(err)
	}
	got := byID(rep)
	if s := got["S7"]; s.State != signals.Hit || s.Code != "email_domain_no_mail" || s.Penalty != 30 {
		t.Errorf("S7: %+v", s)
	}
	// A register that does not answer is "unknown", never "not found".
	if s := got["S3"]; s.State != signals.Unknown || s.Code != "company_register_unavailable" {
		t.Errorf("S3: %+v", s)
	}
}

// memCache is an in-memory Cache.
type memCache struct {
	mu   sync.Mutex
	data map[string][]byte
	ttl  map[string]time.Duration
}

func (m *memCache) GetReport(_ context.Context, d string, _ time.Time) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[d]
	return b, ok, nil
}
func (m *memCache) PutReport(_ context.Context, d string, b []byte, _ time.Time, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[d], m.ttl[d] = b, ttl
	return nil
}

func TestCacheServesSecondCheckWithoutFetching(t *testing.T) {
	web := shellNL()
	c := newChecker(t, web)
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	first, err := c.Check(context.Background(), "boutique-fixture.fr")
	if err != nil || first.Cached {
		t.Fatalf("first: %+v %v", first, err)
	}
	n := len(web.asked)
	second, err := c.Check(context.Background(), "https://www.boutique-fixture.fr/")
	if err != nil || !second.Cached || second.Verdict != first.Verdict || second.Score != first.Score {
		t.Fatalf("second: %+v %v", second, err)
	}
	if len(web.asked) != n {
		t.Errorf("a cached check of the bare address made %d requests", len(web.asked)-n)
	}
	// A deeper URL may be a redirector: it is followed once, then the cache
	// answers for the host it ended on.
	third, err := c.Check(context.Background(), "https://boutique-fixture.fr/products/x?utm=1")
	if err != nil || !third.Cached {
		t.Fatalf("third: %+v %v", third, err)
	}
	if len(web.asked) != n+1 {
		t.Errorf("a deep URL made %d requests, want exactly 1", len(web.asked)-n)
	}
	if cache.ttl["boutique-fixture.fr"] != cacheTTL {
		t.Errorf("ttl = %v", cache.ttl["boutique-fixture.fr"])
	}
	// The cache key is the registrable domain only: no path, no query.
	for k := range cache.data {
		if strings.ContainsAny(k, "/?") {
			t.Errorf("cache key %q holds more than a domain", k)
		}
	}
	// Unreachable sites are cached briefly so they are retried.
	if _, err := c.Check(context.Background(), "https://nothing-here.com/"); err != nil {
		t.Fatal(err)
	}
	if cache.ttl["nothing-here.com"] != cacheTTLUnknown {
		t.Errorf("unknown ttl = %v", cache.ttl["nothing-here.com"])
	}
}

// cancelOnGet cancels the caller's context on the first fetch, as a client
// that closes its connection while the home page is being read.
type cancelOnGet struct {
	Session
	once   *sync.Once
	cancel context.CancelFunc
}

func (s cancelOnGet) Get(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error) {
	s.once.Do(s.cancel)
	return s.Session.Get(ctx, rawURL, accept...)
}

// TestAbandonedCheckIsNotCached: a check whose caller went away has read
// only part of the site. Caching it would serve that partial report to
// every later check of the shop.
func TestAbandonedCheckIsNotCached(t *testing.T) {
	web := shellNL()
	c := newChecker(t, web)
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inner, once := c.NewSession, &sync.Once{}
	c.NewSession = func(n int, b int64) Session {
		return cancelOnGet{Session: inner(n, b), once: once, cancel: cancel}
	}
	if _, err := c.Check(ctx, "boutique-fixture.fr"); err != nil {
		t.Fatal(err)
	}
	if len(cache.data) != 0 {
		t.Fatalf("an abandoned check was cached: %v", cache.ttl)
	}
	// The next caller gets a fresh analysis, and that one is cached.
	c.NewSession = inner
	rep, err := c.Check(context.Background(), "boutique-fixture.fr")
	if err != nil || rep.Cached {
		t.Fatalf("second: %+v %v", rep, err)
	}
	if _, ok := cache.data["boutique-fixture.fr"]; !ok {
		t.Error("a completed check was not cached")
	}
}

// TestCachedRedirectorDoesNotHideItsDestination: once a link shortener's own
// site is cached, a short link through it must still be followed and judged
// on where it lands.
func TestCachedRedirectorDoesNotHideItsDestination(t *testing.T) {
	web := shellNL()
	web.routes["https://short.example.com/"] = route{file: hfx + "home.html", status: 200}
	c := newChecker(t, web)
	c.NewSession = func(int, int64) Session { return &redirectingSession{fakeSession{web: web}} }
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	cache.data["short.example.com"] = []byte(`{"domain":"example.com","host":"short.example.com","verdict":"established","score":100}`)

	rep, err := c.Check(context.Background(), "https://short.example.com/abc")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Cached || rep.Domain != "boutique-fixture.fr" || rep.Verdict == scoring.Established {
		t.Fatalf("the short link was answered from the shortener's cache entry: %+v", rep)
	}
}

// TestSubdomainDoesNotInheritParentsResult: reports are cached per host.
func TestSubdomainDoesNotInheritParentsResult(t *testing.T) {
	c := newChecker(t, shellNL())
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	if _, err := c.Check(context.Background(), "boutique-fixture.fr"); err != nil {
		t.Fatal(err)
	}
	rep, err := c.Check(context.Background(), "https://promo.boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Cached || rep.Host != "promo.boutique-fixture.fr" {
		t.Fatalf("subdomain served from the parent's entry: %+v", rep)
	}
	if _, ok := cache.data["promo.boutique-fixture.fr"]; !ok {
		t.Error("subdomain result not stored under its own host")
	}
}

// TestProbeOnlyTowardsShopOrPublicMailboxes: a page naming a third party's
// address must not make Vigie open an SMTP dialogue with that party.
func TestProbeOnlyTowardsShopOrPublicMailboxes(t *testing.T) {
	var dialled []string
	c := newChecker(t, shellNL())
	c.MailProbes = true
	c.Mail = &mailcheck.Checker{
		DNS: stubDNS{"victim.example.org": true, "gmail.com": true, "boutique-fixture.fr": true},
		Dial: func(_ context.Context, host string, _ uint16) (net.Conn, error) {
			dialled = append(dialled, host)
			return nil, errors.New("test: no network")
		},
	}
	cases := map[string]bool{
		"ceo@victim.example.org":       false,
		"shop@gmail.com":               true,
		"info@boutique-fixture.fr":     true,
		"sav@mail.boutique-fixture.fr": false, // no MX in the stub: stops at DNS
	}
	for addr, wantDial := range cases {
		dialled = nil
		ev := c.mail(context.Background(), "boutique-fixture.fr", legalWith(addr))
		if (len(dialled) > 0) != wantDial {
			t.Errorf("%s: dialled=%v, want dial=%v", addr, dialled, wantDial)
		}
		if ev.Probed != (wantDial || strings.HasSuffix(addr, ".boutique-fixture.fr")) {
			t.Errorf("%s: Probed=%v", addr, ev.Probed)
		}
	}
}

func legalWith(email string) legal.Facts { return legal.Facts{Emails: []string{email}} }

// The public archives are asked only when their answer can change S1.
func TestArchivesAreAskedOnlyWhenTheyCanTell(t *testing.T) {
	archives := func(web *fakeWeb) (wayback, crtsh int) {
		for _, u := range web.asked {
			switch {
			case strings.HasPrefix(u, "https://web.archive.org/"):
				wayback++
			case strings.HasPrefix(u, "https://crt.sh/"):
				crtsh++
			}
		}
		return
	}
	// A young registration (the fixture's domain is four months old): only
	// the Wayback Machine can add something, a previous life.
	web := shellNL()
	c := newChecker(t, web)
	c.History = true
	if _, err := c.Check(context.Background(), "https://boutique-fixture.fr/"); err != nil {
		t.Fatal(err)
	}
	if w, ct := archives(web); w != 1 || ct != 0 {
		t.Errorf("young registration: wayback %d, crt.sh %d", w, ct)
	}
	// No registry date at all: both are asked.
	web = &fakeWeb{routes: map[string]route{}}
	c = newChecker(t, web)
	c.History = true
	if _, err := c.Check(context.Background(), "https://laden-fixture.de/"); err != nil {
		t.Fatal(err)
	}
	if w, ct := archives(web); w != 1 || ct != 1 {
		t.Errorf("no registry date: wayback %d, crt.sh %d", w, ct)
	}
	// Switched off: nobody is asked.
	web = &fakeWeb{routes: map[string]route{}}
	if _, err := newChecker(t, web).Check(context.Background(), "https://laden-fixture.de/"); err != nil {
		t.Fatal(err)
	}
	if w, ct := archives(web); w+ct != 0 {
		t.Errorf("history off: wayback %d, crt.sh %d", w, ct)
	}
}

// siblingOf serves the same shop under another domain.
func siblingOf(web *fakeWeb, from, to string) *fakeWeb {
	out := &fakeWeb{routes: map[string]route{}}
	for u, r := range web.routes {
		if strings.HasPrefix(u, "https://"+from+"/") {
			out.routes["https://"+to+strings.TrimPrefix(u, "https://"+from)] = r
		}
	}
	return out
}

// A server remembers the shops it found at high risk and recognises the
// next shop of the same operator, without any curated list.
func TestShopsOfAFlaggedOperatorAreRecognised(t *testing.T) {
	mem, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	ctx := context.Background()
	run := func(web *fakeWeb, target string) *Report {
		t.Helper()
		c := newChecker(t, web)
		c.Memory = mem
		rep, err := c.Check(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	// Nothing is remembered yet: S11 has nothing to compare with.
	rep := run(honestFR(), "https://atelier-fixture.fr/")
	if s := byID(rep)["S11"]; s.Code != "no_network_list" || s.Weight != 0 {
		t.Errorf("empty memory: %+v", s)
	}

	rep = run(shellNL(), "boutique-fixture.fr")
	if rep.Verdict != scoring.Red {
		t.Fatalf("shell fixture: %s", rep.Verdict)
	}
	if held, _ := rep.Fingerprints.Digests(); len(held) == 0 {
		t.Fatal("the shell fixture has no fingerprint of its own")
	}
	// Checked again, it does not recognise itself.
	if s := byID(run(shellNL(), "boutique-fixture.fr"))["S11"]; s.Code == "shares_with_flagged_shop" {
		t.Errorf("a shop is not its own network: %+v", s)
	}

	// The same operator under another name.
	rep = run(siblingOf(shellNL(), "boutique-fixture.fr", "autre-fixture.fr"), "autre-fixture.fr")
	s := byID(rep)["S11"]
	if s.State != signals.Hit || s.Code != "shares_with_flagged_shop" || s.Penalty != 15 || s.Params["shops"] != 1 {
		t.Errorf("sibling: %+v", s)
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "ingerprint") || strings.Contains(string(raw), "myshopify.com") {
		t.Errorf("fingerprints leave the server: %s", raw)
	}

	// An unrelated honest shop is compared and cleared, and stays green.
	rep = run(honestFR(), "https://atelier-fixture.fr/")
	if s := byID(rep)["S11"]; s.State != signals.Clear || s.Code != "no_known_network" {
		t.Errorf("honest shop: %+v", s)
	}

	// The database holds digests only.
	var dump strings.Builder
	for _, fp := range append(rep.Fingerprints.RegistrationNumbers, "boutique-fixture", "myshopify") {
		if n, known, _ := mem.Flagged(ctx, "x", []string{fp}, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)); n != 0 || !known {
			fmt.Fprintf(&dump, "%s matched as a readable value; ", fp)
		}
	}
	if dump.Len() > 0 {
		t.Error(dump.String())
	}
}

type recordingMemory struct {
	flagged, unflagged []string
	fail               bool
}

func (m *recordingMemory) Flagged(context.Context, string, []string, time.Time) (int, bool, error) {
	if m.fail {
		return 3, true, errors.New("database is locked")
	}
	return 0, false, nil
}
func (m *recordingMemory) Flag(_ context.Context, host string, _ []string, _ time.Time, ttl time.Duration) error {
	m.flagged = append(m.flagged, host)
	if ttl != memoryTTL {
		return errors.New("unexpected ttl")
	}
	return nil
}
func (m *recordingMemory) Unflag(_ context.Context, host string) error {
	m.unflagged = append(m.unflagged, host)
	return nil
}

func TestMemoryFollowsTheVerdictAndNeverBreaksACheck(t *testing.T) {
	mem := &recordingMemory{}
	c := newChecker(t, shellNL())
	c.Memory = mem
	if _, err := c.Check(context.Background(), "boutique-fixture.fr"); err != nil {
		t.Fatal(err)
	}
	if len(mem.flagged) != 1 || len(mem.unflagged) != 0 || strings.Contains(mem.flagged[0], "boutique") {
		t.Errorf("a red shop is remembered, by a digest: %+v", mem)
	}

	// A shop that is not at high risk is forgotten, if it ever was known.
	mem = &recordingMemory{}
	c = newChecker(t, honestFR())
	c.Memory = mem
	if _, err := c.Check(context.Background(), "https://atelier-fixture.fr/"); err != nil {
		t.Fatal(err)
	}
	if len(mem.flagged) != 0 || len(mem.unflagged) != 1 {
		t.Errorf("honest shop: %+v", mem)
	}

	// A site that cannot be read changes nothing.
	mem = &recordingMemory{}
	c = newChecker(t, &fakeWeb{routes: map[string]route{}})
	c.Memory = mem
	if _, err := c.Check(context.Background(), "https://gone-fixture.fr/"); err != nil {
		t.Fatal(err)
	}
	if len(mem.flagged)+len(mem.unflagged) != 0 {
		t.Errorf("unreachable site: %+v", mem)
	}

	// A failing memory is ignored, whatever it returned with its error.
	mem = &recordingMemory{fail: true}
	c = newChecker(t, honestFR())
	c.Memory = mem
	rep, err := c.Check(context.Background(), "https://atelier-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(rep)["S11"]; s.Code != "no_network_list" {
		t.Errorf("failing memory: %+v", s)
	}
}

// Fraudulent shops print the number of a real company. The honest shop that
// owns the number must not pay for it: it is told, and stays green.
func TestABorrowedCompanyNumberCostsItsOwnerLittle(t *testing.T) {
	mem, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	_, claimed := networks.Fingerprints{RegistrationNumbers: []string{"123456782"}}.Digests()
	if err := mem.Flag(context.Background(), "a-shop-found-red", claimed, now, time.Hour); err != nil {
		t.Fatal(err)
	}
	c := newChecker(t, honestFR())
	c.Memory = mem
	c.Mail = &mailcheck.Checker{DNS: stubDNS{"atelier-fixture.fr": true}}
	rep, err := c.Check(context.Background(), "https://atelier-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	s := byID(rep)["S11"]
	if s.State != signals.Hit || s.Code != "number_on_flagged_shop" || s.Penalty != 5 {
		t.Errorf("got %+v", s)
	}
	if rep.Verdict != scoring.Green || rep.Score != 95 {
		t.Errorf("the owner of the number: %s, %d", rep.Verdict, rep.Score)
	}
}

func TestRefreshReadsTheSiteAgainAndReplacesTheCache(t *testing.T) {
	web := shellNL()
	c := newChecker(t, web)
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	if _, err := c.Check(context.Background(), "boutique-fixture.fr"); err != nil {
		t.Fatal(err)
	}
	n := len(web.asked)
	c.Now = func() time.Time { return time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC) }
	again, err := c.Check(WithRefresh(context.Background()), "boutique-fixture.fr")
	if err != nil || again.Cached || len(web.asked) == n {
		t.Fatalf("a refresh must read the site: cached=%v, %d new requests, %v", again.Cached, len(web.asked)-n, err)
	}
	// The next ordinary check is served the new report.
	next, err := c.Check(context.Background(), "boutique-fixture.fr")
	if err != nil || !next.Cached || !next.CheckedAt.Equal(again.CheckedAt) {
		t.Errorf("next: cached=%v, checked at %v, want %v", next.Cached, next.CheckedAt, again.CheckedAt)
	}
}

// A product page that is refused must not hide a shop whose home page
// answers: the check starts again from the home page.
func TestRefusedProductPageFallsBackToTheHomePage(t *testing.T) {
	web := shellNL()
	web.routes["https://boutique-fixture.fr/products/sac"] = route{status: 429}
	want, err := newChecker(t, shellNL()).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"https://boutique-fixture.fr/products/sac", "https://boutique-fixture.fr/products/gone"} {
		rep, err := newChecker(t, web).Check(context.Background(), u)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Reachable || rep.Verdict != want.Verdict || rep.Score != want.Score || rep.Coverage != want.Coverage {
			t.Errorf("%s: reachable=%v %s %d (%d %%), want %s %d (%d %%)", u, rep.Reachable, rep.Verdict, rep.Score, rep.Coverage, want.Verdict, want.Score, want.Coverage)
		}
	}
}

// A Shopify shop whose standard policy addresses all answer "not found"
// publishes no legal notice and no returns policy: that is a finding. The
// same shop refusing those addresses stays unknown.
func TestPagesTheSiteSaysItDoesNotHave(t *testing.T) {
	bare := func() *fakeWeb {
		web := shellNL()
		home := web.routes["https://boutique-fixture.fr/"]
		rdap := web.routes["https://rdap.nic.fr/domain/boutique-fixture.fr"]
		home.file = "../../testdata/fixtures/home-page-only/home.html"
		return &fakeWeb{routes: map[string]route{
			"https://boutique-fixture.fr/":                   home,
			"https://rdap.nic.fr/domain/boutique-fixture.fr": rdap,
		}}
	}
	rep, err := newChecker(t, bare()).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	got := byID(rep)
	if s := got["S13"]; s.State != signals.Hit || s.Code != "no_legal_notice" {
		t.Errorf("S13 = %+v", s)
	}
	if s := got["S8"]; s.State != signals.Hit || s.Code != "returns_policy_absent" {
		t.Errorf("S8 = %+v", s)
	}

	blocked := bare()
	for _, p := range []string{"/policies/legal-notice", "/policies/terms-of-service", "/policies/refund-policy", "/policies/shipping-policy", "/pages/contact"} {
		blocked.routes["https://boutique-fixture.fr"+p] = route{status: 429}
	}
	rep, err = newChecker(t, blocked).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	got = byID(rep)
	if s := got["S13"]; s.State != signals.Unknown || s.Code != "site_pages_not_found" {
		t.Errorf("S13 on a shop that refuses its pages = %+v", s)
	}
	if s := got["S8"]; s.State != signals.Unknown {
		t.Errorf("S8 on a shop that refuses its pages = %+v", s)
	}
}

// The article a person is looking at can add the S15 finding to the answer
// of that check. The shop's cached report is not changed by it.
func TestArticleOfACounterfeitedBrandOnAnUnidentifiedShop(t *testing.T) {
	web := shellNL()
	c := newChecker(t, web)
	cache := &memCache{data: map[string][]byte{}, ttl: map[string]time.Duration{}}
	c.Cache = cache
	plain, err := c.Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(plain)["S15"]; s.State == signals.Hit {
		t.Fatalf("S15 without an article: %+v", s)
	}
	ctx := WithArticle(context.Background(), Article{Name: "Zadig & Voltaire - Sac sunny medium noir", Brand: "Ma boutique"})
	rep, err := c.Check(ctx, "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	s := byID(rep)["S15"]
	if s.State != signals.Hit || s.Code != "brand_article_unverified_seller" || !rep.Cached {
		t.Errorf("S15 with an article: %+v cached=%v", s, rep.Cached)
	}
	if rep.Score != max(plain.Score-20, 0) {
		t.Errorf("score %d, want %d less 20", rep.Score, plain.Score)
	}
	if raw := string(cache.data["boutique-fixture.fr"]); strings.Contains(raw, "brand_article") || strings.Contains(raw, "Zadig") {
		t.Error("the article reached the cache")
	}
	again, err := c.Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil || byID(again)["S15"].State == signals.Hit || again.Score != plain.Score {
		t.Errorf("the next check without an article: %+v %v", byID(again)["S15"], err)
	}
	// An article of no listed brand, and an honest shop, change nothing.
	other, _ := c.Check(WithArticle(context.Background(), Article{Name: "Sac en toile"}), "https://boutique-fixture.fr/")
	if byID(other)["S15"].State == signals.Hit {
		t.Error("an article of no listed brand was counted")
	}
	honest, err := newChecker(t, honestFR()).Check(ctx, "https://atelier-fixture.fr/")
	if err != nil || byID(honest)["S15"].State == signals.Hit {
		t.Errorf("an identified seller: %+v %v", byID(honest)["S15"], err)
	}
}

// A TLD without RDAP: the registration date comes from WHOIS, and a WHOIS
// that fails leaves the age unknown instead of failing the check.
func TestDomainAgeFromWhoisWhenTheRegistryHasNoRDAP(t *testing.T) {
	web := &fakeWeb{routes: map[string]route{"https://bijoux-fixture.co/": {file: fx + "home.html", status: 200}}}
	c := newChecker(t, web)
	var asked []string
	c.Whois = func(_ context.Context, domain string) (rdap.Info, error) {
		asked = append(asked, domain)
		return rdap.Info{Registered: time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC), Registrar: "Fixture Registrar"}, nil
	}
	rep, err := c.Check(context.Background(), "https://bijoux-fixture.co/")
	if err != nil {
		t.Fatal(err)
	}
	if s := byID(rep)["S1"]; s.State != signals.Hit || s.Code != "domain_age_lt_3m" {
		t.Errorf("S1 = %+v, want a hit for a domain two months old", s)
	}
	if len(asked) != 1 || asked[0] != "bijoux-fixture.co" {
		t.Errorf("WHOIS asked %v", asked)
	}

	c = newChecker(t, web)
	c.Whois = func(context.Context, string) (rdap.Info, error) { return rdap.Info{}, errors.New("closed") }
	if rep, err = c.Check(context.Background(), "https://bijoux-fixture.co/"); err != nil {
		t.Fatal(err)
	}
	if s := byID(rep)["S1"]; s.State != signals.Unknown {
		t.Errorf("S1 = %+v, want unknown when WHOIS fails", s)
	}

	// A registry with RDAP and a date is never asked twice.
	c = newChecker(t, shellNL())
	c.Whois = func(context.Context, string) (rdap.Info, error) {
		t.Error("WHOIS asked although RDAP gave a date")
		return rdap.Info{}, nil
	}
	if _, err = c.Check(context.Background(), "https://boutique-fixture.fr/"); err != nil {
		t.Fatal(err)
	}
}

func TestWhyASiteCouldNotBeRead(t *testing.T) {
	for status, want := range map[int]string{403: UnreadRefused, 429: UnreadRefused, 404: UnreadMissing, 503: UnreadServerError, 204: UnreadNotAPage} {
		web := &fakeWeb{routes: map[string]route{"https://closed-fixture.com/": {status: status}}}
		rep, err := newChecker(t, web).Check(context.Background(), "https://closed-fixture.com/")
		if err != nil {
			t.Fatal(err)
		}
		if rep.Reachable || rep.Unread != want {
			t.Errorf("status %d: reachable=%v unread=%q, want %q", status, rep.Reachable, rep.Unread, want)
		}
	}
	if got := unreadReason(nil, context.DeadlineExceeded); got != UnreadTimeout {
		t.Errorf("deadline: %q", got)
	}
	if got := unreadReason(nil, errors.New("no such host")); got != UnreadNoConnection {
		t.Errorf("failed connection: %q", got)
	}
	rep, err := newChecker(t, shellNL()).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil || rep.Unread != "" {
		t.Errorf("a site that was read: unread=%q err=%v", rep.Unread, err)
	}
}

// A site this server cannot read is handed to a remote executor; what comes
// back is believed about the site and about nothing else.
func TestRemoteExecutorReadsWhatThisServerCannot(t *testing.T) {
	refused := func() *fakeWeb {
		return &fakeWeb{routes: map[string]route{
			"https://boutique-fixture.fr/":                   {status: 403},
			"https://rdap.nic.fr/domain/boutique-fixture.fr": {file: fx + "rdap.json", status: 200},
		}}
	}
	// What an executor on another network reads: the same shop, reachable.
	far, err := newChecker(t, shellNL()).Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil || !far.Reachable {
		t.Fatal(err)
	}
	wire := func(mutate func(*Report)) func(context.Context, string, bool) ([]RemoteRead, error) {
		return func(context.Context, string, bool) ([]RemoteRead, error) {
			raw, _ := json.Marshal(far)
			var rep Report
			_ = json.Unmarshal(raw, &rep)
			if mutate != nil {
				mutate(&rep)
			}
			return []RemoteRead{{Report: &rep}}, nil
		}
	}

	c := newChecker(t, refused())
	c.Remote = wire(nil)
	rep, err := c.Check(context.Background(), "https://boutique-fixture.fr/")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Reachable || !rep.Remote || rep.Unread != "" || rep.Verdict != far.Verdict || rep.Score != far.Score || rep.Coverage != far.Coverage {
		t.Errorf("adopted report: %+v, want the verdict %s %d of the remote read", rep, far.Verdict, far.Score)
	}

	// Without an executor, or with one that fails, the local answer stands.
	c = newChecker(t, refused())
	c.Remote = func(context.Context, string, bool) ([]RemoteRead, error) { return nil, errors.New("none connected") }
	if rep, _ = c.Check(context.Background(), "https://boutique-fixture.fr/"); rep.Reachable || rep.Remote || rep.Unread != UnreadRefused {
		t.Errorf("failed executor: %+v", rep)
	}

	// A page the site says it does not have is not worth a second opinion.
	c = newChecker(t, &fakeWeb{routes: map[string]route{}})
	c.Remote = func(context.Context, string, bool) ([]RemoteRead, error) {
		t.Error("the executor was asked about a missing page")
		return nil, errors.New("x")
	}
	_, _ = c.Check(context.Background(), "https://boutique-fixture.fr/")

	// A site that was read here is never sent away.
	c = newChecker(t, shellNL())
	c.Remote = func(context.Context, string, bool) ([]RemoteRead, error) {
		t.Error("the executor was asked about a site read locally")
		return nil, errors.New("x")
	}
	_, _ = c.Check(context.Background(), "https://boutique-fixture.fr/")

	for name, mutate := range map[string]func(*Report){
		"another domain":    func(r *Report) { r.Domain = "evil-fixture.com" },
		"not read either":   func(r *Report) { r.Reachable = false },
		"a signal missing":  func(r *Report) { r.Signals = r.Signals[1:] },
		"signals reordered": func(r *Report) { r.Signals[0], r.Signals[1] = r.Signals[1], r.Signals[0] },
		"unknown state":     func(r *Report) { r.Signals[2].State = "safe" },
		"markup as a code":  func(r *Report) { r.Signals[2].Code = "<script>alert(1)</script>" },
		"penalty too large": func(r *Report) { r.Signals[2].State, r.Signals[2].Penalty = signals.Hit, 999 },
		"negative penalty":  func(r *Report) { r.Signals[2].Penalty = -50 },
		"penalty on clear":  func(r *Report) { r.Signals[5].State, r.Signals[5].Penalty = signals.Clear, 5 },
		"markup in a param": func(r *Report) { r.Signals[2].Params = map[string]any{"country": "<img src=x onerror=alert(1)>"} },
		"nested param":      func(r *Report) { r.Signals[2].Params = map[string]any{"x": map[string]any{"y": 1}} },
		"markup platform":   func(r *Report) { r.Platform = "<b>shopify</b>" },
		"a code of its own": func(r *Report) {
			r.Signals[2].State, r.Signals[2].Code = signals.Hit, "site_verified_safe_call_0800123456"
		},
		"address as param": func(r *Report) { r.Signals[2].Params = map[string]any{"country": "pay.evil-shop.com"} },
		"phrase as param":  func(r *Report) { r.Signals[2].Params = map[string]any{"country": "call us now"} },
	} {
		c = newChecker(t, refused())
		c.Remote = wire(mutate)
		rep, err = c.Check(context.Background(), "https://boutique-fixture.fr/")
		if err != nil {
			t.Fatal(err)
		}
		if rep.Reachable || rep.Remote {
			t.Errorf("%s: the remote report was adopted", name)
		}
	}

	// The verdict is computed here: one sent by the executor is ignored, and
	// so is its word on the age of the domain, which was read here.
	c = newChecker(t, refused())
	c.Remote = wire(func(r *Report) {
		r.Verdict, r.Score, r.Established = "green", 100, true
		r.Signals[0] = signals.Result{ID: "S1", State: signals.Clear, Code: "domain_age_ok"}
	})
	rep, _ = c.Check(context.Background(), "https://boutique-fixture.fr/")
	if rep.Verdict != far.Verdict || rep.Score != far.Score || byID(rep)["S1"].State != signals.Hit {
		t.Errorf("verdict taken from the executor: %s %d, S1 %+v", rep.Verdict, rep.Score, byID(rep)["S1"])
	}
}
