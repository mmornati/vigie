package signals

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/mailcheck"
	"github.com/mmornati/vigie/internal/networks"
	"github.com/mmornati/vigie/internal/products"
	"github.com/mmornati/vigie/internal/rdap"
	"github.com/mmornati/vigie/internal/registry"
	"github.com/mmornati/vigie/internal/site"
)

func pages(texts map[site.Kind]string) *site.Snapshot {
	s := &site.Snapshot{Domain: "shop.fr", Pages: map[site.Kind]*site.Page{}}
	for k, text := range texts {
		s.Pages[k] = &site.Page{Kind: k, Text: text}
	}
	return s
}

func expect(t *testing.T, name string, r Result, state State, code string, penalty int) {
	t.Helper()
	if r.State != state || r.Code != code || r.Penalty != penalty {
		t.Errorf("%s: got %s/%s/%d, want %s/%s/%d", name, r.State, r.Code, r.Penalty, state, code, penalty)
	}
	if r.Penalty > r.Weight {
		t.Errorf("%s: penalty %d above weight %d", name, r.Penalty, r.Weight)
	}
}

func TestCompanyID(t *testing.T) {
	yes, no := true, false
	base := legal.Facts{CompanyName: "Atelier Dupont", SIREN: []string{"732829320"}}
	co := func(c registry.Company) CompanyEvidence { return CompanyEvidence{French: &c} }
	old := now.AddDate(-10, 0, 0)
	cases := []struct {
		name    string
		ev      Evidence
		state   State
		code    string
		penalty int
	}{
		{"bad checksum", Evidence{Legal: legal.Facts{InvalidFR: []string{"123456789"}}}, Hit, "siret_invalid_checksum", 25},
		{"register silent", Evidence{Legal: base}, Unknown, "company_register_unavailable", 0},
		{"not found", Evidence{Legal: base, Company: co(registry.Company{})}, Hit, "siren_not_found", 25},
		{"ceased", Evidence{Legal: base, Company: co(registry.Company{Found: true, Names: []string{"ATELIER DUPONT"}})}, Hit, "company_ceased", 25},
		{"borrowed number", Evidence{Legal: base, Company: co(registry.Company{Found: true, Active: true, Names: []string{"DANONE"}, Created: old})}, Hit, "company_name_mismatch", 20},
		{"recent company", Evidence{Legal: base, Company: co(registry.Company{Found: true, Active: true, Names: []string{"ATELIER DUPONT"}, Created: now.AddDate(0, -2, 0)})}, Hit, "company_recent", 5},
		{"verified", Evidence{Legal: base, Company: co(registry.Company{Found: true, Active: true, Names: []string{"ATELIER DUPONT"}, Created: old})}, Clear, "company_verified", 0},
		{"vat invalid", Evidence{Legal: legal.Facts{VAT: []string{"NL1"}}, Company: CompanyEvidence{VATValid: &no}}, Hit, "vat_invalid", 20},
		{"vat valid", Evidence{Legal: legal.Facts{VAT: []string{"NL1"}}, Company: CompanyEvidence{VATValid: &yes}}, Clear, "vat_verified", 0},
		{"vies down", Evidence{Legal: legal.Facts{VAT: []string{"NL1"}}}, Unknown, "vat_service_unavailable", 0},
		{"kvk only", Evidence{Legal: legal.Facts{KVK: []string{"12345678"}}}, Unknown, "identifier_not_verifiable", 0},
		{"nothing", Evidence{}, Unknown, "no_identifier", 0},
	}
	for _, c := range cases {
		c.ev.Now = now
		expect(t, c.name, CompanyID(c.ev), c.state, c.code, c.penalty)
	}
}

func TestRegistrantMismatch(t *testing.T) {
	reg := func(country string, names ...string) *rdap.Info {
		return &rdap.Info{Registrant: &rdap.Registrant{Country: country, Names: names}}
	}
	expect(t, "hidden", RegistrantMismatch(Evidence{RDAP: &rdap.Info{}}), Unknown, "registrant_not_published", 0)
	expect(t, "country", RegistrantMismatch(Evidence{RDAP: reg("CN", "X"), Legal: legal.Facts{Country: "FR", CompanyName: "X"}}), Hit, "registrant_country_mismatch", 10)
	expect(t, "name", RegistrantMismatch(Evidence{RDAP: reg("FR", "Agence Web"), Legal: legal.Facts{Country: "FR", CompanyName: "Atelier Dupont"}}), Hit, "registrant_name_mismatch", 5)
	expect(t, "match", RegistrantMismatch(Evidence{RDAP: reg("FR", "ATELIER DUPONT SARL"), Legal: legal.Facts{Country: "FR", CompanyName: "Atelier Dupont"}}), Clear, "registrant_matches", 0)
	expect(t, "nothing to compare", RegistrantMismatch(Evidence{RDAP: reg("FR"), Legal: legal.Facts{}}), Unknown, "registrant_not_comparable", 0)
}

func TestContactEmail(t *testing.T) {
	s := pages(map[site.Kind]string{site.Home: "x"})
	with := legal.Facts{Emails: []string{"info@shop.fr"}}
	mail := func(o mailcheck.Outcome, probed bool) MailEvidence {
		return MailEvidence{Checked: true, Outcome: o, Probed: probed}
	}
	expect(t, "unreachable", ContactEmail(Evidence{}), Unknown, "site_unreachable", 0)
	expect(t, "none", ContactEmail(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x", site.Contact: "Écrivez-nous."})}), Hit, "no_contact_email", 10)
	// Only the home page was read: the absence of an address is not a finding.
	expect(t, "nothing read", ContactEmail(Evidence{Snapshot: s}), Unknown, "contact_pages_not_found", 0)
	expect(t, "no phone", NoPhone(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x", site.Legal: "Bienvenue."})}), Hit, "no_phone", 5)
	expect(t, "no phone, nothing read", NoPhone(Evidence{Snapshot: s}), Unknown, "contact_pages_not_found", 0)
	expect(t, "unchecked", ContactEmail(Evidence{Snapshot: s, Legal: with}), Unknown, "email_not_checked", 0)
	expect(t, "dead domain", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.NoMailDomain, false)}), Hit, "email_domain_no_mail", 30)
	expect(t, "rejected", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.Rejected, true)}), Hit, "mailbox_rejected", 30)
	expect(t, "accepted", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.Deliverable, true)}), Clear, "mailbox_accepted", 0)
	expect(t, "dns only", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.Deliverable, false)}), Clear, "email_domain_ok", 0)
	expect(t, "catch-all", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.CatchAll, true)}), Clear, "email_domain_ok", 0)
	expect(t, "greylisted", ContactEmail(Evidence{Snapshot: s, Legal: with, Mail: mail(mailcheck.Inconclusive, true)}), Unknown, "email_check_inconclusive", 0)
}

func TestReturnsAndShipping(t *testing.T) {
	hits := []string{
		"L'adresse de retour vous sera communiquée par e-mail après votre demande.",
		"Contactez-nous pour obtenir l'adresse de retour.",
		"Les retours sont à vos frais et doivent être renvoyés vers notre entrepôt en Chine.",
		"Nous pouvons vous proposer un remboursement partiel si vous gardez l'article.",
		"The return address will be provided by email on request.",
	}
	for _, text := range hits {
		expect(t, text, Returns(Evidence{Snapshot: pages(map[site.Kind]string{site.Returns: text})}), Hit, "returns_impractical", 15)
	}
	ok := "Vous disposez de 14 jours. Adresse de retour : 1 rue de l'Exemple, 69002 Lyon. Remboursement intégral."
	expect(t, "normal", Returns(Evidence{Snapshot: pages(map[site.Kind]string{site.Returns: ok})}), Clear, "returns_policy_ok", 0)
	// "Partial refund" in honest terms: loyalty points, items returned damaged.
	for _, text := range []string{
		"En cas de retour ou de remboursement partiel d'une commande, seuls les points correspondant au montant conservé seront maintenus.",
		"Les produits retournés portés ou abîmés pourront faire l'objet d'un refus de remboursement ou d'un remboursement partiel, selon leur état.",
	} {
		expect(t, text, Returns(Evidence{Snapshot: pages(map[site.Kind]string{site.Terms: text})}), Clear, "returns_policy_ok", 0)
	}
	expect(t, "no page", Returns(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x"})}), Unknown, "no_returns_policy_found", 0)
	expect(t, "unreachable", Returns(Evidence{}), Unknown, "site_unreachable", 0)

	ship := func(text string) Evidence {
		return Evidence{Domain: "shop.fr", Snapshot: pages(map[site.Kind]string{site.Shipping: text})}
	}
	expect(t, "asia", ShippingOrigin(ship("Nos articles sont expédiés depuis nos entrepôts en Asie.")), Hit, "ships_from_asia", 15)
	expect(t, "asia en", ShippingOrigin(ship("All orders ship from our warehouse in China.")), Hit, "ships_from_asia", 15)
	expect(t, "customs", ShippingOrigin(ship("Des frais de douane peuvent s'appliquer à la livraison.")), Hit, "customs_duties_mentioned", 5)
	expect(t, "normal", ShippingOrigin(ship("Expédié depuis Lyon par Colissimo sous 48 h.")), Clear, "shipping_ok", 0)
	expect(t, "outside EU", ShippingOrigin(ship("Selon la disponibilité, un colis peut être expédié depuis un entrepôt situé en dehors de l'Union européenne.")), Hit, "ships_from_outside_eu", 10)
	// Customs duties for deliveries abroad are ordinary.
	for _, text := range []string{
		"Pour les livraisons hors Union européenne, des droits de douane ou frais d'importation peuvent être dus.",
		"Pour les produits expédiés vers la Suisse et le Royaume-Uni, nous prenons à notre charge les éventuels droits de douane.",
		"Sélectionnez le bon pays de livraison pour connaître les taxes, droits de douane et frais de livraison applicables.",
	} {
		expect(t, text, ShippingOrigin(ship(text)), Clear, "shipping_ok", 0)
	}
	// "Chine" as a destination or a product origin must not trigger S9.
	expect(t, "porcelain", ShippingOrigin(ship("Livraison en France. Nos tasses en porcelaine de Limoges.")), Clear, "shipping_ok", 0)
	expect(t, "no page", ShippingOrigin(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x"})}), Unknown, "no_shipping_policy_found", 0)
}

func TestClosingStoryAndLegalEntity(t *testing.T) {
	for _, text := range []string{"Après 25 ans, nous fermons nos portes. Tout doit disparaître !", "Liquidation totale avant fermeture", "STORE CLOSING — everything must go"} {
		expect(t, text, ClosingStory(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: text})}), Hit, "closing_down_story", 15)
	}
	expect(t, "normal", ClosingStory(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "Fermeture annuelle du 1er au 15 août. Soldes d'été."})}), Clear, "no_closing_story", 0)

	named := legal.Facts{CompanyName: "Atelier Dupont SARL", SIREN: []string{"732829320"}}
	expect(t, "no notice", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x", site.Shipping: "Livraison en 48 h."})}), Hit, "no_legal_notice", 25)
	// A storefront of which only the home page could be read is not a shop without a legal notice.
	expect(t, "home only", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Home: "x"})}), Unknown, "site_pages_not_found", 0)
	expect(t, "legal form", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Legal: "x"}), Legal: legal.Facts{EntityHint: "Thomann GmbH"}}), Clear, "legal_entity_named", 0)
	expect(t, "placeholder", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Legal: "x"}), Legal: legal.Facts{Placeholder: true}}), Hit, "legal_notice_placeholder", 25)
	expect(t, "anonymous", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Legal: "Bienvenue."})}), Hit, "no_legal_entity", 25)
	expect(t, "named", NoLegalEntity(Evidence{Snapshot: pages(map[site.Kind]string{site.Legal: "x"}), Legal: named}), Clear, "legal_entity_named", 0)
	expect(t, "unreachable", NoLegalEntity(Evidence{}), Unknown, "site_unreachable", 0)
}

func TestKnownNetwork(t *testing.T) {
	list, err := networks.Parse([]byte(`{"version":1,"networks":[{"id":"n","source":"s","registration_numbers":["12345678"],"email_domains":["hub.example"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := pages(map[site.Kind]string{site.Home: "x"})
	expect(t, "number", KnownNetwork(Evidence{Domain: "shop.fr", Snapshot: s, Networks: list, Legal: legal.Facts{KVK: []string{"12345678"}}}), Hit, "known_network", 25)
	expect(t, "shared mailbox domain", KnownNetwork(Evidence{Domain: "shop.fr", Snapshot: s, Networks: list, Legal: legal.Facts{Emails: []string{"a@hub.example"}}}), Hit, "known_network", 25)
	expect(t, "no match", KnownNetwork(Evidence{Domain: "shop.fr", Snapshot: s, Networks: list, Legal: legal.Facts{Emails: []string{"a@shop.fr"}}}), Clear, "no_known_network", 0)
	expect(t, "no list", KnownNetwork(Evidence{Domain: "shop.fr", Snapshot: s}), Clear, "no_network_list", 0)

	multi := pages(map[site.Kind]string{site.Home: "x"})
	multi.Hreflangs = []string{"fr", "fr-BE", "da", "pl", "x-default"}
	young := &rdap.Info{Registered: now.AddDate(0, -4, 0)}
	expect(t, "young multi-country", KnownNetwork(Evidence{Now: now, Domain: "shop.fr", Snapshot: multi, RDAP: young}), Hit, "young_multi_country_shop", 5)
	oldShop := &rdap.Info{Registered: now.AddDate(-8, 0, 0)}
	expect(t, "old multi-country", KnownNetwork(Evidence{Now: now, Domain: "shop.fr", Snapshot: multi, RDAP: oldShop}), Clear, "no_network_list", 0)
}

func TestCatalogueFreshness(t *testing.T) {
	story := pages(map[site.Kind]string{site.Home: "Maison familiale depuis 1987."})
	plain := pages(map[site.Kind]string{site.Home: "Bienvenue."})
	fresh := &products.Stats{Sampled: 40, Oldest: now.AddDate(0, 0, -30)}
	expect(t, "new catalogue, old story", CatalogueFreshness(Evidence{Now: now, Snapshot: story, Products: fresh}), Hit, "new_catalogue_old_story", 10)
	expect(t, "new shop, no story", CatalogueFreshness(Evidence{Now: now, Snapshot: plain, Products: fresh}), Clear, "catalogue_age_ok", 0)
	expect(t, "old catalogue", CatalogueFreshness(Evidence{Now: now, Snapshot: story, Products: &products.Stats{Sampled: 40, Oldest: now.AddDate(-3, 0, 0)}}), Clear, "catalogue_age_ok", 0)
	expect(t, "full page", CatalogueFreshness(Evidence{Now: now, Snapshot: story, Products: &products.Stats{Sampled: 100, Oldest: now.AddDate(0, 0, -30)}}), Unknown, "catalogue_larger_than_sample", 0)
	expect(t, "no feed", CatalogueFreshness(Evidence{Now: now, Snapshot: story}), Unknown, "no_product_dates", 0)
}

func TestAllReturnsEverySignalOnce(t *testing.T) {
	seen := map[string]bool{}
	total := 0
	for _, r := range All(Evidence{Now: now}) {
		if seen[r.ID] {
			t.Errorf("duplicate %s", r.ID)
		}
		seen[r.ID] = true
		total += r.Weight
		if r.State != Unknown {
			t.Errorf("%s: with no evidence every signal must be unknown, got %s", r.ID, r.State)
		}
	}
	if len(seen) != 14 || total != 265 {
		t.Errorf("%d signals, total weight %d", len(seen), total)
	}
}

func TestMergeLetsAModelOnlyAddSuspicion(t *testing.T) {
	base := []Result{
		{ID: "S2", State: Unknown, Code: "entity_country_unknown", Weight: 20},
		{ID: "S8", State: Clear, Code: "returns_policy_ok", Weight: 15},
		{ID: "S9", State: Hit, Penalty: 5, Code: "customs_duties_mentioned", Weight: 10},
		{ID: "S10", State: Hit, Penalty: 15, Code: "closing_down_story", Weight: 15},
		{ID: "S13", State: Hit, Penalty: 25, Code: "no_legal_entity", Weight: 25},
	}
	enriched := []Result{
		{ID: "S2", State: Clear, Code: "entity_in_france", Weight: 20},                        // unknown -> clear: refused
		{ID: "S8", State: Hit, Penalty: 15, Code: "returns_impractical", Weight: 15},          // clear -> hit: kept
		{ID: "S9", State: Hit, Penalty: 10, Code: "ships_from_asia", Weight: 10},              // heavier hit: kept
		{ID: "S10", State: Clear, Code: "no_closing_story", Weight: 15},                       // hit -> clear: refused
		{ID: "S13", State: Hit, Penalty: 5, Code: "no_legal_entity", Weight: 25, Params: nil}, // lighter hit: refused
	}
	got := Merge(base, enriched, map[string]bool{"S8": true})
	want := []string{"entity_country_unknown", "returns_impractical", "ships_from_asia", "closing_down_story", "no_legal_entity"}
	for i, w := range want {
		if got[i].Code != w {
			t.Errorf("%s: got %s, want %s", got[i].ID, got[i].Code, w)
		}
	}
	if got[4].Penalty != 25 {
		t.Errorf("a model lowered a penalty: %+v", got[4])
	}
	if got[1].Params["probable"] != true || got[2].Params["probable"] != nil {
		t.Errorf("probable label: %v / %v", got[1].Params, got[2].Params)
	}
	if base[1].State != Clear {
		t.Error("Merge changed its input")
	}
	// A result list of another shape is ignored whole.
	if out := Merge(base, enriched[:2], nil); out[1].State != Clear {
		t.Error("mismatched lists must leave the rule-based results")
	}
}

// With no list, S11 has nothing to say: it must not weigh on the coverage,
// either way.
func TestSignalsWithNothingToSayCarryNoWeight(t *testing.T) {
	s := pages(map[site.Kind]string{site.Home: "x"})
	if r := KnownNetwork(Evidence{Domain: "shop.fr", Snapshot: s}); r.Weight != 0 {
		t.Errorf("S11 without a list: weight %d", r.Weight)
	}
	if r := DeceptiveLocality(Evidence{Domain: "shop.de", Snapshot: s}); r.Weight != 0 || r.Code != "not_french_presentation" {
		t.Errorf("S2 on a shop that is not presented as French: %+v", r)
	}
}

// In a language the patterns do not know, finding nothing is not a finding.
func TestUnreadLanguagesAreUnknownNotClear(t *testing.T) {
	s := pages(map[site.Kind]string{site.Home: "Po trzydziestu latach zamykamy nasz sklep na zawsze i wszystko jest przecenione.",
		site.Returns:  "Możesz zwrócić zamówienie w ciągu czternastu dni. Adres zwrotu zostanie przesłany przez nasz dział obsługi.",
		site.Shipping: "Wysyłamy paczki z naszego magazynu, a dostawa trwa do czterech dni roboczych."})
	s.Lang = "pl-PL"
	ev := Evidence{Domain: "shop.com", Snapshot: s}
	expect(t, "returns", Returns(ev), Unknown, "language_not_supported", 0)
	expect(t, "shipping", ShippingOrigin(ev), Unknown, "language_not_supported", 0)
	expect(t, "closing", ClosingStory(ev), Unknown, "language_not_supported", 0)

	// A model answer still counts: it reads any language.
	ev.Model = ModelEvidence{ReturnAddressOnRequest: true, ShipsFromAsia: true, ClosingStory: true}
	expect(t, "returns, model", Returns(ev), Hit, "returns_impractical", 15)
	expect(t, "shipping, model", ShippingOrigin(ev), Hit, "ships_from_asia", 15)
	expect(t, "closing, model", ClosingStory(ev), Hit, "closing_down_story", 15)

	// With no declared language and a text too short to tell, the patterns
	// are trusted as before.
	short := pages(map[site.Kind]string{site.Home: "Witamy", site.Returns: "Zwrot 14 dni."})
	expect(t, "short text, nothing declared", Returns(Evidence{Domain: "shop.com", Snapshot: short}), Clear, "returns_policy_ok", 0)
}

// The wording S8, S9 and S10 look for, in each language read.
func TestPatternsInEveryLanguageRead(t *testing.T) {
	type sample struct{ closing, onRequest, toAsia, fromAsia, outsideEU, partial string }
	samples := map[string]sample{
		"de": {"Geschäftsaufgabe: alles muss raus", "Die Rücksendeadresse wird Ihnen per E-Mail mitgeteilt.", "Die Ware muss an unser Lager in China zurückgesendet werden.",
			"Unsere Artikel werden aus unserem Lager in China versendet.", "Die Ware wird von außerhalb der Europäischen Union verschickt.", "Wir bieten eine Teilerstattung an, wenn Sie den Artikel behalten."},
		"it": {"Chiusura definitiva: liquidazione totale", "L'indirizzo per il reso ti verrà comunicato via e-mail.", "Il reso deve essere spedito al nostro centro in Cina.",
			"I nostri articoli sono spediti dal nostro magazzino in Cina.", "Gli articoli sono spediti da fuori dall'Unione europea.", "Offriamo un rimborso parziale se decidi di tenere l'articolo."},
		"es": {"Cierre definitivo: liquidación total", "La dirección de devolución se le comunicará por correo electrónico.", "Los artículos deben devolverse a nuestro centro en China.",
			"Nuestros productos se envían desde nuestro almacén en China.", "Los pedidos son enviados desde fuera de la Unión Europea.", "Ofrecemos un reembolso parcial si decides quedarte con el artículo."},
		"nl": {"Opheffingsuitverkoop: alles moet weg", "Het retouradres ontvang je per e-mail van onze klantenservice.", "Het pakket moet je terugsturen naar ons magazijn in China.",
			"Onze artikelen worden verzonden vanuit ons magazijn in China.", "Bestellingen worden verzonden van buiten de Europese Unie.", "Wij bieden een gedeeltelijke terugbetaling als je het artikel wilt houden."},
	}
	for lang, x := range samples {
		for name, c := range map[string]struct {
			re   *regexp.Regexp
			text string
		}{"closing": {reClosing, x.closing}, "on request": {reReturnOnRequest, x.onRequest}, "to Asia": {reReturnAsia, x.toAsia},
			"from Asia": {reShipsFromAsia, x.fromAsia}, "outside EU": {reShipsFromOutsideEU, x.outsideEU}, "partial": {rePartialRefund, x.partial}} {
			if !c.re.MatchString(c.text) {
				t.Errorf("%s, %s: %q not recognised", lang, name, c.text)
			}
		}
	}
	// Ordinary wording in the same languages raises nothing.
	for _, honest := range []string{
		"Senden Sie die Ware an unsere Anschrift in Leipzig zurück. Wir versenden mit DHL aus unserem Lager in Leipzig.",
		"Invia il pacco al nostro laboratorio di Faenza. Spediamo con corriere espresso dal nostro laboratorio.",
		"Envía el paquete a nuestra almazara de Jaén. Enviamos con mensajería urgente desde nuestra almazara.",
		"Stuur het pakket naar ons magazijn in Utrecht. Wij verzenden met PostNL vanuit ons magazijn in Utrecht.",
	} {
		for name, re := range map[string]*regexp.Regexp{"closing": reClosing, "on request": reReturnOnRequest, "to Asia": reReturnAsia, "from Asia": reShipsFromAsia, "outside EU": reShipsFromOutsideEU, "partial": rePartialRefund} {
			if re.MatchString(honest) {
				t.Errorf("%s matched honest wording: %q", name, honest)
			}
		}
	}
}

func TestVATHeldByAnotherCompany(t *testing.T) {
	yes := true
	f := legal.Facts{VAT: []string{"NL1"}, CompanyName: "Tuin Fixture B.V."}
	expect(t, "another holder", CompanyID(Evidence{Legal: f, Company: CompanyEvidence{VATValid: &yes, VATName: "Bouwbedrijf Voorbeeld Holding B.V."}}), Hit, "vat_name_mismatch", 20)
	expect(t, "same holder", CompanyID(Evidence{Legal: f, Company: CompanyEvidence{VATValid: &yes, VATName: "TUIN FIXTURE BV"}}), Clear, "vat_verified", 0)
	expect(t, "holder not published", CompanyID(Evidence{Legal: f, Company: CompanyEvidence{VATValid: &yes}}), Clear, "vat_verified", 0)
	expect(t, "no name on the site", CompanyID(Evidence{Legal: legal.Facts{VAT: []string{"NL1"}}, Company: CompanyEvidence{VATValid: &yes, VATName: "Anything B.V."}}), Clear, "vat_verified", 0)
}

func TestMandatoryMentionsOnAFrenchShop(t *testing.T) {
	named := legal.Facts{CompanyName: "Outlet Exemple SAS"}
	thin := map[site.Kind]string{
		site.Legal:   "Ce site est exploité par Outlet Exemple SAS. Le contenu du site est protégé par le droit d'auteur.",
		site.Returns: "Vous pouvez nous retourner un article dans les quatorze jours suivant sa réception.",
	}
	r := NoLegalEntity(Evidence{Domain: "outlet.example.fr", Snapshot: pages(thin), Legal: named})
	expect(t, "nothing the law requires", r, Hit, "legal_mentions_missing", 10)
	if got, _ := r.Params["missing"].([]string); len(got) != 4 {
		t.Errorf("missing = %v", r.Params["missing"])
	}

	// Two of the four are there: honest small shops forget as much.
	some := map[site.Kind]string{
		site.Legal: "Ce site est exploité par Outlet Exemple SAS, RCS Lyon 123 456 782. Hébergeur : Exemple Hosting SAS.",
	}
	expect(t, "half of them", NoLegalEntity(Evidence{Domain: "outlet.example.fr", Snapshot: pages(some), Legal: named}), Clear, "legal_entity_named", 0)

	// The question is asked of a French presentation only, and in French.
	expect(t, "a .com in English", NoLegalEntity(Evidence{Domain: "outlet.example.com",
		Snapshot: pages(map[site.Kind]string{site.Legal: "This website is operated by Outlet Example Ltd and the content of the site is protected."}), Legal: named}),
		Clear, "legal_entity_named", 0)
	expect(t, "a .fr written in English", NoLegalEntity(Evidence{Domain: "outlet.example.fr",
		Snapshot: pages(map[site.Kind]string{site.Legal: "This website is operated by Outlet Example Ltd and the content of the site is protected by the law."}), Legal: named}),
		Clear, "legal_entity_named", 0)
	// A number found on the page stands for the registration statement.
	withNumber := named
	withNumber.SIREN = []string{"123456782"}
	r = NoLegalEntity(Evidence{Domain: "outlet.example.fr", Snapshot: pages(thin), Legal: withNumber})
	if got, _ := r.Params["missing"].([]string); len(got) != 3 || got[0] != "host" {
		t.Errorf("missing = %v", r.Params["missing"])
	}
}

func TestBrandGoods(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	young := &rdap.Info{Registered: now.AddDate(0, -1, 0)}
	old := &rdap.Info{Registered: now.AddDate(-8, 0, 0)}
	named := legal.Facts{CompanyName: "Exemple SARL", SIREN: []string{"900000017"}}
	notice := map[site.Kind]string{site.Home: "Accueil", site.Legal: "Mentions légales. Exemple SARL, SIREN 900 000 017, 1 rue de l'Exemple, 75001 Paris."}
	shop := func(platform string, info *rdap.Info, facts legal.Facts, texts map[site.Kind]string, st *products.Stats) Evidence {
		snap := pages(texts)
		snap.Platform = platform
		return Evidence{Now: now, Domain: "boutique-fixture.com", Snapshot: snap, RDAP: info, Legal: facts, Products: st}
	}
	many := &products.Stats{Sampled: 40, Named: 40, Brands: map[string]int{"Golden Goose": 9, "Isabel Marant": 12, "Moncler": 2, "Zadig & Voltaire": 5}}
	one := &products.Stats{Sampled: 40, Named: 40, Brands: map[string]int{"Nike": 1}}
	single := &products.Stats{Sampled: 12, Named: 12, Brands: map[string]int{"Moncler": 10}}
	none := &products.Stats{Sampled: 40, Named: 40}

	r := BrandGoods(shop("shopify", young, named, notice, many))
	expect(t, "several brands, young domain", r, Hit, "brand_goods_unverified_seller", 20)
	if got, _ := r.Params["brands"].([]string); len(got) != 3 || got[0] != "Isabel Marant" || got[1] != "Golden Goose" {
		t.Errorf("brands shown = %v", r.Params["brands"])
	}
	expect(t, "several brands, nobody named", BrandGoods(shop("shopify", old, legal.Facts{}, map[site.Kind]string{site.Home: "Accueil", site.Contact: strings.Repeat("Contactez-nous par le formulaire. ", 5)}, many)), Hit, "brand_goods_unverified_seller", 20)
	expect(t, "one brand outlet", BrandGoods(shop("shopify", young, named, notice, single)), Hit, "brand_goods_unverified_seller", 20)
	expect(t, "identified seller on an old domain", BrandGoods(shop("shopify", old, named, notice, many)), Clear, "brand_goods_identified_seller", 0)
	expect(t, "one article of a brand", BrandGoods(shop("shopify", young, named, notice, one)), Clear, "no_counterfeited_brand", 0)
	expect(t, "no brand", BrandGoods(shop("shopify", young, named, notice, none)), Clear, "no_counterfeited_brand", 0)
	expect(t, "feed did not answer", BrandGoods(shop("shopify", young, named, notice, nil)), Unknown, "no_product_titles", 0)
	if r := BrandGoods(shop("", young, named, notice, &products.Stats{Sampled: 9})); r.State != Clear || r.Weight != 0 || r.Code != "no_article_list" {
		t.Errorf("a shop with no list of articles: %+v", r)
	}
	expect(t, "unreachable", BrandGoods(Evidence{Now: now}), Unknown, "site_unreachable", 0)
}

func TestWithArticle(t *testing.T) {
	base := func(s1, s13 Result, s15 Result) []Result {
		return []Result{s1, clear("S5", 20, "discounts_ok"), s13, s15}
	}
	youngS1 := hit("S1", 30, 30, "domain_age_lt_6m", nil)
	oldS1 := clear("S1", 30, "domain_age_ok")
	namedS13 := clear("S13", 25, "legal_entity_named")
	nobodyS13 := hit("S13", 25, 25, "no_legal_notice", nil)
	weakS13 := hit("S13", 25, 10, "legal_mentions_missing", nil)
	na := notApplicable("S15", "no_article_list")

	in := base(youngS1, namedS13, na)
	out, changed := WithArticle(in, []string{"Zadig & Voltaire"})
	if !changed || out[3].State != Hit || out[3].Code != "brand_article_unverified_seller" || out[3].Weight != 20 || out[3].Penalty != 20 {
		t.Errorf("young domain: %+v", out[3])
	}
	if in[3].State != Clear {
		t.Error("the input was modified")
	}
	if out, changed := WithArticle(base(oldS1, nobodyS13, unknown("S15", 20, "no_product_titles")), []string{"Nike"}); !changed || out[3].State != Hit {
		t.Errorf("nobody named: %+v", out[3])
	}
	for name, results := range map[string][]Result{
		"identified seller":       base(oldS1, namedS13, na),
		"mentions missing only":   base(oldS1, weakS13, na),
		"already found":           base(youngS1, namedS13, hit("S15", 20, 20, "brand_goods_unverified_seller", nil)),
		"site not read":           base(youngS1, namedS13, unknown("S15", 20, "site_unreachable")),
		"no S15 in an old report": {youngS1, namedS13},
	} {
		if _, changed := WithArticle(results, []string{"Nike"}); changed {
			t.Errorf("%s: the article should add nothing", name)
		}
	}
	if _, changed := WithArticle(in, nil); changed {
		t.Error("no brand named should add nothing")
	}
}
