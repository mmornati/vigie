// Package signals turns collected evidence into tri-state results (plan 3).
package signals

import (
	"regexp"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/history"
	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/products"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/site"
)

// State is the outcome of one signal.
type State string

// Signal states. Unknown is never a silent pass: it lowers coverage.
const (
	Hit     State = "hit"
	Clear   State = "clear"
	Unknown State = "unknown"
)

// Result is one evaluated signal. Clients localise Code with Params; no
// prose derived from the analysed site is ever placed here.
type Result struct {
	ID      string         `json:"id"`
	State   State          `json:"state"`
	Penalty int            `json:"penalty"`
	Code    string         `json:"code"`
	Params  map[string]any `json:"params,omitempty"`
	// Weight is the largest penalty this signal can apply; it drives coverage.
	Weight int `json:"-"`
}

// Evidence is everything the collectors gathered. Nil pointers mean the
// corresponding source could not be read.
type Evidence struct {
	Now      time.Time
	Domain   string
	Snapshot *site.Snapshot
	Legal    legal.Facts
	RDAP     *rdap.Info
	// History is what the public archives know about the domain; nil when
	// they were not asked or did not answer.
	History  *history.Info
	Products *products.Stats
	Company  CompanyEvidence
	Mail     MailEvidence
	Networks *networks.List
	// Flagged is what the server remembers of the shops it found at high
	// risk; nil when it keeps no such memory.
	Flagged *FlaggedEvidence
	// Model is what the optional model layer answered. The zero value means
	// "nothing": every signal then behaves exactly as without a model.
	Model ModelEvidence
}

// FlaggedEvidence compares a shop with those the server found at high risk.
type FlaggedEvidence struct {
	// Known is true when at least one other shop is remembered.
	Known bool
	// Shops is how many of them share with this one a fingerprint that a
	// shop cannot borrow: domain holder, Shopify store, advertising account.
	Shops int
	// ByNumber is how many of them print the same company number. A number
	// is easily borrowed from an honest company: this proves much less.
	ByNumber int
}

// ModelEvidence holds validated answers of the model layer. Each field can
// only add a reason for suspicion.
type ModelEvidence struct {
	ReturnAddressOnRequest bool
	ReturnsToAsia          bool
	ShipsFromAsia          bool
	ClosingStory           bool
}

// Merge enforces the monotonic rule of plan 4.2. base was computed without
// any model output and enriched with it: an enriched result is kept only
// when it is a hit that the rules alone did not reach, or a heavier one.
// A model can therefore never clear a signal or lower a penalty. Signals in
// probable rest on an unquoted model answer and are labelled as such.
func Merge(base, enriched []Result, probable map[string]bool) []Result {
	out := make([]Result, len(base))
	copy(out, base)
	if len(enriched) != len(base) {
		return out
	}
	for i, b := range base {
		e := enriched[i]
		if e.ID != b.ID || e.State != Hit || (b.State == Hit && e.Penalty <= b.Penalty) {
			continue
		}
		if probable[e.ID] {
			params := map[string]any{"probable": true}
			for k, v := range e.Params {
				params[k] = v
			}
			e.Params = params
		}
		out[i] = e
	}
	return out
}

func hit(id string, weight, penalty int, code string, params map[string]any) Result {
	return Result{ID: id, State: Hit, Penalty: penalty, Weight: weight, Code: code, Params: params}
}
func clear(id string, weight int, code string) Result {
	return Result{ID: id, State: Clear, Weight: weight, Code: code}
}
func unknown(id string, weight int, code string) Result {
	return Result{ID: id, State: Unknown, Weight: weight, Code: code}
}

// notApplicable is a signal that has nothing to say about this shop. It
// carries no weight: it neither lowers the coverage, as an unknown would,
// nor counts as something that was checked and found fine.
func notApplicable(id, code string) Result {
	return Result{ID: id, State: Clear, Code: code}
}

// reregisteredGap is how long before its registration date a domain must
// have been seen for that registration to be a second life.
const reregisteredGap = 2 * 365 * 24 * time.Hour

// DomainAge is S1: recently registered domains. The registry's own date is
// used when there is one. Without it, the first sighting in the public
// archives stands in: it proves an age, and proves youth only weakly.
func DomainAge(ev Evidence) Result {
	const id, weight = "S1", 30
	if ev.RDAP == nil || ev.RDAP.Registered.IsZero() {
		return firstSeen(ev, id, weight)
	}
	months := monthsBetween(ev.RDAP.Registered, ev.Now)
	params := map[string]any{"months": months}
	penalty, code := 0, ""
	switch {
	case months < 3:
		penalty, code = 30, "domain_age_lt_3m"
	case months < 6:
		penalty, code = 20, "domain_age_lt_6m"
	case months < 12:
		penalty, code = 10, "domain_age_lt_12m"
	default:
		return clear(id, weight, "domain_age_ok")
	}
	// A young registration of a name that was in use years earlier: an
	// expired domain bought back, a favourite of shop networks.
	if h := ev.History; h != nil && !h.FirstSeen().IsZero() && ev.RDAP.Registered.Sub(h.FirstSeen()) > reregisteredGap {
		code = "domain_reregistered"
	}
	return hit(id, weight, penalty, code, params)
}

// firstSeen is S1 without a registration date.
func firstSeen(ev Evidence, id string, weight int) Result {
	h := ev.History
	if h == nil || h.FirstSeen().IsZero() {
		return unknown(id, weight, "domain_age_unknown")
	}
	months := monthsBetween(h.FirstSeen(), ev.Now)
	switch {
	case months >= 12:
		return clear(id, weight, "domain_seen_over_a_year")
	case months < 6 && h.Conclusive():
		// Both archives answered and neither saw the site earlier. That is
		// weaker than a registry date, so the penalty stays low and the
		// finding is never a hard one.
		return hit(id, weight, 10, "domain_first_seen_recently", map[string]any{"months": months})
	}
	return unknown(id, weight, "domain_age_unknown")
}

func monthsBetween(from, to time.Time) int {
	if to.Before(from) {
		return 0
	}
	m := (to.Year()-from.Year())*12 + int(to.Month()) - int(from.Month())
	if to.Day() < from.Day() {
		m--
	}
	return max(m, 0)
}

var reFrenchClaim = regexp.MustCompile(`(?i)marque fran[çc]aise|boutique fran[çc]aise|entreprise fran[çc]aise|cr[ée]ateurs? fran[çc]ais|cr[ée]atrice fran[çc]aise|fabriqu[ée]e?s? en france|made in france|atelier (?:parisien|lyonnais|fran[çc]ais|à paris|de paris)|bas[ée]e?s? (?:à paris|en france)|savoir-faire fran[çc]ais`)

// DeceptiveLocality is S2: a shop that presents itself as French while the
// legal entity or the domain holder is abroad.
func DeceptiveLocality(ev Evidence) Result {
	const id, weight = "S2", 20
	if !frenchPresentation(ev) {
		if ev.Snapshot == nil {
			return unknown(id, weight, "presentation_unknown")
		}
		return notApplicable(id, "not_french_presentation")
	}
	country, source := ev.Legal.Country, "legal_notice"
	if country == "" && ev.RDAP != nil && ev.RDAP.Registrant != nil {
		country, source = ev.RDAP.Registrant.Country, "registrant"
	}
	claims := ev.Snapshot != nil && reFrenchClaim.MatchString(ev.Snapshot.AllText(site.Home, site.About))
	switch {
	case country == "":
		return unknown(id, weight, "entity_country_unknown")
	case country == "FR":
		return clear(id, weight, "entity_in_france")
	case frenchSpeaking[country] && !claims && !strings.HasSuffix(ev.Domain, ".fr"):
		// Writing in French is not a claim to be in France: a Belgian or
		// Swiss shop that says where it is deceives nobody.
		return clear(id, weight, "entity_in_french_speaking_country")
	}
	penalty := 15
	if claims {
		penalty = 20
	}
	return hit(id, weight, penalty, "french_presentation_foreign_entity",
		map[string]any{"country": country, "source": source, "french_origin_claims": claims})
}

// frenchSpeaking are the countries, other than France, where a shop
// naturally sells in French.
var frenchSpeaking = map[string]bool{"BE": true, "CH": true, "LU": true, "CA": true, "MC": true}

func frenchPresentation(ev Evidence) bool {
	if strings.HasSuffix(ev.Domain, ".fr") {
		return true
	}
	s := ev.Snapshot
	if s == nil {
		return false
	}
	lang := s.Lang
	if lang == "" {
		lang = s.Shopify.Locale
	}
	return strings.HasPrefix(lang, "fr") && (s.Shopify.Currency == "" || s.Shopify.Currency == "EUR") &&
		!strings.HasSuffix(ev.Domain, ".be") && !strings.HasSuffix(ev.Domain, ".ch") && !strings.HasSuffix(ev.Domain, ".ca") && !strings.HasSuffix(ev.Domain, ".lu")
}

// Discounts is S5: nearly everything permanently on sale.
func Discounts(ev Evidence) Result {
	const id, weight = "S5", 20
	p := ev.Products
	if p == nil {
		return unknown(id, weight, "no_product_data")
	}
	if p.Sampled < 20 {
		return unknown(id, weight, "product_sample_too_small")
	}
	if p.DiscountedShare() >= 0.70 && p.MedianDiscount >= 0.40 {
		return hit(id, weight, 20, "most_products_discounted", map[string]any{
			"discounted_pct": int(p.DiscountedShare()*100 + 0.5),
			"median_pct":     int(p.MedianDiscount*100 + 0.5),
			"sampled":        p.Sampled,
			"source":         p.Source,
		})
	}
	return clear(id, weight, "discounts_ok")
}
