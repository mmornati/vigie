// Package registry verifies company identifiers against public registers:
// the French "Annuaire des Entreprises" API and the EU VIES VAT service.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mmornati/vigie/internal/netguard"
	"golang.org/x/text/unicode/norm"
)

// ErrUnavailable means the register could not answer; signals report "unknown".
var ErrUnavailable = errors.New("registry: service unavailable")

// Getter is the guarded fetch function (netguard.Session.Get).
type Getter func(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)

// Base URLs of the two services. They are constants, never user input.
const (
	frenchAPI = "https://recherche-entreprises.api.gouv.fr/search"
	viesAPI   = "https://ec.europa.eu/taxation_customs/vies/rest-api/ms/"
)

// Company is a French register entry.
type Company struct {
	Found    bool
	Active   bool
	Names    []string // legal name, acronym, trade names
	Postcode string
	Created  time.Time
}

var reSIREN = regexp.MustCompile(`^\d{9}$`)

// LookupSIREN queries the French register for a nine-digit SIREN.
func LookupSIREN(ctx context.Context, get Getter, siren string) (Company, error) {
	if !reSIREN.MatchString(siren) {
		return Company{}, errors.New("registry: malformed SIREN")
	}
	resp, err := get(ctx, frenchAPI+"?per_page=1&q="+siren, "application/json")
	if err != nil || resp.Status != 200 {
		return Company{}, ErrUnavailable
	}
	var doc struct {
		Results []struct {
			Siren        string `json:"siren"`
			NomComplet   string `json:"nom_complet"`
			RaisonSoc    string `json:"nom_raison_sociale"`
			Sigle        string `json:"sigle"`
			Etat         string `json:"etat_administratif"`
			DateCreation string `json:"date_creation"`
			Siege        struct {
				CodePostal string   `json:"code_postal"`
				Enseignes  []string `json:"liste_enseignes"`
			} `json:"siege"`
		} `json:"results"`
	}
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		return Company{}, ErrUnavailable
	}
	for _, r := range doc.Results {
		// The search is full-text: only an exact SIREN match counts.
		if r.Siren != siren {
			continue
		}
		c := Company{Found: true, Active: r.Etat == "A", Postcode: r.Siege.CodePostal}
		for _, n := range append([]string{r.NomComplet, r.RaisonSoc, r.Sigle}, r.Siege.Enseignes...) {
			if strings.TrimSpace(n) != "" {
				c.Names = append(c.Names, n)
			}
		}
		c.Created, _ = time.Parse("2006-01-02", r.DateCreation)
		return c, nil
	}
	return Company{}, nil
}

var reVAT = regexp.MustCompile(`^([A-Z]{2})([0-9A-Z]{2,12})$`)

// VAT is VIES's answer about one number.
type VAT struct {
	Valid bool
	// Name is the holder's name as the member state publishes it, or ""
	// when it does not (Germany and Spain never do).
	Name string
}

// CheckVAT asks VIES whether an EU VAT number is valid. Member-state
// outages are frequent and are reported as ErrUnavailable, never as invalid.
func CheckVAT(ctx context.Context, get Getter, vat string) (VAT, error) {
	m := reVAT.FindStringSubmatch(vat)
	if m == nil {
		return VAT{}, errors.New("registry: malformed VAT number")
	}
	resp, err := get(ctx, viesAPI+m[1]+"/vat/"+url.PathEscape(m[2]), "application/json")
	if err != nil || resp.Status != 200 {
		return VAT{}, ErrUnavailable
	}
	var doc struct {
		IsValid   *bool  `json:"isValid"`
		UserError string `json:"userError"`
		Name      string `json:"name"`
	}
	if err := json.Unmarshal(resp.Body, &doc); err != nil || doc.IsValid == nil {
		return VAT{}, ErrUnavailable
	}
	switch doc.UserError {
	case "VALID", "INVALID", "":
		out := VAT{Valid: *doc.IsValid}
		if name := strings.TrimSpace(doc.Name); *doc.IsValid && strings.Trim(name, "- ") != "" {
			out.Name = name
		}
		return out, nil
	}
	// MS_UNAVAILABLE, TIMEOUT, SERVICE_UNAVAILABLE, MS_MAX_CONCURRENT_REQ, ...
	return VAT{}, fmt.Errorf("%w: %s", ErrUnavailable, doc.UserError)
}

// legalForms are dropped before comparing names.
var legalForms = map[string]bool{
	"sarl": true, "sas": true, "sasu": true, "eurl": true, "sa": true, "sci": true, "snc": true, "ei": true,
	"bv": true, "nv": true, "gmbh": true, "ltd": true, "limited": true, "llc": true, "inc": true, "srl": true,
	"spa": true, "srls": true, "slu": true, "ug": true, "ohg": true, "sprl": true, "bvba": true, "vof": true,
	"societe": true, "the": true, "les": true, "des": true, "and": true, "company": true, "holding": true,
}

// NamesMatch reports whether two company names share a significant word.
// It is deliberately lenient: only a clear mismatch should raise a signal.
func NamesMatch(a string, others ...string) bool {
	ta := tokens(a)
	if len(ta) == 0 {
		return true // nothing to compare
	}
	for _, o := range others {
		to := tokens(o)
		for w := range ta {
			if to[w] {
				return true
			}
		}
		// Also accept one name being contained in the other once spaces are
		// removed ("Atelier Dupont" vs "ATELIERDUPONT").
		ja, jo := joined(a), joined(o)
		if len(ja) >= 4 && len(jo) >= 4 && (strings.Contains(ja, jo) || strings.Contains(jo, ja)) {
			return true
		}
	}
	return false
}

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) >= 3 && !legalForms[w] {
			out[w] = true
		}
	}
	return out
}

func joined(s string) string {
	var b strings.Builder
	for _, r := range fold(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fold lower-cases and strips diacritics.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
