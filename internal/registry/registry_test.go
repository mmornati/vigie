package registry

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mmornati/vigie/internal/netguard"
)

func respond(status int, body string) Getter {
	return func(_ context.Context, _ string, _ ...string) (*netguard.Response, error) {
		return &netguard.Response{Status: status, Body: []byte(body)}, nil
	}
}

func TestLookupSIREN(t *testing.T) {
	body := `{"results":[{"siren":"732829320","nom_complet":"ATELIER DUPONT (AD)","nom_raison_sociale":"ATELIER DUPONT","sigle":"AD",
	"etat_administratif":"A","date_creation":"1955-01-01","siege":{"code_postal":"69002","liste_enseignes":["LA MAISON DUPONT"]}}]}`
	var askedURL string
	get := func(_ context.Context, u string, _ ...string) (*netguard.Response, error) {
		askedURL = u
		return &netguard.Response{Status: 200, Body: []byte(body)}, nil
	}
	c, err := LookupSIREN(context.Background(), get, "732829320")
	if err != nil || !c.Found || !c.Active || c.Postcode != "69002" || c.Created.Year() != 1955 || len(c.Names) != 4 {
		t.Fatalf("c=%+v err=%v", c, err)
	}
	if !strings.HasPrefix(askedURL, "https://recherche-entreprises.api.gouv.fr/search?") || !strings.HasSuffix(askedURL, "q=732829320") {
		t.Errorf("URL = %s", askedURL)
	}
	// Full-text search returning another company is "not found".
	if c, err := LookupSIREN(context.Background(), respond(200, body), "552032534"); err != nil || c.Found {
		t.Errorf("other SIREN: c=%+v err=%v", c, err)
	}
	if c, err := LookupSIREN(context.Background(), respond(200, `{"results":[]}`), "732829320"); err != nil || c.Found {
		t.Errorf("empty: c=%+v err=%v", c, err)
	}
	ceased := strings.Replace(body, `"etat_administratif":"A"`, `"etat_administratif":"C"`, 1)
	if c, _ := LookupSIREN(context.Background(), respond(200, ceased), "732829320"); !c.Found || c.Active {
		t.Errorf("ceased: %+v", c)
	}
	for _, g := range []Getter{respond(429, ""), respond(200, "<html>")} {
		if _, err := LookupSIREN(context.Background(), g, "732829320"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("expected ErrUnavailable, got %v", err)
		}
	}
	if _, err := LookupSIREN(context.Background(), respond(200, body), "73282932&x=1"); err == nil {
		t.Error("malformed SIREN must be refused before any request")
	}
}

func TestCheckVAT(t *testing.T) {
	cases := []struct {
		body  string
		valid bool
		unav  bool
	}{
		{`{"isValid":true,"userError":"VALID"}`, true, false},
		{`{"isValid":false,"userError":"INVALID"}`, false, false},
		{`{"isValid":false,"userError":"MS_UNAVAILABLE"}`, false, true},
		{`{"isValid":false,"userError":"MS_MAX_CONCURRENT_REQ"}`, false, true},
		{`{}`, false, true},
	}
	for _, c := range cases {
		res, err := CheckVAT(context.Background(), respond(200, c.body), "NL123456789B01")
		ok := res.Valid
		if ok != c.valid || errors.Is(err, ErrUnavailable) != c.unav {
			t.Errorf("%s: ok=%v err=%v", c.body, ok, err)
		}
	}
	for body, name := range map[string]string{
		`{"isValid":true,"userError":"VALID","name":" Tuin Fixture B.V. "}`: "Tuin Fixture B.V.",
		`{"isValid":true,"userError":"VALID","name":"---"}`:                 "",
		`{"isValid":false,"userError":"INVALID","name":"Ghost B.V."}`:       "",
	} {
		if res, _ := CheckVAT(context.Background(), respond(200, body), "NL123456789B01"); res.Name != name {
			t.Errorf("%s: name %q, want %q", body, res.Name, name)
		}
	}
	if _, err := CheckVAT(context.Background(), respond(200, `{"isValid":true}`), "nl/../../x"); err == nil {
		t.Error("malformed VAT must be refused")
	}
}

func TestNamesMatch(t *testing.T) {
	yes := [][]string{
		{"Atelier Dupont SARL", "ATELIER DUPONT (AD)"},
		{"Atelier Dupont", "ATELIERDUPONT"},
		{"Société Générale de Mode", "GENERALE DE MODE SAS"},
		{"Éts Müller", "ETS MULLER"},
		{"", "ANYTHING"},
	}
	for _, c := range yes {
		if !NamesMatch(c[0], c[1:]...) {
			t.Errorf("%q should match %q", c[0], c[1])
		}
	}
	no := [][]string{
		{"Exemple Trading", "DANONE", "GROUPE DANONE"},
		{"Claire Fixture", "PLOMBERIE MARTIN"},
	}
	for _, c := range no {
		if NamesMatch(c[0], c[1:]...) {
			t.Errorf("%q should not match %v", c[0], c[1:])
		}
	}
}
