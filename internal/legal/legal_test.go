package legal

import (
	"reflect"
	"strings"
	"testing"
)

const dutchNotice = `Mentions Légales
Dernière mise à jour : 23 août 2026
Éditeur du site
Le site boutique-fixture.fr est édité et exploité par : Exemple Trading , exerçant sous le nom commercial Claire Fixture
Numéro d'immatriculation au registre du commerce néerlandais (Kamer van Koophandel, KVK) : 12345678
Siège : Voorbeeldstraat 1, Amsterdam, Hollande-Septentrionale, 1000 AA, Pays-Bas
Adresse électronique : info@boutique-fixture.fr
Hébergement
Shopify International Limited, Dublin 4, Irlande
Activité
Vêtements vendus à des consommateurs situés en France, Royaume-Uni, États-Unis, Italie et Espagne.`

const frenchNotice = `Mentions légales
Le site est édité par la société Atelier Dupont SARL au capital de 10 000 euros
Siège social : 12 rue de la République, 69002 Lyon, France
RCS Lyon 732 829 320 - SIRET : 732 829 320 00074
N° TVA intracommunautaire : FR44732829320
Téléphone : 04 72 00 00 00 - contact@atelier-dupont.fr`

func TestDutchNotice(t *testing.T) {
	f := Extract(dutchNotice)
	if f.CompanyName != "Exemple Trading" {
		t.Errorf("CompanyName = %q", f.CompanyName)
	}
	if f.Country != "NL" {
		t.Errorf("Country = %q (shipping-country list must not win)", f.Country)
	}
	if !reflect.DeepEqual(f.KVK, []string{"12345678"}) {
		t.Errorf("KVK = %v", f.KVK)
	}
	if !reflect.DeepEqual(f.Emails, []string{"info@boutique-fixture.fr"}) {
		t.Errorf("Emails = %v", f.Emails)
	}
	if len(f.Phones) != 0 {
		t.Errorf("Phones = %v, the KVK number is not a phone", f.Phones)
	}
	if len(f.SIREN)+len(f.SIRET)+len(f.InvalidFR) != 0 {
		t.Errorf("no French identifier expected: %+v", f)
	}
	if !f.HasEntity() || f.Placeholder {
		t.Errorf("HasEntity=%v Placeholder=%v", f.HasEntity(), f.Placeholder)
	}
}

func TestFrenchNotice(t *testing.T) {
	f := Extract(frenchNotice)
	if f.CompanyName != "Atelier Dupont SARL" {
		t.Errorf("CompanyName = %q", f.CompanyName)
	}
	if f.Country != "FR" {
		t.Errorf("Country = %q", f.Country)
	}
	if !reflect.DeepEqual(f.SIREN, []string{"732829320"}) || !reflect.DeepEqual(f.SIRET, []string{"73282932000074"}) {
		t.Errorf("SIREN=%v SIRET=%v", f.SIREN, f.SIRET)
	}
	if !reflect.DeepEqual(f.VAT, []string{"FR44732829320"}) {
		t.Errorf("VAT = %v", f.VAT)
	}
	if !reflect.DeepEqual(f.Phones, []string{"0472000000"}) {
		t.Errorf("Phones = %v", f.Phones)
	}
}

func TestInvalidFrenchIdentifier(t *testing.T) {
	f := Extract("SIRET : 123 456 789 00012 — Siège : Paris, France")
	if !reflect.DeepEqual(f.InvalidFR, []string{"12345678900012"}) || len(f.SIRET) != 0 {
		t.Errorf("InvalidFR=%v SIRET=%v", f.InvalidFR, f.SIRET)
	}
}

func TestPlaceholderAndEmpty(t *testing.T) {
	if f := Extract("Raison sociale : [Insérer le nom de la société]\nAdresse : [votre adresse]"); !f.Placeholder {
		t.Error("placeholder not detected")
	}
	f := Extract("Bienvenue sur notre boutique. Livraison rapide en France.")
	if f.HasEntity() || f.Country != "" {
		t.Errorf("nothing should be found: %+v", f)
	}
}

func TestOtherCountriesAndPhones(t *testing.T) {
	f := Extract("Company name: Bright Star Trading Limited\nRegistered office: Unit 5, 12 Nathan Road, Kowloon, Hong Kong\nTel: +852 5555 1234")
	if f.Country != "HK" || f.CompanyName != "Bright Star Trading Limited" {
		t.Errorf("Country=%q Name=%q", f.Country, f.CompanyName)
	}
	if !reflect.DeepEqual(f.Phones, []string{"+85255551234"}) {
		t.Errorf("Phones = %v", f.Phones)
	}
	if got := CountriesMentioned("Livraison en France, Belgique et Suisse depuis la Chine"); !reflect.DeepEqual(got, []string{"BE", "CH", "CN", "FR"}) {
		t.Errorf("CountriesMentioned = %v", got)
	}
}

func TestLuhn(t *testing.T) {
	for s, want := range map[string]bool{"732829320": true, "552032534": true, "123456789": false, "73282932": false, "73282932a": false} {
		if got := ValidSIREN(s); got != want {
			t.Errorf("ValidSIREN(%s) = %v", s, got)
		}
	}
}

func FuzzExtract(f *testing.F) {
	f.Add(dutchNotice)
	f.Add(frenchNotice)
	f.Add("SIRET : 0000 [insert]")
	f.Fuzz(func(t *testing.T, in string) {
		got := Extract(in)
		for _, s := range got.SIREN {
			if !ValidSIREN(s) {
				t.Fatalf("invalid SIREN returned: %q", s)
			}
		}
		if len([]rune(got.CompanyName)) > 80 || strings.Contains(got.CompanyName, "\n") {
			t.Fatalf("bad company name %q", got.CompanyName)
		}
	})
}

func TestOtherLanguages(t *testing.T) {
	de := Extract("Anbieterkennzeichnung\nThomann GmbH\nHans-Thomann-Straße 1\n96138 Burgebrach\nDeutschland\nUmsatzsteuer-Identifikationsnummer gemäß § 27a Umsatzsteuergesetz: DE 257375233\nHandelsregister-Nummer: HRB 5862\nWEEE-Reg.-Nr.: DE 18280160")
	if de.EntityHint != "Thomann GmbH" || len(de.VAT) != 1 || de.VAT[0] != "DE257375233" || len(de.OtherIDs) != 1 || de.Country != "DE" || !de.HasEntity() {
		t.Errorf("German notice: %+v", de)
	}
	it := Extract("Calzature Rossi S.r.l. - Sede legale: Via Roma 1, 20121 Milano, Italia - P.IVA 01234567890")
	if it.EntityHint != "Calzature Rossi S.r.l." || len(it.VAT) != 1 || it.VAT[0] != "IT01234567890" || it.Country != "IT" {
		t.Errorf("Italian notice: %+v", it)
	}
	lu := Extract("Vous contractez avec Amazon EU S.à r.l., 38 avenue John F. Kennedy, L-1855 Luxembourg.")
	if lu.EntityHint != "Amazon EU S.à r.l." {
		t.Errorf("Luxembourg entity: %+v", lu)
	}
	// A legal form needs a name in front of it, and ordinary prose has none.
	for _, text := range []string{"Livraison gratuite dès 50 € d'achat. Retours sous 30 jours.", "nos produits sont garantis, satisfait ou remboursé", "Bienvenue."} {
		if f := Extract(text); f.HasEntity() {
			t.Errorf("%q: unexpected entity %+v", text, f)
		}
	}
	// The name found by its legal form is never used as the company name.
	if de.CompanyName != "" {
		t.Errorf("EntityHint leaked into CompanyName: %q", de.CompanyName)
	}
	var f Facts
	f.AddContacts("Service client : 01 23 45 67 89 — bonjour@atelier.example.fr")
	if len(f.Phones) != 1 || len(f.Emails) != 1 || f.HasEntity() {
		t.Errorf("AddContacts: %+v", f)
	}
}

// A notice that names only the companies serving the shop names no seller.
func TestServiceProvidersAreNotTheSeller(t *testing.T) {
	for _, text := range []string{
		"Ce site est hébergé par Shopify Inc., 151 O'Connor Street, Ottawa, Canada.",
		"Hébergeur : OVH SAS, 2 rue Kellermann, 59100 Roubaix, RCS Lille 424 761 419, contact abuse@ovh.net, tél. 09 72 10 10 07",
		"This website is hosted by Example Cloud Ltd, registered number 01234567, United Kingdom.",
		"Les paiements sont traités par Stripe Payments Europe Limited, Dublin, Irlande.",
		"Shopify International Limited fournit la plateforme.",
	} {
		f := Extract(text)
		if f.HasEntity() || len(f.Emails) > 0 || len(f.Phones) > 0 || f.Country != "" {
			t.Errorf("%q: taken for the seller: %+v", text, f)
		}
	}
}

func TestTheSellerSurvivesNextToItsProviders(t *testing.T) {
	f := Extract("Le site est édité par la société Atelier Dupont SARL, SIREN 123 456 782, et hébergé par OVH SAS, RCS Lille 424 761 419.\n" +
		"Hébergement : Example Hosting SAS. Éditeur : contact@atelier-dupont.example, siège social à Lyon, France.")
	if f.CompanyName != "Atelier Dupont SARL" || !reflect.DeepEqual(f.SIREN, []string{"123456782"}) {
		t.Errorf("seller lost: %+v", f)
	}
	if !reflect.DeepEqual(f.Emails, []string{"contact@atelier-dupont.example"}) || f.Country != "FR" {
		t.Errorf("what follows the host on the same line was lost: %+v", f)
	}
	if got := Extract("Mentions : Google Fans SARL").EntityHint; got != "" {
		t.Errorf("a provider's name is no entity hint: %q", got)
	}
	if got := Extract("Vendu par Stripes et Compagnie SAS").EntityHint; got == "" {
		t.Error("a name that merely contains a provider's word must be kept whole-word only")
	}
}

func TestContactEmailPrefersTheShopsOwnDomain(t *testing.T) {
	f := Facts{Emails: []string{"agence@web-studio.example", "sav@mail.shop.example", "x@gmail.com"}}
	if got := f.ContactEmail("shop.example"); got != "sav@mail.shop.example" {
		t.Errorf("got %q", got)
	}
	if got := f.ContactEmail("other.example"); got != "agence@web-studio.example" {
		t.Errorf("got %q", got)
	}
	if got := (Facts{}).ContactEmail("shop.example"); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestEuropeanNumbers(t *testing.T) {
	f := Extract("Umsatzsteuer-ID: DE 123 456 789\nMomsnummer SE123456789001\nDIČ: CZ12345678\nCIF RO1234567\nALV-numero FI12345678")
	want := []string{"DE123456789", "SE123456789001", "CZ12345678", "RO1234567", "FI12345678"}
	if !reflect.DeepEqual(f.VAT, want) {
		t.Errorf("VAT: got %v, want %v", f.VAT, want)
	}
	// A French VAT number carries the SIREN.
	if f := Extract("TVA intracommunautaire : FR40 123456782"); !reflect.DeepEqual(f.SIREN, []string{"123456782"}) || f.Country != "FR" {
		t.Errorf("French VAT: %+v", f)
	}
	if f := Extract("TVA : FR40 123456789"); len(f.SIREN) != 0 {
		t.Errorf("a VAT number whose SIREN fails the checksum gives no SIREN: %+v", f)
	}
}

func TestNationalPhoneNumbersNeedALabel(t *testing.T) {
	for text, want := range map[string]string{
		"Telefon: 0341 1234567":    "03411234567",
		"Telefoon: 020 000 00 00":  "0200000000",
		"Tel. 030/123 45 67":       "0301234567",
		"Telefono: 0546 000000":    "0546000000",
		"Phone: 01904 000000":      "01904000000",
		"Téléphone : 02 000 00 00": "020000000",
	} {
		if f := Extract(text); len(f.Phones) != 1 || f.Phones[0] != want {
			t.Errorf("%q: got %v, want %s", text, f.Phones, want)
		}
	}
	for _, text := range []string{"Bestellnummer 0341 1234567", "IBAN 0200 0000 0000", "Tel: 012"} {
		if f := Extract(text); len(f.Phones) != 0 {
			t.Errorf("%q: read as a phone number: %v", text, f.Phones)
		}
	}
}

func TestStructuredDataFillsWhatThePatternsMissed(t *testing.T) {
	f := Extract("Papeterie Exemple est une boutique indépendante installée à Dijon.")
	f.AddStructured([]string{
		`not json`,
		`{"@context":"https://schema.org","@graph":[{"@type":"WebSite","name":"x","telephone":"+33 9 99 99 99 99"},
		  {"@type":["Organization","Store"],"name":"Papeterie","legalName":"Papeterie Exemple SARL","telephone":"+33 1 99 00 12 31",
		   "email":"mailto:Bonjour@papeterie.example","vatID":"FR40123456782","address":{"@type":"PostalAddress","addressCountry":"fr"}}]}`,
		`[{"@type":"Product","name":"Carnet","email":"other@elsewhere.example"}]`,
	})
	want := Facts{CompanyName: "Papeterie Exemple SARL", Country: "FR", SIREN: []string{"123456782"}, VAT: []string{"FR40123456782"},
		Emails: []string{"bonjour@papeterie.example"}, Phones: []string{"+33199001231"}}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("got  %+v\nwant %+v", f, want)
	}
}

func TestStructuredDataNeverOverridesTheNotice(t *testing.T) {
	f := Extract("Le site est édité par la société Atelier Dupont SARL, siège social à Lyon, France.")
	f.AddStructured([]string{`{"@type":"Organization","legalName":"Somebody Else Ltd","address":{"addressCountry":"HK"}}`})
	if f.CompanyName != "Atelier Dupont SARL" || f.Country != "FR" {
		t.Errorf("got %+v", f)
	}
	// A provider's name, an oversized value and a deep nesting are ignored.
	var g Facts
	deep := `{"@graph":[[[[[{"@type":"Organization","legalName":"Too Deep SAS"}]]]]]}`
	g.AddStructured([]string{`{"@type":"Organization","legalName":"Shopify Inc.","telephone":"12"}`, deep,
		`{"@type":"Organization","legalName":"` + strings.Repeat("x", 300) + `"}`})
	if g.HasEntity() || len(g.Phones) != 0 {
		t.Errorf("got %+v", g)
	}
}
