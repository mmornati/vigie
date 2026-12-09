package signals

import (
	"regexp"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/registry"
	"github.com/mmornati/vigie/internal/site"
)

// CompanyEvidence is what the registers answered. Nil pointers mean the
// register was not asked or could not answer.
type CompanyEvidence struct {
	// French is the register entry for the first valid SIREN, if looked up.
	French *registry.Company
	// VATValid is VIES's answer for the first VAT number, if obtained.
	VATValid *bool
}

// MailEvidence is the outcome of the contact e-mail check.
type MailEvidence struct {
	Checked bool
	Outcome mailcheck.Outcome
	// Probed is true when the SMTP dialogue ran (level B).
	Probed bool
}

// CompanyID is S3: the registration numbers given must check out.
func CompanyID(ev Evidence) Result {
	const id, weight = "S3", 25
	f := ev.Legal
	if len(f.SIREN) == 0 && len(f.InvalidFR) > 0 {
		return hit(id, weight, 25, "siret_invalid_checksum", nil)
	}
	if len(f.SIREN) > 0 {
		c := ev.Company.French
		if c == nil {
			return unknown(id, weight, "company_register_unavailable")
		}
		switch {
		case !c.Found:
			return hit(id, weight, 25, "siren_not_found", nil)
		case !c.Active:
			return hit(id, weight, 25, "company_ceased", nil)
		case f.CompanyName != "" && !registry.NamesMatch(f.CompanyName, c.Names...):
			return hit(id, weight, 20, "company_name_mismatch", nil)
		case !c.Created.IsZero() && monthsBetween(c.Created, ev.Now) < 6:
			return hit(id, weight, 5, "company_recent", map[string]any{"months": monthsBetween(c.Created, ev.Now)})
		}
		return clear(id, weight, "company_verified")
	}
	if len(f.VAT) > 0 {
		if ev.Company.VATValid == nil {
			return unknown(id, weight, "vat_service_unavailable")
		}
		if !*ev.Company.VATValid {
			return hit(id, weight, 20, "vat_invalid", nil)
		}
		return clear(id, weight, "vat_verified")
	}
	if len(f.KVK) > 0 {
		return unknown(id, weight, "identifier_not_verifiable")
	}
	return unknown(id, weight, "no_identifier")
}

// RegistrantMismatch is S4: the domain holder differs from the legal entity.
func RegistrantMismatch(ev Evidence) Result {
	const id, weight = "S4", 10
	if ev.RDAP == nil || ev.RDAP.Registrant == nil {
		return unknown(id, weight, "registrant_not_published")
	}
	r := ev.RDAP.Registrant
	if r.Country != "" && ev.Legal.Country != "" && r.Country != ev.Legal.Country {
		return hit(id, weight, 10, "registrant_country_mismatch",
			map[string]any{"registrant_country": r.Country, "entity_country": ev.Legal.Country})
	}
	if len(r.Names) > 0 && ev.Legal.CompanyName != "" {
		if !registry.NamesMatch(ev.Legal.CompanyName, r.Names...) {
			// Web agencies often hold their clients' domains: a weak signal.
			return hit(id, weight, 5, "registrant_name_mismatch", nil)
		}
		return clear(id, weight, "registrant_matches")
	}
	if r.Country != "" && ev.Legal.Country != "" {
		return clear(id, weight, "registrant_matches")
	}
	return unknown(id, weight, "registrant_not_comparable")
}

// NoPhone is S6.
func NoPhone(ev Evidence) Result {
	const id, weight = "S6", 5
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if len(ev.Legal.Phones) > 0 {
		return clear(id, weight, "phone_present")
	}
	return hit(id, weight, 5, "no_phone", nil)
}

// ContactEmail is S7.
func ContactEmail(ev Evidence) Result {
	const id, weight = "S7", 30
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if len(ev.Legal.Emails) == 0 {
		return hit(id, weight, 10, "no_contact_email", nil)
	}
	if !ev.Mail.Checked {
		return unknown(id, weight, "email_not_checked")
	}
	switch ev.Mail.Outcome {
	case mailcheck.NoMailDomain:
		return hit(id, weight, 30, "email_domain_no_mail", nil)
	case mailcheck.Rejected:
		return hit(id, weight, 30, "mailbox_rejected", nil)
	case mailcheck.Deliverable:
		if ev.Mail.Probed {
			return clear(id, weight, "mailbox_accepted")
		}
		return clear(id, weight, "email_domain_ok")
	case mailcheck.CatchAll:
		// The domain receives mail; the mailbox itself cannot be confirmed.
		return clear(id, weight, "email_domain_ok")
	}
	return unknown(id, weight, "email_check_inconclusive")
}

var (
	reReturnOnRequest = regexp.MustCompile(`(?i)adresse de retour[^.\n]{0,160}(?:communiqu|envoy|fourni|transmis|indiqu)[^.\n]{0,80}(?:e-?mail|courriel|demande|contact)|(?:return address|retouradres)[^.\n]{0,160}(?:provided|sent|communicated|given|verstrekt)[^.\n]{0,80}(?:e-?mail|request|contact)|contactez[^.\n]{0,80}(?:pour|afin d')[^.\n]{0,40}(?:obtenir|recevoir|connaître)[^.\n]{0,40}adresse de retour`)
	reReturnAsia      = regexp.MustCompile(`(?i)(?:retour|renvo|return)[^.\n]{0,160}(?:\bchine\b|\bchina\b|\basie\b|\basia\b|hong[ -]?kong)`)
	rePartialRefund   = regexp.MustCompile(`(?i)remboursement partiel|partial refund|garder (?:l'article|le produit|votre commande)[^.\n]{0,80}rembours|keep the (?:item|product)[^.\n]{0,80}refund`)
)

// Returns is S8: return conditions that make a refund impractical.
func Returns(ev Evidence) Result {
	const id, weight = "S8", 15
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	text := ev.Snapshot.AllText(site.Returns, site.Terms, site.Contact)
	if ev.Snapshot.Text(site.Returns) == "" && ev.Snapshot.Text(site.Terms) == "" {
		return unknown(id, weight, "no_returns_policy_found")
	}
	var reasons []string
	if reReturnOnRequest.MatchString(text) || ev.Model.ReturnAddressOnRequest {
		reasons = append(reasons, "address_on_request")
	}
	if reReturnAsia.MatchString(text) || ev.Model.ReturnsToAsia {
		reasons = append(reasons, "returns_to_asia")
	}
	if rePartialRefund.MatchString(text) {
		reasons = append(reasons, "partial_refund")
	}
	if len(reasons) == 0 {
		return clear(id, weight, "returns_policy_ok")
	}
	return hit(id, weight, 15, "returns_impractical", map[string]any{"reasons": reasons})
}

var (
	reShipsFromAsia = regexp.MustCompile(`(?i)(?:exp[ée]di[ée]e?s?|envoy[ée]e?s?|livr[ée]e?s?|ship(?:s|ped|ping)?|dispatched)[^.\n]{0,80}(?:depuis|de|from|d')[^.\n]{0,60}(?:\bchine\b|\bchina\b|\basie\b|\basia\b|hong[ -]?kong)|entrep[ôo]ts?[^.\n]{0,80}(?:\bchine\b|\bchina\b|\basie\b|\basia\b|hong[ -]?kong)|warehouses?[^.\n]{0,80}(?:\bchina\b|\basia\b|hong[ -]?kong)`)
	reCustoms       = regexp.MustCompile(`(?i)droits? de douane|frais de douane|taxes? d'importation|customs (?:dut|fee|charge)|import (?:dut|tax)`)
)

// ShippingOrigin is S9.
func ShippingOrigin(ev Evidence) Result {
	const id, weight = "S9", 10
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if ev.Snapshot.Text(site.Shipping) == "" && ev.Snapshot.Text(site.Terms) == "" {
		return unknown(id, weight, "no_shipping_policy_found")
	}
	text := ev.Snapshot.AllText(site.Shipping, site.Terms, site.Returns)
	switch {
	case reShipsFromAsia.MatchString(text) || ev.Model.ShipsFromAsia:
		return hit(id, weight, 10, "ships_from_asia", nil)
	case reCustoms.MatchString(text) && frenchPresentation(ev):
		return hit(id, weight, 5, "customs_duties_mentioned", nil)
	}
	return clear(id, weight, "shipping_ok")
}

var reClosing = regexp.MustCompile(`(?i)fermeture (?:d[ée]finitive|de (?:notre|la) boutique|du magasin|de notre magasin)|liquidation (?:totale|avant fermeture|finale)|nous fermons (?:nos portes|d[ée]finitivement|boutique)|cessation d'activit[ée]|tout doit dispara[iî]tre|store closing|closing down|going out of business|closing sale|d[ée]stockage (?:total|massif)|derniers jours avant fermeture`)

// ClosingStory is S10: "we are closing, everything must go".
func ClosingStory(ev Evidence) Result {
	const id, weight = "S10", 15
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if reClosing.MatchString(ev.Snapshot.AllText(site.Home, site.About)) || ev.Model.ClosingStory {
		return hit(id, weight, 15, "closing_down_story", nil)
	}
	return clear(id, weight, "no_closing_story")
}

// KnownNetwork is S11.
func KnownNetwork(ev Evidence) Result {
	const id, weight = "S11", 25
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	fp := networks.Fingerprints{
		Company:             ev.Legal.CompanyName,
		RegistrationNumbers: append(append(append([]string{}, ev.Legal.KVK...), ev.Legal.SIREN...), ev.Legal.VAT...),
		MyShopify:           ev.Snapshot.Shopify.Shop,
	}
	for _, e := range ev.Legal.Emails {
		if d := e[strings.LastIndexByte(e, '@')+1:]; d != ev.Domain && !strings.HasSuffix(d, "."+ev.Domain) {
			fp.EmailDomains = append(fp.EmailDomains, d)
		}
	}
	if ev.RDAP != nil && ev.RDAP.Registrant != nil {
		fp.RegistrantHash = ev.RDAP.Registrant.EmailHash
	}
	if _, kind := ev.Networks.Match(fp); kind != "" {
		return hit(id, weight, 25, "known_network", map[string]any{"matched_on": kind})
	}
	// Soft heuristic: a young domain already translated for many countries.
	young := ev.RDAP != nil && !ev.RDAP.Registered.IsZero() && monthsBetween(ev.RDAP.Registered, ev.Now) < 12
	if langs := distinctLanguages(ev.Snapshot.Hreflangs); young && langs >= 3 {
		return hit(id, weight, 5, "young_multi_country_shop", map[string]any{"languages": langs})
	}
	if ev.Networks.Len() == 0 {
		// Nothing to compare with: say so instead of claiming "clear".
		return unknown(id, weight, "no_network_list")
	}
	return clear(id, weight, "no_known_network")
}

func distinctLanguages(hreflangs []string) int {
	seen := map[string]bool{}
	for _, h := range hreflangs {
		if h == "x-default" {
			continue
		}
		seen[strings.SplitN(h, "-", 2)[0]] = true
	}
	return len(seen)
}

// NoLegalEntity is S13: nobody is named as the seller.
func NoLegalEntity(ev Evidence) Result {
	const id, weight = "S13", 25
	s := ev.Snapshot
	if s == nil {
		return unknown(id, weight, "site_unreachable")
	}
	switch {
	case s.Text(site.Legal) == "" && s.Text(site.Terms) == "" && !ev.Legal.HasEntity():
		return hit(id, weight, 25, "no_legal_notice", nil)
	case ev.Legal.Placeholder:
		return hit(id, weight, 25, "legal_notice_placeholder", nil)
	case !ev.Legal.HasEntity():
		return hit(id, weight, 25, "no_legal_entity", nil)
	}
	return clear(id, weight, "legal_entity_named")
}

var reHistoryClaim = regexp.MustCompile(`(?i)depuis (?:19|20)\d\d|depuis (?:plus de )?(?:\d+|dix|quinze|vingt|trente) ans|apr[èe]s (?:plus de )?\d+ (?:ans|années)|\d+ (?:ans|années) d'(?:activit[ée]|exp[ée]rience|existence)|since (?:19|20)\d\d|for (?:over|more than) \d+ years|after \d+ years`)

// catalogueWindow is how recent a whole catalogue must be to raise S14.
const catalogueWindow = 90 * 24 * time.Hour

// productPageSize mirrors the page size requested from product feeds: a full
// page means the catalogue is larger than the sample.
const productPageSize = 100

// CatalogueFreshness is S14: a shop claiming years of history whose every
// product was created in the last three months.
func CatalogueFreshness(ev Evidence) Result {
	const id, weight = "S14", 10
	p := ev.Products
	if p == nil || p.Oldest.IsZero() || ev.Snapshot == nil {
		return unknown(id, weight, "no_product_dates")
	}
	if p.Sampled >= productPageSize {
		return unknown(id, weight, "catalogue_larger_than_sample")
	}
	if ev.Now.Sub(p.Oldest) < catalogueWindow && reHistoryClaim.MatchString(ev.Snapshot.AllText(site.Home, site.About)) {
		return hit(id, weight, 10, "new_catalogue_old_story", map[string]any{"days": int(ev.Now.Sub(p.Oldest).Hours() / 24)})
	}
	return clear(id, weight, "catalogue_age_ok")
}

// All evaluates every signal in catalogue order.
func All(ev Evidence) []Result {
	return []Result{
		DomainAge(ev), DeceptiveLocality(ev), CompanyID(ev), RegistrantMismatch(ev),
		Discounts(ev), NoPhone(ev), ContactEmail(ev), Returns(ev), ShippingOrigin(ev),
		ClosingStory(ev), KnownNetwork(ev), NoLegalEntity(ev), CatalogueFreshness(ev),
	}
}
