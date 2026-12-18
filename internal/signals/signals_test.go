package signals

import (
	"github.com/mmornati/vigie/internal/history"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/products"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/site"
)

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func TestDomainAge(t *testing.T) {
	cases := []struct {
		registered string
		state      State
		penalty    int
		code       string
	}{
		{"2026-11-01", Hit, 30, "domain_age_lt_3m"},
		{"2026-09-10", Hit, 30, "domain_age_lt_3m"}, // 2 months and 29 days
		{"2026-09-09", Hit, 20, "domain_age_lt_6m"}, // exactly 3 months
		{"2026-08-04", Hit, 20, "domain_age_lt_6m"},
		{"2026-06-09", Hit, 10, "domain_age_lt_12m"},
		{"2026-01-15", Hit, 10, "domain_age_lt_12m"},
		{"2025-12-09", Clear, 0, "domain_age_ok"},
		{"2015-03-01", Clear, 0, "domain_age_ok"},
		{"2027-01-01", Hit, 30, "domain_age_lt_3m"}, // clock skew: treated as brand new
	}
	for _, c := range cases {
		reg, _ := time.Parse("2006-01-02", c.registered)
		r := DomainAge(Evidence{Now: now, RDAP: &rdap.Info{Registered: reg}})
		if r.State != c.state || r.Penalty != c.penalty || r.Code != c.code {
			t.Errorf("%s: got %+v", c.registered, r)
		}
	}
	for _, ev := range []Evidence{{Now: now}, {Now: now, RDAP: &rdap.Info{}}} {
		if r := DomainAge(ev); r.State != Unknown || r.Penalty != 0 || r.Weight != 30 {
			t.Errorf("missing date must be unknown: %+v", r)
		}
	}
}

func snap(lang, currency, home string) *site.Snapshot {
	return &site.Snapshot{Lang: lang, Shopify: site.Shopify{Currency: currency},
		Pages: map[site.Kind]*site.Page{site.Home: {Text: home}}}
}

func TestDeceptiveLocality(t *testing.T) {
	nl := legal.Facts{Country: "NL"}
	cases := []struct {
		name    string
		ev      Evidence
		state   State
		penalty int
	}{
		{"fr domain, dutch entity", Evidence{Domain: "x.fr", Snapshot: snap("fr", "EUR", "Robes"), Legal: nl}, Hit, 15},
		{"fr domain, dutch entity, french claims", Evidence{Domain: "x.fr", Snapshot: snap("fr", "EUR", "Notre atelier parisien"), Legal: nl}, Hit, 20},
		{"com domain in french, chinese entity", Evidence{Domain: "x.com", Snapshot: snap("fr-FR", "EUR", ""), Legal: legal.Facts{Country: "CN"}}, Hit, 15},
		{"fr domain, french entity", Evidence{Domain: "x.fr", Snapshot: snap("fr", "EUR", "marque française"), Legal: legal.Facts{Country: "FR"}}, Clear, 0},
		{"fr domain, no entity, registrant abroad", Evidence{Domain: "x.fr", Snapshot: snap("fr", "", ""), RDAP: &rdap.Info{Registrant: &rdap.Registrant{Country: "NL"}}}, Hit, 15},
		{"fr domain, nothing known", Evidence{Domain: "x.fr", Snapshot: snap("fr", "", "")}, Unknown, 0},
		{"fr domain, site unreachable, nothing known", Evidence{Domain: "x.fr"}, Unknown, 0},
		{"english shop", Evidence{Domain: "x.com", Snapshot: snap("en", "USD", ""), Legal: nl}, Clear, 0},
		{"belgian french-language shop", Evidence{Domain: "x.be", Snapshot: snap("fr", "EUR", ""), Legal: legal.Facts{Country: "BE"}}, Clear, 0},
		{"unreachable non-fr site", Evidence{Domain: "x.com"}, Unknown, 0},
	}
	for _, c := range cases {
		r := DeceptiveLocality(c.ev)
		if r.State != c.state || r.Penalty != c.penalty {
			t.Errorf("%s: got %+v", c.name, r)
		}
	}
}

func TestDiscounts(t *testing.T) {
	cases := []struct {
		name  string
		p     *products.Stats
		state State
	}{
		{"no data", nil, Unknown},
		{"small sample", &products.Stats{Sampled: 19, Discounted: 19, MedianDiscount: 0.5}, Unknown},
		{"everything half price", &products.Stats{Sampled: 30, Discounted: 26, MedianDiscount: 0.5}, Hit},
		{"exactly at thresholds", &products.Stats{Sampled: 100, Discounted: 70, MedianDiscount: 0.40}, Hit},
		{"many small discounts", &products.Stats{Sampled: 100, Discounted: 90, MedianDiscount: 0.15}, Clear},
		{"few deep discounts", &products.Stats{Sampled: 100, Discounted: 20, MedianDiscount: 0.6}, Clear},
	}
	for _, c := range cases {
		if r := Discounts(Evidence{Products: c.p}); r.State != c.state {
			t.Errorf("%s: got %+v", c.name, r)
		}
	}
}

// Without a registry date, the first sighting in the public archives stands
// in: it proves an age, and proves youth only when both archives agree.
func TestDomainAgeFromTheArchives(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }
	cases := []struct {
		name    string
		h       history.Info
		state   State
		code    string
		penalty int
	}{
		{"archived years ago", history.Info{Archived: day("2012-01-01"), ArchiveAnswered: true}, Clear, "domain_seen_over_a_year", 0},
		{"old certificate", history.Info{Certified: day("2020-01-01"), CertificatesAnswered: true, ArchiveAnswered: true}, Clear, "domain_seen_over_a_year", 0},
		{"both recent", history.Info{Archived: day("2026-10-20"), ArchiveAnswered: true, Certified: day("2026-10-01"), CertificatesAnswered: true}, Hit, "domain_first_seen_recently", 10},
		{"never archived, recent certificate", history.Info{ArchiveAnswered: true, Certified: day("2026-11-01"), CertificatesAnswered: true}, Hit, "domain_first_seen_recently", 10},
		{"recent certificate alone proves nothing", history.Info{Certified: day("2026-11-01"), CertificatesAnswered: true}, Unknown, "domain_age_unknown", 0},
		{"between six months and a year", history.Info{Archived: day("2026-03-01"), ArchiveAnswered: true, Certified: day("2026-03-02"), CertificatesAnswered: true}, Unknown, "domain_age_unknown", 0},
		{"nothing seen", history.Info{ArchiveAnswered: true}, Unknown, "domain_age_unknown", 0},
	}
	for _, c := range cases {
		h := c.h
		r := DomainAge(Evidence{Now: now, History: &h})
		if r.State != c.state || r.Code != c.code || r.Penalty != c.penalty {
			t.Errorf("%s: got %s/%s/%d", c.name, r.State, r.Code, r.Penalty)
		}
	}
}

// A young registration of a name that was in use years earlier.
func TestReregisteredDomain(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }
	young := &rdap.Info{Registered: day("2026-08-18")}
	seen := func(s string) *history.Info { return &history.Info{Archived: day(s), ArchiveAnswered: true} }
	if r := DomainAge(Evidence{Now: now, RDAP: young, History: seen("2008-04-17")}); r.Code != "domain_reregistered" || r.Penalty != 20 {
		t.Errorf("second life: %+v", r)
	}
	if r := DomainAge(Evidence{Now: now, RDAP: young, History: seen("2026-08-20")}); r.Code != "domain_age_lt_6m" {
		t.Errorf("first life: %+v", r)
	}
	// The registry's date wins over the archives when the domain is old.
	old := &rdap.Info{Registered: day("2015-01-01")}
	if r := DomainAge(Evidence{Now: now, RDAP: old, History: seen("2005-01-01")}); r.Code != "domain_age_ok" {
		t.Errorf("old registration: %+v", r)
	}
}

// Writing in French is not a claim to be in France.
func TestFrenchSpeakingCountries(t *testing.T) {
	be := legal.Facts{Country: "BE"}
	plain := snap("fr", "EUR", "Chocolatier artisan à Liège.")
	if r := DeceptiveLocality(Evidence{Domain: "shop.com", Snapshot: plain, Legal: be}); r.State != Clear || r.Code != "entity_in_french_speaking_country" {
		t.Errorf("Belgian shop in French: %+v", r)
	}
	claims := snap("fr", "EUR", "Marque française, fabriqué en France dans notre atelier parisien.")
	if r := DeceptiveLocality(Evidence{Domain: "shop.com", Snapshot: claims, Legal: be}); r.State != Hit || r.Penalty != 20 {
		t.Errorf("Belgian company claiming a French origin: %+v", r)
	}
	if r := DeceptiveLocality(Evidence{Domain: "shop.fr", Snapshot: plain, Legal: be}); r.State != Hit {
		t.Errorf("Belgian company on a .fr: %+v", r)
	}
	if r := DeceptiveLocality(Evidence{Domain: "shop.com", Snapshot: plain, Legal: legal.Facts{Country: "NL"}}); r.State != Hit {
		t.Errorf("Dutch company selling in French: %+v", r)
	}
}
