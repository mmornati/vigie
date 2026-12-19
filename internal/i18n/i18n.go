// Package i18n renders reason codes as short sentences in French or English.
// Templates are fixed strings; the only values substituted are numbers,
// two-letter country codes and enumerated keywords, never text taken from
// the analysed site.
package i18n

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mmornati/vigie/internal/brands"
)

// Lang normalises a language tag to "fr" or "en" (the default).
func Lang(tag string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tag)), "fr") {
		return "fr"
	}
	return "en"
}

type pair struct{ fr, en string }

var messages = map[string]pair{
	// S1
	"domain_age_lt_3m":           {"Le nom de domaine a été créé il y a moins de 3 mois.", "The domain name was registered less than 3 months ago."},
	"domain_age_lt_6m":           {"Le nom de domaine a été créé il y a {months} mois.", "The domain name was registered {months} months ago."},
	"domain_age_lt_12m":          {"Le nom de domaine a moins d'un an ({months} mois).", "The domain name is less than a year old ({months} months)."},
	"domain_age_ok":              {"Le nom de domaine existe depuis plus d'un an.", "The domain name is more than a year old."},
	"domain_age_unknown":         {"L'âge du nom de domaine n'a pas pu être vérifié.", "The age of the domain name could not be checked."},
	"domain_reregistered":        {"Le nom de domaine a été ré-enregistré il y a {months} mois : il avait servi à autre chose auparavant.", "The domain name was registered again {months} months ago: it had been used for something else before."},
	"domain_seen_over_a_year":    {"Le site est connu des archives publiques depuis plus d'un an.", "The site has been known to public archives for more than a year."},
	"domain_first_seen_recently": {"Aucune trace du site avant ces {months} derniers mois dans les archives publiques.", "No trace of the site in public archives before the last {months} months."},
	// S2
	"french_presentation_foreign_entity": {"La boutique se présente comme française mais la société est située à l'étranger ({country}).", "The shop presents itself as French but the company is located abroad ({country})."},
	"entity_in_french_speaking_country":  {"La société est située dans un pays francophone et ne prétend pas être en France.", "The company is located in a French-speaking country and does not claim to be in France."},
	"entity_in_france":                   {"La société est située en France.", "The company is located in France."},
	"not_french_presentation":            {"La boutique ne se présente pas comme française.", "The shop does not present itself as French."},
	"entity_country_unknown":             {"Le pays de la société n'a pas pu être déterminé.", "The company's country could not be determined."},
	"presentation_unknown":               {"La présentation de la boutique n'a pas pu être analysée.", "The shop's presentation could not be analysed."},
	// S3
	"siret_invalid_checksum":       {"Le numéro SIRET affiché est invalide.", "The SIRET number shown is invalid."},
	"siren_not_found":              {"Le numéro SIREN affiché n'existe pas au registre.", "The SIREN number shown does not exist in the register."},
	"company_ceased":               {"La société indiquée a cessé son activité.", "The company named has ceased trading."},
	"company_name_mismatch":        {"Le numéro SIREN appartient à une autre société que celle indiquée.", "The SIREN number belongs to a different company from the one named."},
	"company_recent":               {"La société a été créée il y a {months} mois.", "The company was created {months} months ago."},
	"company_verified":             {"La société existe et est active au registre.", "The company exists and is active in the register."},
	"company_register_unavailable": {"Le registre des entreprises n'a pas répondu.", "The company register did not answer."},
	"vat_invalid":                  {"Le numéro de TVA affiché est invalide.", "The VAT number shown is invalid."},
	"vat_name_mismatch":            {"Le numéro de TVA appartient à une autre société que celle indiquée.", "The VAT number belongs to a different company from the one named."},
	"vat_verified":                 {"Le numéro de TVA est valide.", "The VAT number is valid."},
	"vat_service_unavailable":      {"Le service de vérification de TVA n'a pas répondu.", "The VAT checking service did not answer."},
	"identifier_not_verifiable":    {"Le numéro d'immatriculation étranger n'a pas pu être vérifié.", "The foreign registration number could not be verified."},
	"no_identifier":                {"Aucun numéro d'immatriculation à vérifier.", "No registration number to verify."},
	// S4
	"registrant_country_mismatch": {"Le titulaire du nom de domaine ({registrant_country}) n'est pas dans le même pays que la société ({entity_country}).", "The domain holder ({registrant_country}) is not in the same country as the company ({entity_country})."},
	"registrant_name_mismatch":    {"Le titulaire du nom de domaine n'est pas la société indiquée.", "The domain holder is not the company named."},
	"registrant_matches":          {"Le titulaire du nom de domaine correspond à la société.", "The domain holder matches the company."},
	"registrant_not_published":    {"Le titulaire du nom de domaine n'est pas public.", "The domain holder is not public."},
	"registrant_not_comparable":   {"Le titulaire du nom de domaine n'a pas pu être comparé à la société.", "The domain holder could not be compared with the company."},
	// S5
	"most_products_discounted": {"{discounted_pct} % des produits sont en promotion, avec une réduction médiane de {median_pct} %.", "{discounted_pct}% of products are discounted, with a median reduction of {median_pct}%."},
	"discounts_ok":             {"Les promotions paraissent normales.", "Discounts look normal."},
	"no_product_data":          {"Les prix n'ont pas pu être analysés.", "Prices could not be analysed."},
	"product_sample_too_small": {"Trop peu de produits pour analyser les prix.", "Too few products to analyse prices."},
	// S6
	"no_phone":         {"Aucun numéro de téléphone n'est indiqué.", "No phone number is given."},
	"phone_present":    {"Un numéro de téléphone est indiqué.", "A phone number is given."},
	"site_unreachable": {"Le site n'a pas pu être lu.", "The site could not be read."},
	// Why the site could not be read (check.Unread* codes, prefixed).
	"unread_refused":       {"Le site a refusé de répondre à Vigie : il filtre les lectures automatiques ou l'adresse du serveur. Cela ne dit rien de sa fiabilité.", "The site refused to answer Vigie: it filters automated readers or the server's address. This says nothing about how reliable it is."},
	"unread_missing":       {"Le site répond qu'il n'a pas de page d'accueil.", "The site answers that it has no home page."},
	"unread_server_error":  {"Le site a répondu par une erreur de son côté. Réessayez plus tard.", "The site answered with an error of its own. Try again later."},
	"unread_timeout":       {"Le site n'a pas répondu à temps. Réessayez plus tard.", "The site did not answer in time. Try again later."},
	"unread_no_connection": {"Impossible de se connecter au site : il n'existe plus ou n'est pas joignable depuis le serveur Vigie.", "The site could not be connected to: it no longer exists or cannot be reached from the Vigie server."},
	"unread_not_a_page":    {"Le site a répondu autre chose qu'une page lisible.", "The site answered something other than a page that can be read."},
	// S7
	"no_contact_email":         {"Aucune adresse e-mail de contact n'est indiquée.", "No contact e-mail address is given."},
	"email_domain_no_mail":     {"L'adresse e-mail de contact ne peut pas recevoir de courrier.", "The contact e-mail address cannot receive mail."},
	"mailbox_rejected":         {"La boîte e-mail de contact n'existe pas.", "The contact mailbox does not exist."},
	"mailbox_accepted":         {"La boîte e-mail de contact existe.", "The contact mailbox exists."},
	"email_domain_ok":          {"Le domaine de l'adresse e-mail reçoit du courrier.", "The e-mail domain receives mail."},
	"email_not_checked":        {"L'adresse e-mail n'a pas été vérifiée.", "The e-mail address was not checked."},
	"email_check_inconclusive": {"L'adresse e-mail n'a pas pu être vérifiée.", "The e-mail address could not be checked."},
	// S8
	"returns_impractical":     {"Les conditions de retour rendent un remboursement difficile ({reasons}).", "The return conditions make a refund difficult ({reasons})."},
	"returns_policy_ok":       {"Les conditions de retour paraissent normales.", "The return conditions look normal."},
	"no_returns_policy_found": {"Aucune politique de retour n'a été trouvée.", "No returns policy was found."},
	"returns_policy_absent":   {"La boutique ne publie ni politique de retour ni conditions de vente.", "The shop publishes neither a returns policy nor terms of sale."},
	"language_not_supported":  {"Cette page est dans une langue que Vigie ne sait pas encore analyser.", "This page is in a language Vigie cannot analyse yet."},
	// S9
	"ships_from_asia":          {"Les articles sont expédiés depuis l'Asie.", "Items are shipped from Asia."},
	"ships_from_outside_eu":    {"Des commandes peuvent être expédiées depuis l'extérieur de l'Union européenne.", "Orders may be shipped from outside the European Union."},
	"customs_duties_mentioned": {"Des droits de douane sont évoqués pour une livraison en France.", "Customs duties are mentioned for delivery to France."},
	"shipping_ok":              {"Les conditions de livraison paraissent normales.", "The shipping conditions look normal."},
	"no_shipping_policy_found": {"Aucune politique de livraison n'a été trouvée.", "No shipping policy was found."},
	// S10
	"closing_down_story": {"La boutique annonce une fermeture ou une liquidation.", "The shop announces a closure or a clearance sale."},
	"no_closing_story":   {"Pas d'annonce de fermeture.", "No closure announcement."},
	// S11
	"known_network":            {"La boutique partage une empreinte avec un réseau connu ({matched_on}).", "The shop shares a fingerprint with a known network ({matched_on})."},
	"young_multi_country_shop": {"Site récent déjà décliné en {languages} langues.", "Recent site already available in {languages} languages."},
	"shares_with_flagged_shop": {"Partage un identifiant avec {shops} autre(s) boutique(s) que ce serveur a classée(s) à risque élevé.", "Shares an identifier with {shops} other shop(s) this server found at high risk."},
	"number_on_flagged_shop":   {"Le numéro d'entreprise affiché figure aussi sur {shops} autre(s) boutique(s) que ce serveur a classée(s) à risque élevé : même exploitant, ou numéro emprunté.", "The company number shown also appears on {shops} other shop(s) this server found at high risk: the same operator, or a borrowed number."},
	"no_known_network":         {"Aucun réseau connu ne correspond.", "No known network matches."},
	"no_network_list":          {"Aucune liste de réseaux connus n'est configurée.", "No list of known networks is configured."},
	// S13
	"contact_pages_not_found":  {"Les pages de contact et les mentions légales n'ont pas pu être lues.", "The contact and legal pages could not be read."},
	"site_pages_not_found":     {"Seule la page d'accueil a pu être lue.", "Only the home page could be read."},
	"no_legal_notice":          {"Aucune mention légale n'a été trouvée.", "No legal notice was found."},
	"legal_notice_placeholder": {"Les mentions légales sont un modèle non rempli.", "The legal notice is an unfilled template."},
	"no_legal_entity":          {"Aucune société n'est identifiée comme vendeur.", "No company is identified as the seller."},
	"legal_mentions_missing":   {"Le vendeur est nommé, mais des mentions obligatoires manquent ({missing}).", "The seller is named, but mandatory statements are missing ({missing})."},
	"legal_entity_named":       {"Le vendeur est identifié.", "The seller is identified."},
	// S14
	"new_catalogue_old_story":      {"La boutique revendique des années d'existence mais tout son catalogue a moins de {days} jours.", "The shop claims years of history but its whole catalogue is under {days} days old."},
	"catalogue_age_ok":             {"L'ancienneté du catalogue est cohérente.", "The catalogue's age is consistent."},
	"no_product_dates":             {"L'ancienneté du catalogue n'a pas pu être vérifiée.", "The catalogue's age could not be checked."},
	"catalogue_larger_than_sample": {"Catalogue trop grand pour en vérifier l'ancienneté.", "Catalogue too large to check its age."},
	// S15
	"brand_goods_unverified_seller":   {"La boutique vend des articles de marques très contrefaites ({brands}) sans vendeur identifié ou sur un nom de domaine récent.", "The shop sells goods of widely counterfeited brands ({brands}) with no identified seller or on a recent domain."},
	"brand_article_unverified_seller": {"Cet article porte une marque très contrefaite ({brands}), vendu par une boutique sans vendeur identifié ou sur un nom de domaine récent.", "This article carries a widely counterfeited brand ({brands}), sold by a shop with no identified seller or on a recent domain."},
	"brand_goods_identified_seller":   {"Des articles de grandes marques sont vendus par un vendeur identifié.", "Goods of well-known brands are sold by an identified seller."},
	"no_counterfeited_brand":          {"Le catalogue ne repose pas sur des marques très contrefaites.", "The catalogue is not built on widely counterfeited brands."},
	"no_product_titles":               {"Les articles vendus n'ont pas pu être lus.", "The articles on sale could not be read."},
	"no_article_list":                 {"Cette boutique ne publie pas de liste d'articles que Vigie sache lire.", "This shop publishes no list of articles that Vigie can read."},
}

// keywords translates the enumerated values that can appear in parameters.
var keywords = map[string]pair{
	"address_on_request":  {"adresse de retour communiquée sur demande", "return address given on request"},
	"returns_to_asia":     {"retours vers l'Asie", "returns to Asia"},
	"partial_refund":      {"remboursement partiel", "partial refund"},
	"number":              {"numéro d'immatriculation", "registration number"},
	"registration_number": {"numéro d'immatriculation", "registration number"},
	"host":                {"hébergeur", "hosting provider"},
	"withdrawal_right":    {"droit de rétractation", "right of withdrawal"},
	"mediator":            {"médiateur de la consommation", "consumer mediator"},
	"registrant":          {"titulaire du domaine", "domain holder"},
	"myshopify":           {"boutique Shopify", "Shopify store"},
	"tracker":             {"compte publicitaire", "advertising account"},
	"company":             {"nom de société", "company name"},
	"email":               {"domaine e-mail", "e-mail domain"},
}

var verdicts = map[string]pair{
	"green":       {"Aucun signal inquiétant", "No worrying signal"},
	"orange":      {"Prudence", "Caution"},
	"red":         {"Risque élevé", "High risk"},
	"unknown":     {"Analyse impossible", "Could not analyse"},
	"established": {"Site établi", "Established site"},
}

// Verdict returns the label of a verdict.
func Verdict(lang, verdict string) string { return pick(verdicts[verdict], lang) }

// Has reports whether a reason code has a message.
func Has(code string) bool { _, ok := messages[code]; return ok }

var rePlaceholder = regexp.MustCompile(`\{([a-z_]+)\}`)
var reSafeToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,24}$`)

// Message renders a reason code. Unknown codes render as the code itself.
func Message(lang, code string, params map[string]any) string {
	tpl := pick(messages[code], lang)
	if tpl == "" {
		return code
	}
	msg := rePlaceholder.ReplaceAllStringFunc(tpl, func(m string) string {
		return render(params[m[1:len(m)-1]], lang)
	})
	// A reason that rests on a model's unquoted answer is marked as such.
	if p, _ := params["probable"].(bool); p {
		msg += pick(pair{" (probable, d'après une lecture automatique)", " (likely, from an automated reading)"}, lang)
	}
	return msg
}

// render formats one parameter value. Anything that is not a number, a short
// safe token or a list of those is replaced by "?".
func render(v any, lang string) string {
	switch x := v.(type) {
	case int:
		return fmt.Sprint(x)
	case float64:
		return fmt.Sprint(int(x))
	case bool:
		return fmt.Sprint(x)
	case string:
		if kw, ok := keywords[x]; ok {
			return pick(kw, lang)
		}
		if reSafeToken.MatchString(x) || brands.Listed(x) {
			return x
		}
	case []string:
		parts := make([]string, 0, len(x))
		for _, s := range x {
			parts = append(parts, render(s, lang))
		}
		return strings.Join(parts, ", ")
	case []any:
		parts := make([]string, 0, len(x))
		for _, s := range x {
			parts = append(parts, render(s, lang))
		}
		return strings.Join(parts, ", ")
	}
	return "?"
}

func pick(p pair, lang string) string {
	if lang == "fr" {
		return p.fr
	}
	return p.en
}

// Codes lists every known reason code, sorted (for tests and documentation).
func Codes() []string {
	out := make([]string, 0, len(messages))
	for c := range messages {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
