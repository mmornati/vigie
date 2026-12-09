package signals

import (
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
