package check

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/rdap"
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
