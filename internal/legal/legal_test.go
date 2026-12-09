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
