// Package eval replays saved shops (fixtures) through the checker, offline,
// and compares the verdicts with the expected ones. It backs "vigie eval".
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/whois"
)

// Route is one saved answer.
type Route struct {
	// File is relative to the fixture's directory and stays inside the
	// fixture set.
	File   string            `json:"file"`
	Status int               `json:"status"`
	Header map[string]string `json:"header"`
}

// Fixture is one saved shop, described by a fixture.json file.
type Fixture struct {
	Name string `json:"-"`
	Dir  string `json:"-"`
	// URL is what a person would share.
	URL string `json:"url"`
	// Now is the date the pages were saved for; domain ages depend on it.
	Now time.Time `json:"now"`
	// Expect is the verdict the shop must get.
	Expect string `json:"expect"`
	// Signals are the signals the shop must produce, by id: a state ("hit")
	// or a state and its reason ("hit/domain_age_lt_3m"). Signals left out
	// are not compared.
	Signals map[string]string `json:"signals,omitempty"`
	// KnownGap says why this fixture does not get its expected result yet.
	// A fixture with a known gap does not fail the run while it is wrong,
	// and fails it once it is right: the marker must then be removed.
	KnownGap string `json:"known_gap,omitempty"`
	// MX lists the domains that receive mail.
	MX []string `json:"mx"`
	// Whois gives, by domain, the file holding the registry's WHOIS answer,
	// for the TLDs that have no RDAP service.
	Whois  map[string]string `json:"whois,omitempty"`
	Routes map[string]Route  `json:"routes"`
}

// Load reads every fixture under root, sorted by name.
func Load(root string) ([]Fixture, error) {
	paths, err := filepath.Glob(filepath.Join(root, "*", "fixture.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	out := make([]Fixture, 0, len(paths))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		f := Fixture{Dir: filepath.Dir(p), Name: filepath.Base(filepath.Dir(p))}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if f.URL == "" || f.Expect == "" || f.Now.IsZero() || len(f.Routes) == 0 {
			return nil, fmt.Errorf("%s: url, now, expect and routes are required", p)
		}
		for u, r := range f.Routes {
			if !inside(root, filepath.Join(f.Dir, r.File)) {
				return nil, fmt.Errorf("%s: route %s points outside the fixture set", p, u)
			}
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no fixture.json found under %s", root)
	}
	return out, nil
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// session answers from the fixture's files. Nothing touches the network.
type session struct {
	f      *Fixture
	domain string
}

func (s *session) Restrict(d string) { s.domain = d }

func (s *session) Get(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
	tg, err := netguard.ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	if s.domain != "" && tg.Domain != s.domain {
		return nil, netguard.ErrOffDomain
	}
	u, _ := url.Parse(rawURL)
	r, ok := s.f.Routes[rawURL]
	if !ok {
		return &netguard.Response{Status: http.StatusNotFound, URL: u, Header: http.Header{}}, nil
	}
	body, err := os.ReadFile(filepath.Join(s.f.Dir, r.File))
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	for k, v := range r.Header {
		h.Set(k, v)
	}
	status := r.Status
	if status == 0 {
		status = http.StatusOK
	}
	return &netguard.Response{Status: status, URL: u, Header: h, Body: body}, nil
}

type dns map[string]bool

func (d dns) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if d[name] {
		return []*net.MX{{Host: "mx." + name + ".", Pref: 10}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (d dns) LookupHost(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

// Result is the outcome of one fixture.
type Result struct {
	Fixture Fixture
	Report  *check.Report
	Err     error
	Elapsed time.Duration
}

// Mismatches lists what differs from the fixture's expectations: the
// verdict first, then the signals in id order. It is empty for a shop that
// got exactly what it must get.
func (r Result) Mismatches() []string {
	if r.Err != nil {
		return []string{"error: " + r.Err.Error()}
	}
	var out []string
	if got := string(r.Report.Verdict); got != r.Fixture.Expect {
		out = append(out, fmt.Sprintf("verdict %s, want %s", got, r.Fixture.Expect))
	}
	got := map[string]string{}
	for _, s := range r.Report.Signals {
		got[s.ID] = string(s.State) + "/" + s.Code
	}
	ids := make([]string, 0, len(r.Fixture.Signals))
	for id := range r.Fixture.Signals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		want, have := r.Fixture.Signals[id], got[id]
		if have != want && !strings.HasPrefix(have, want+"/") {
			if have == "" {
				have = "absent"
			}
			out = append(out, fmt.Sprintf("%s %s, want %s", id, have, want))
		}
	}
	return out
}

// Outcomes of one fixture.
const (
	// Pass: the shop got what it must get.
	Pass = "ok"
	// Wrong: it did not, and nothing says that was expected.
	Wrong = "wrong"
	// Gap: it did not, as its known_gap marker says.
	Gap = "known gap"
	// Fixed: it carries a known_gap marker and yet passes.
	Fixed = "gap closed"
)

// Status classifies the result.
func (r Result) Status() string {
	wrong := len(r.Mismatches()) > 0
	switch {
	case r.Fixture.KnownGap == "" && !wrong:
		return Pass
	case r.Fixture.KnownGap == "":
		return Wrong
	case wrong && r.Err == nil:
		return Gap
	case wrong:
		return Wrong
	}
	return Fixed
}

// OK reports whether the result is acceptable: the expected one, or the
// documented gap.
func (r Result) OK() bool { s := r.Status(); return s == Pass || s == Gap }

// Summary counts a run the way plan 3.8 measures it.
type Summary struct {
	Fixtures int
	// Risky are the shops that must come out red or orange; Flagged are
	// those that did.
	Risky, Flagged int
	// Honest are the shops that must come out green or established;
	// HonestRed are those shown red.
	Honest, HonestRed int
	Gaps              int
}

// Summarise counts results.
func Summarise(results []Result) Summary {
	s := Summary{Fixtures: len(results)}
	for _, r := range results {
		got := ""
		if r.Err == nil {
			got = string(r.Report.Verdict)
		}
		switch r.Fixture.Expect {
		case "red", "orange":
			s.Risky++
			if got == "red" || got == "orange" {
				s.Flagged++
			}
		case "green", "established":
			s.Honest++
			if got == "red" {
				s.HonestRed++
			}
		}
		if r.Status() == Gap {
			s.Gaps++
		}
	}
	return s
}

// Run checks every fixture. configure, when set, can attach a model layer to
// the checker of each fixture.
func Run(ctx context.Context, fixtures []Fixture, rc *rdap.Client, configure func(*check.Checker)) []Result {
	out := make([]Result, 0, len(fixtures))
	for i := range fixtures {
		f := &fixtures[i]
		mx := dns{}
		for _, d := range f.MX {
			mx[d] = true
		}
		c := &check.Checker{
			NewSession: func(int, int64) check.Session { return &session{f: f} },
			RDAP:       rc,
			Deadline:   30 * time.Second,
			Now:        func() time.Time { return f.Now },
			Mail:       &mailcheck.Checker{DNS: mx},
			History:    true,
			Whois: func(_ context.Context, domain string) (rdap.Info, error) {
				name, ok := f.Whois[domain]
				if !ok {
					return rdap.Info{}, whois.ErrNoServer
				}
				raw, err := os.ReadFile(filepath.Join(f.Dir, filepath.Base(name)))
				if err != nil {
					return rdap.Info{}, err
				}
				info, ok := whois.Parse(string(raw), f.Now)
				if !ok {
					return rdap.Info{}, whois.ErrNoDate
				}
				return info, nil
			},
		}
		if configure != nil {
			configure(c)
		}
		start := time.Now()
		rep, err := c.Check(ctx, f.URL)
		out = append(out, Result{Fixture: *f, Report: rep, Err: err, Elapsed: time.Since(start)})
	}
	return out
}

// Change is one signal a model layer moved.
type Change struct {
	ID       string
	From, To string
}

// Changes lists the signals whose state or reason differs between a
// rule-only run and a run with models.
func Changes(rules, withModels *check.Report) []Change {
	var out []Change
	if rules == nil || withModels == nil || len(rules.Signals) != len(withModels.Signals) {
		return out
	}
	for i, a := range rules.Signals {
		b := withModels.Signals[i]
		if a.State != b.State || a.Code != b.Code || a.Penalty != b.Penalty {
			out = append(out, Change{ID: a.ID, From: string(a.State) + "/" + a.Code, To: string(b.State) + "/" + b.Code})
		}
	}
	return out
}
