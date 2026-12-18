package llm

import (
	"regexp"
	"strings"
)

// bankMark replaces a bank account or card number in the text sent to a
// model. No question put to a model needs such a number, and some hosts
// refuse a whole request that carries one: a refused request loses every
// answer of the check, so one IBAN on a legal notice would switch the
// model off for that shop.
const bankMark = "[bank number removed]"

var (
	// Sixteen digits or more in groups of four, the way a card is printed
	// and the way the digits of an IBAN are. A SIRET (3-3-3-5), a SIREN, a
	// VAT number and a phone number are not written this way and are kept:
	// the models are asked about them.
	cardGroups = regexp.MustCompile(`\b\d{4}(?:[ \x{00A0}-]\d{4}){3,}(?:[ \x{00A0}-]\d{1,3})?\b`)
	// An IBAN candidate, compact or in groups: country, two check digits,
	// then 11 to 30 letters and digits. Only one whose check digits hold
	// is masked, so a VAT number or a product reference is left alone.
	ibanShape = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?:[ \x{00A0}]?[A-Z0-9]{4}){2,7}(?:[ \x{00A0}]?[A-Z0-9]{1,3})?\b`)
)

// maskBankNumbers replaces IBANs and card-like digit groups with bankMark.
func maskBankNumbers(text string) string {
	text = ibanShape.ReplaceAllStringFunc(text, func(m string) string {
		// The pattern is greedy and may have swallowed a following word
		// ("… 3000 00 BIC"): drop trailing groups until the check holds.
		for cand := m; ; {
			if validIBAN(cand) {
				return bankMark + m[len(cand):]
			}
			cut := strings.LastIndexAny(cand, " \u00a0")
			if cut < 0 {
				return m
			}
			cand = cand[:cut]
		}
	})
	return cardGroups.ReplaceAllString(text, bankMark)
}

// validIBAN checks the ISO 13616 length bounds and the mod-97 check digits.
func validIBAN(s string) bool {
	compact := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') {
			compact = append(compact, c)
		}
	}
	if len(compact) < 15 || len(compact) > 34 {
		return false
	}
	rem := 0
	for _, c := range append(compact[4:], compact[:4]...) {
		if c >= 'A' {
			rem = (rem*100 + int(c-'A') + 10) % 97
		} else {
			rem = (rem*10 + int(c-'0')) % 97
		}
	}
	return rem == 1
}
