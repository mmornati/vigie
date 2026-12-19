package signals

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/products"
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
	// VATName is the holder's name according to VIES, when it is published.
	VATName string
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
		if f.CompanyName != "" && ev.Company.VATName != "" && !registry.NamesMatch(f.CompanyName, ev.Company.VATName) {
			return hit(id, weight, 20, "vat_name_mismatch", nil)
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

// contactPagesRead reports whether a page where a shop gives its identity
// and contact details was read. When only the home page could be read (a
// storefront drawn by scripts, a footer loaded later), the absence of a
// phone number, an e-mail address or a legal notice is not a finding: it
// was not looked at.
func contactPagesRead(s *site.Snapshot) bool {
	return s.Text(site.Legal) != "" || s.Text(site.Terms) != "" || s.Text(site.Contact) != ""
}

// onlyHome reports whether no page other than the home page was read.
func onlyHome(s *site.Snapshot) bool {
	for kind, p := range s.Pages {
		if kind != site.Home && p != nil && p.Text != "" {
			return false
		}
	}
	return true
}

// readable are the languages whose wording the patterns of S8, S9 and S10
// know. In any other language, finding nothing is not a finding.
var readable = map[string]bool{"fr": true, "en": true, "de": true, "it": true, "es": true, "nl": true}

// canRead reports whether the patterns can read text. A text whose language
// cannot be told falls back on the language the site declares; with neither,
// the patterns are trusted as before.
func canRead(s *site.Snapshot, text string) bool {
	lang := site.DetectLanguage(text)
	if lang == "" && len(s.Lang) >= 2 {
		lang = s.Lang[:2]
	}
	return lang == "" || readable[lang]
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
	if !contactPagesRead(ev.Snapshot) {
		return unknown(id, weight, "contact_pages_not_found")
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
		if !contactPagesRead(ev.Snapshot) {
			return unknown(id, weight, "contact_pages_not_found")
		}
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

// asia names China or Asia in the six languages read.
const asia = `(?:\bchine\b|\bchina\b|\bcina\b|\basie\b|\basia\b|\basien\b|\bazi[ëe]|hong[ -]?kong)`

var (
	// The return address is not published: it is sent on request.
	reReturnOnRequest = regexp.MustCompile(`(?i)adresse de retour[^.\n]{0,160}(?:communiqu|envoy|fourni|transmis|indiqu)[^.\n]{0,80}(?:e-?mail|courriel|demande|contact)` +
		`|(?:return address|retouradres)[^.\n]{0,160}(?:provided|sent|communicated|given|verstrekt|toegestuurd|gestuurd|ontvang)[^.\n]{0,80}(?:e-?mail|request|contact|aanvraag|klantenservice)` +
		`|contactez[^.\n]{0,80}(?:pour|afin d')[^.\n]{0,40}(?:obtenir|recevoir|connaître)[^.\n]{0,40}adresse de retour` +
		`|r[üu]cksendeadresse[^.\n]{0,160}(?:mitgeteilt|zugesandt|zugeschickt|erhalten sie|auf anfrage|per e-?mail)` +
		`|indirizzo (?:per il|di|del|per i) res[oi][^.\n]{0,160}(?:comunicat|inviat|fornit)[^.\n]{0,80}(?:e-?mail|richiesta|servizio clienti)` +
		`|direcci[óo]n de devoluci[óo]n[^.\n]{0,160}(?:comunic|envi|facilit|proporcion)[^.\n]{0,80}(?:correo|e-?mail|solicitud|atenci[óo]n al cliente)`)
	reReturnAsia = regexp.MustCompile(`(?i)(?:retour|renvo|return|r[üu]cksend|zur[üu]ck(?:senden|geschickt|gesendet)|\bres[oi]\b|restitu|devoluci|devolver|devuelt|devolverse|terugsturen|teruggestuurd)[^.\n]{0,160}` + asia +
		// German puts the verb last.
		`|` + asia + `[^.\n]{0,60}(?:zur[üu]ck(?:gesendet|geschickt|zusenden|senden|schicken)|r[üu]cksend)`)
	// A partial refund offered in place of a return. The words alone are not
	// enough: honest terms use them for loyalty points or damaged returns.
	rePartialRefund = regexp.MustCompile(`(?i)(?:proposer|proposons|offrir|offrons|offer)[^.\n]{0,60}(?:remboursement partiel|partial refund)` +
		`|(?:remboursement partiel|partial refund)[^.\n]{0,100}(?:si vous (?:gardez|conservez)|sans (?:retourner|renvoyer|retour)|au lieu d|plut[ôo]t que|instead of|without return|if you keep|and keep)` +
		`|(?:garder|conserver) (?:l'article|le produit|votre commande)[^.\n]{0,80}rembours|keep the (?:item|product)[^.\n]{0,80}refund` +
		`|(?:teilerstattung|teilweise r[üu]ckerstattung)[^.\n]{0,100}(?:behalten|ohne r[üu]cksendung|anstelle|statt)` +
		`|rimborso parziale[^.\n]{0,100}(?:tenere|tieni|trattenere|senza res|invece d)` +
		`|reembolso parcial[^.\n]{0,100}(?:quedar|conserv|sin devol|en lugar de)` +
		`|gedeeltelijke (?:terugbetaling|restitutie)[^.\n]{0,100}(?:houden|zonder (?:te )?retour|in plaats van)`)
)

// Returns is S8: return conditions that make a refund impractical.
func Returns(ev Evidence) Result {
	const id, weight = "S8", 15
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	text := ev.Snapshot.AllText(site.Returns, site.Terms, site.Contact)
	if ev.Snapshot.Text(site.Returns) == "" && ev.Snapshot.Text(site.Terms) == "" {
		// The site answered that it has neither a returns policy nor terms
		// of sale: the buyer is told nothing about sending an order back.
		if ev.Snapshot.Absent[site.Returns] && ev.Snapshot.Absent[site.Terms] {
			return hit(id, weight, 10, "returns_policy_absent", nil)
		}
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
		if !canRead(ev.Snapshot, ev.Snapshot.AllText(site.Returns, site.Terms)) {
			return unknown(id, weight, "language_not_supported")
		}
		return clear(id, weight, "returns_policy_ok")
	}
	return hit(id, weight, 15, "returns_impractical", map[string]any{"reasons": reasons})
}

// outsideEU names "outside the European Union" in the six languages read.
const outsideEU = `(?:en dehors de l'Union europ[ée]enne|hors (?:de l')?(?:UE|Union europ[ée]enne)|outside (?:of )?the (?:EU|European Union)|au[ßs]erhalb der (?:EU|Europ[äa]ischen Union)|fuori dall[a']\s?(?:UE|Unione europea)|fuera de la (?:UE|Uni[óo]n Europea)|buiten de (?:EU|Europese Unie))`

var (
	reShipsFromAsia = regexp.MustCompile(`(?i)(?:exp[ée]di[ée]e?s?|envoy[ée]e?s?|livr[ée]e?s?|ship(?:s|ped|ping)?|dispatched)[^.\n]{0,80}(?:depuis|de|from|d')[^.\n]{0,60}` + asia +
		`|(?:entrep[ôo]ts?|warehouses?|lager|magazzin[oi]|almac[ée]n(?:es)?|magazijn(?:en)?)[^.\n]{0,80}` + asia +
		`|(?:versand|versendet|verschickt|versenden|geliefert|lieferung)[^.\n]{0,80}(?:aus|von)[^.\n]{0,60}` + asia +
		`|(?:spedit[oiae]|spedizion[ei]|spediamo|inviat[oiae])[^.\n]{0,80}(?:dall[ao']|dal|da)[^.\n]{0,60}` + asia +
		`|(?:env[ií]an?|enviamos|enviad[oa]s?|env[ií]os?)[^.\n]{0,80}(?:desde|de)[^.\n]{0,60}` + asia +
		`|(?:verzonden|verstuurd|verzending|verzenden|geleverd)[^.\n]{0,80}(?:vanuit|uit|van)[^.\n]{0,60}` + asia)
	reShipsFromOutsideEU = regexp.MustCompile(`(?i)(?:exp[ée]di[ée]e?s?|envoy[ée]e?s?|ship(?:s|ped)?|dispatched|versendet|verschickt|geliefert|spedit[oiae]|inviat[oiae]|enviad[oa]s?|env[ií]an?|verzonden|verstuurd)[^.\n]{0,90}` + outsideEU +
		`|(?:entrep[ôo]ts?|warehouses?|lager|magazzin[oi]|almac[ée]n(?:es)?|magazijn(?:en)?)[^.\n]{0,40}` + outsideEU +
		`|` + outsideEU + `[^.\n]{0,60}(?:versendet|verschickt|versandt|geliefert)`)
	reCustoms = regexp.MustCompile(`(?i)[^.\n]{0,200}(?:droits? de douane|frais de douane|taxes? d'importation|customs (?:dut|fee|charge)|import (?:dut|tax))[^.\n]{0,200}`)
	// reExport marks a sentence about deliveries abroad, where customs duties
	// are ordinary.
	reExport = regexp.MustCompile(`(?i)livraisons? (?:hors|en dehors)|hors (?:de l')?(?:UE|Union europ[ée]enne|France)|en dehors de la France|\bSuisse\b|Royaume-Uni|DOM[- ]TOM|outre-mer|international|[àa] l'[ée]tranger|selon les pays|pays de livraison|outside (?:of )?(?:the )?(?:EU|European Union|France)|non-EU|\bSwitzerland\b|United Kingdom`)
)

// customsForDomesticDelivery reports whether customs duties are mentioned
// in a sentence that is not about deliveries abroad.
func customsForDomesticDelivery(text string) bool {
	for _, sentence := range reCustoms.FindAllString(text, 20) {
		if !reExport.MatchString(sentence) {
			return true
		}
	}
	return false
}

// ShippingOrigin is S9.
func ShippingOrigin(ev Evidence) Result {
	const id, weight = "S9", 15
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if ev.Snapshot.Text(site.Shipping) == "" && ev.Snapshot.Text(site.Terms) == "" {
		return unknown(id, weight, "no_shipping_policy_found")
	}
	text := ev.Snapshot.AllText(site.Shipping, site.Terms, site.Returns)
	switch {
	case reShipsFromAsia.MatchString(text) || ev.Model.ShipsFromAsia:
		return hit(id, weight, 15, "ships_from_asia", nil)
	case reShipsFromOutsideEU.MatchString(text):
		return hit(id, weight, 10, "ships_from_outside_eu", nil)
	case frenchPresentation(ev) && customsForDomesticDelivery(text):
		return hit(id, weight, 5, "customs_duties_mentioned", nil)
	case !canRead(ev.Snapshot, ev.Snapshot.AllText(site.Shipping, site.Terms)):
		return unknown(id, weight, "language_not_supported")
	}
	return clear(id, weight, "shipping_ok")
}

var reClosing = regexp.MustCompile(`(?i)fermeture (?:d[ée]finitive|de (?:notre|la) boutique|du magasin|de notre magasin)|liquidation (?:totale|avant fermeture|finale)|nous fermons (?:nos portes|d[ée]finitivement|boutique)|cessation d'activit[ée]|tout doit dispara[iî]tre|d[ée]stockage (?:total|massif)|derniers jours avant fermeture` +
	`|store closing|closing down|going out of business|closing sale` +
	`|gesch[äa]ftsaufgabe|r[äa]umungsverkauf|totalausverkauf|ladenschlie[ßs]ung|alles muss raus|wir schlie[ßs]en (?:unser|f[üu]r immer|endg[üu]ltig)` +
	`|chiusura (?:definitiva|dell'attivit[àa]|del negozio)|liquidazione totale|svendita totale|cessazione (?:dell')?attivit[àa]|tutto deve (?:sparire|andare)|chiudiamo (?:per sempre|definitivamente|i battenti)` +
	`|cierre (?:definitivo|de (?:la |nuestra )?tienda|del negocio)|liquidaci[óo]n (?:total|por cierre)|cese de actividad|todo debe (?:irse|desaparecer)|cerramos (?:para siempre|definitivamente|nuestras puertas)` +
	`|opheffingsuitverkoop|definitieve sluiting|totale uitverkoop|alles moet weg|wij sluiten (?:onze deuren|definitief|voorgoed)`)

// ClosingStory is S10: "we are closing, everything must go".
func ClosingStory(ev Evidence) Result {
	const id, weight = "S10", 15
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if reClosing.MatchString(ev.Snapshot.AllText(site.Home, site.About)) || ev.Model.ClosingStory {
		return hit(id, weight, 15, "closing_down_story", nil)
	}
	if !canRead(ev.Snapshot, ev.Snapshot.AllText(site.Home, site.About)) {
		return unknown(id, weight, "language_not_supported")
	}
	return clear(id, weight, "no_closing_story")
}

// KnownNetwork is S11.
func KnownNetwork(ev Evidence) Result {
	const id, weight = "S11", 25
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	if _, kind := ev.Networks.Match(Fingerprints(ev)); kind != "" {
		return hit(id, weight, 25, "known_network", map[string]any{"matched_on": kind})
	}
	// What this server learnt by itself weighs less than a curated list and
	// is never a hard finding: one operator may run a bad shop and a decent
	// one.
	if f := ev.Flagged; f != nil && f.Shops > 0 {
		return hit(id, weight, 15, "shares_with_flagged_shop", map[string]any{"shops": f.Shops})
	} else if f != nil && f.ByNumber > 0 {
		// The same operator, or a number borrowed from this very company:
		// worth saying, not worth much.
		return hit(id, weight, 5, "number_on_flagged_shop", map[string]any{"shops": f.ByNumber})
	}
	// Soft heuristic: a young domain already translated for many countries.
	young := ev.RDAP != nil && !ev.RDAP.Registered.IsZero() && monthsBetween(ev.RDAP.Registered, ev.Now) < 12
	if langs := distinctLanguages(ev.Snapshot.Hreflangs); young && langs >= 3 {
		return hit(id, weight, 5, "young_multi_country_shop", map[string]any{"languages": langs})
	}
	if ev.Networks.Len() == 0 && (ev.Flagged == nil || !ev.Flagged.Known) {
		// Nothing to compare with: neither a "clear" nor something that
		// could not be learnt about this shop.
		return notApplicable(id, "no_network_list")
	}
	return clear(id, weight, "no_known_network")
}

// Fingerprints gathers what can tie a shop to others run by the same
// operator.
func Fingerprints(ev Evidence) networks.Fingerprints {
	fp := networks.Fingerprints{
		Company:             ev.Legal.CompanyName,
		RegistrationNumbers: append(append(append([]string{}, ev.Legal.KVK...), ev.Legal.SIREN...), ev.Legal.VAT...),
	}
	if ev.Snapshot != nil {
		fp.MyShopify, fp.Trackers = ev.Snapshot.Shopify.Shop, ev.Snapshot.Trackers
	}
	for _, e := range ev.Legal.Emails {
		if d := e[strings.LastIndexByte(e, '@')+1:]; d != ev.Domain && !strings.HasSuffix(d, "."+ev.Domain) {
			fp.EmailDomains = append(fp.EmailDomains, d)
		}
	}
	if ev.RDAP != nil && ev.RDAP.Registrant != nil {
		fp.RegistrantHash = ev.RDAP.Registrant.EmailHash
	}
	return fp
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

// What French law requires a shop to state, each recognised by one word.
var (
	reMediator     = regexp.MustCompile(`(?i)m[ée]diat(?:eur|rice|ion)`)
	reWithdrawal   = regexp.MustCompile(`(?i)r[ée]tractation`)
	reHostMention  = regexp.MustCompile(`(?i)h[ée]berg(?:eur|ement|[ée])`)
	reRegistration = regexp.MustCompile(`(?i)\bR\.?C\.?S\b|\bSIRE[NT]\b|registre du commerce|r[ée]pertoire des m[ée]tiers|\bRNE\b|TVA intracommunautaire`)
)

// missingMentions lists what a shop presented as French leaves out of its
// legal notice and terms, among four statements the law requires of every
// seller: a registration number, the host, the right of withdrawal and the
// consumer mediator. It returns nil when the question does not apply or
// cannot be answered: another presentation, another language, or neither
// page read.
func missingMentions(ev Evidence) []string {
	s := ev.Snapshot
	if !frenchPresentation(ev) || (s.Text(site.Legal) == "" && s.Text(site.Terms) == "") {
		return nil
	}
	text := s.AllText(site.Legal, site.Terms, site.Returns)
	if lang := site.DetectLanguage(text); lang != "fr" {
		return nil
	}
	var missing []string
	if !ev.Legal.HasIdentifier() && !reRegistration.MatchString(text) {
		missing = append(missing, "registration_number")
	}
	if !reHostMention.MatchString(text) {
		missing = append(missing, "host")
	}
	if !reWithdrawal.MatchString(text) {
		missing = append(missing, "withdrawal_right")
	}
	if !reMediator.MatchString(text) {
		missing = append(missing, "mediator")
	}
	return missing
}

// NoLegalEntity is S13: nobody is named as the seller, or, on a shop
// presented as French, a seller is named in a notice that leaves out most of
// what the law requires.
func NoLegalEntity(ev Evidence) Result {
	const id, weight = "S13", 25
	s := ev.Snapshot
	if s == nil {
		return unknown(id, weight, "site_unreachable")
	}
	switch {
	case ev.Legal.HasEntity() && !ev.Legal.Placeholder:
		// Small honest shops often forget one or two of the four: only a
		// notice that leaves out most of them is a finding.
		if missing := missingMentions(ev); len(missing) >= 3 {
			return hit(id, weight, 10, "legal_mentions_missing", map[string]any{"missing": missing})
		}
		return clear(id, weight, "legal_entity_named")
	case onlyHome(s) && !(s.Absent[site.Legal] && s.Absent[site.Terms]):
		// Nothing but the home page was read: Vigie cannot tell a shop
		// without a legal notice from a site it could not browse. When the
		// site itself answered that neither page exists, it can.
		return unknown(id, weight, "site_pages_not_found")
	case s.Text(site.Legal) == "" && s.Text(site.Terms) == "":
		return hit(id, weight, 25, "no_legal_notice", nil)
	case ev.Legal.Placeholder:
		return hit(id, weight, 25, "legal_notice_placeholder", nil)
	}
	return hit(id, weight, 25, "no_legal_entity", nil)
}

var reHistoryClaim = regexp.MustCompile(`(?i)depuis (?:19|20)\d\d|depuis (?:plus de )?(?:\d+|dix|quinze|vingt|trente) ans|apr[èe]s (?:plus de )?\d+ (?:ans|années)|\d+ (?:ans|années) d'(?:activit[ée]|exp[ée]rience|existence)` +
	`|since (?:19|20)\d\d|for (?:over|more than) \d+ years|after \d+ years` +
	`|seit (?:19|20)\d\d|(?:seit|nach) (?:[üu]ber |mehr als )?\d+ jahren` +
	`|dal (?:19|20)\d\d|(?:da|dopo) (?:oltre |pi[ùu] di )?\d+ anni` +
	`|desde (?:19|20)\d\d|(?:desde hace|tras|despu[ée]s de) (?:m[áa]s de )?\d+ a[ñn]os` +
	`|sinds (?:19|20)\d\d|(?:al|na) (?:meer dan |ruim )?\d+ jaar`)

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
// brandWeight is what S15 weighs and costs.
const brandWeight = 20

// maxBrandsShown bounds the brand names given with the finding.
const maxBrandsShown = 3

// catalogueBrands returns the widely counterfeited brands a catalogue is
// built on: at least two of them, or one that names a third of the products.
// One article of a known brand in a general catalogue says nothing.
func catalogueBrands(st *products.Stats) []string {
	if st == nil || len(st.Brands) == 0 {
		return nil
	}
	names := make([]string, 0, len(st.Brands))
	for name := range st.Brands {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if st.Brands[names[i]] != st.Brands[names[j]] {
			return st.Brands[names[i]] > st.Brands[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) == 1 && (st.Brands[names[0]] < 3 || 3*st.Brands[names[0]] < st.Named) {
		return nil
	}
	return names
}

// sellerNotIdentified is true when the two signals that say who sells, and
// since when, found something: a domain that is young or was registered
// again, or no legal entity behind the shop.
func sellerNotIdentified(age, entity Result) bool {
	return age.State == Hit || (entity.State == Hit && entity.Penalty >= 25)
}

func shown(names []string) []string {
	if len(names) > maxBrandsShown {
		names = names[:maxBrandsShown]
	}
	return names
}

// BrandGoods is S15: goods of widely counterfeited brands sold by a seller
// that is not identified. The brand names it reports come from Vigie's own
// list. An identified seller on an old domain is never a finding: brands
// have their own shops and their authorised retailers.
func BrandGoods(ev Evidence) Result {
	const id, weight = "S15", brandWeight
	if ev.Snapshot == nil {
		return unknown(id, weight, "site_unreachable")
	}
	found := catalogueBrands(ev.Products)
	switch {
	case len(found) > 0 && sellerNotIdentified(DomainAge(ev), NoLegalEntity(ev)):
		return hit(id, weight, brandWeight, "brand_goods_unverified_seller", map[string]any{"brands": shown(found)})
	case len(found) > 0:
		return clear(id, weight, "brand_goods_identified_seller")
	case ev.Products != nil && ev.Products.Named > 0:
		return clear(id, weight, "no_counterfeited_brand")
	case ev.Snapshot.Platform == "shopify" || ev.Snapshot.Platform == "woocommerce":
		// These shops publish the list of what they sell: it did not answer.
		return unknown(id, weight, "no_product_titles")
	}
	// No list of articles to read on this kind of shop: the signal has
	// nothing to say, unless a client names the article being looked at.
	return notApplicable(id, "no_article_list")
}

// WithArticle adds to results what the article a person is looking at says:
// named are the listed brands its title or brand field names. An article of
// such a brand, on a shop whose seller is not identified, is the S15 finding
// even when the catalogue could not be read. It returns results unchanged
// when the article adds nothing. The input is never modified.
func WithArticle(results []Result, named []string) ([]Result, bool) {
	var age, entity Result
	at := -1
	for i, r := range results {
		switch r.ID {
		case "S1":
			age = r
		case "S13":
			entity = r
		case "S15":
			at = i
		}
	}
	if len(named) == 0 || at < 0 || results[at].State == Hit || results[at].Code == "site_unreachable" || !sellerNotIdentified(age, entity) {
		return results, false
	}
	out := append([]Result(nil), results...)
	out[at] = hit("S15", brandWeight, brandWeight, "brand_article_unverified_seller", map[string]any{"brands": shown(named)})
	return out, true
}

func All(ev Evidence) []Result {
	return []Result{
		DomainAge(ev), DeceptiveLocality(ev), CompanyID(ev), RegistrantMismatch(ev),
		Discounts(ev), NoPhone(ev), ContactEmail(ev), Returns(ev), ShippingOrigin(ev),
		ClosingStory(ev), KnownNetwork(ev), NoLegalEntity(ev), CatalogueFreshness(ev),
		BrandGoods(ev),
	}
}
