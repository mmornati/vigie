package llm

import (
	"strings"
	"testing"
)

// The IBANs below are the published documentation examples of each country.
func TestMaskBankNumbers(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"iban in groups", "IBAN: DE89 3704 0044 0532 0130 00\nBIC: COBADEFFXXX", "IBAN: " + bankMark + "\nBIC: COBADEFFXXX"},
		{"iban compact", "IBAN DE89370400440532013000.", "IBAN " + bankMark + "."},
		{"iban followed by a word", "FR14 2004 1010 0505 0001 3M02 606 BIC PSSTFRPP", bankMark + " BIC PSSTFRPP"},
		{"iban with letters", "GB29 NWBK 6016 1331 9268 19", bankMark},
		{"iban with no-break spaces", "DE89\u00a03704\u00a00044\u00a00532\u00a00130\u00a000", bankMark},
		{"iban with wrong check digits keeps its letters", "DE00 3704 0044 0532 0130 00", "DE00 " + bankMark},
		{"card in groups", "Carte 9000 0001 0000 0012 refusée", "Carte " + bankMark + " refusée"},
		{"card with hyphens", "9000-0001-0000-0012", bankMark},
		{"siret in groups", "SIRET : 900 000 010 00017", "SIRET : 900 000 010 00017"},
		{"siret compact", "SIRET 90000001000017", "SIRET 90000001000017"},
		{"vat number", "TVA FR40123456782, NL123456789B01", "TVA FR40123456782, NL123456789B01"},
		{"phone", "Tél. +33 1 99 00 12 31 / 0800 123 456", "Tél. +33 1 99 00 12 31 / 0800 123 456"},
		{"three groups of four", "Commande 9000 0001 0000", "Commande 9000 0001 0000"},
		{"upper-case words", "CGV ET MENTIONS LEGALES DE LA BOUTIQUE", "CGV ET MENTIONS LEGALES DE LA BOUTIQUE"},
	}
	for _, c := range cases {
		if got := maskBankNumbers(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDocumentCarriesNoBankNumber(t *testing.T) {
	doc := NewDocument(map[string]int{"legal": 1000},
		Section{Name: "legal", Text: "Exemple SARL, virement sur DE89 3704 0044 0532 0130 00, retours sous 14 jours."})
	for _, text := range []string{doc.Text(), doc.render()} {
		if strings.Contains(text, "3704") || !strings.Contains(text, bankMark) {
			t.Errorf("bank number not masked in %q", text)
		}
	}
	// A quote is checked against the text the model was given.
	if !quoted(doc.Text(), "virement sur "+bankMark+", retours sous 14 jours") {
		t.Error("a quote around the mark is not accepted")
	}
}
