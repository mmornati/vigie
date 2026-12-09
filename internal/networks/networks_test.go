package networks

import (
	"testing"

	"github.com/mmornati/vigie/data"
)

const doc = `{"version":1,"networks":[{"id":"net-a","source":"https://example.org/report",
 "companies":["Example  Trading B.V."],"registration_numbers":["12345678"],"registrant_hashes":["ABCDEF"],
 "email_domains":["contact-hub.example"],"myshopify":["fx1abc-2d.myshopify.com"]}]}`

func TestMatch(t *testing.T) {
	l, err := Parse([]byte(doc))
	if err != nil || l.Len() != 1 {
		t.Fatal(err)
	}
	cases := []struct {
		fp   Fingerprints
		kind string
	}{
		{Fingerprints{RegistrationNumbers: []string{"999", "12345678"}}, "number"},
		{Fingerprints{RegistrantHash: "abcdef"}, "registrant"},
		{Fingerprints{MyShopify: "FX1ABC-2D.myshopify.com"}, "myshopify"},
		{Fingerprints{Company: "example trading b.v."}, "company"},
		{Fingerprints{EmailDomains: []string{"contact-hub.example"}}, "email"},
		{Fingerprints{Company: "Another Company", RegistrationNumbers: []string{"1"}}, ""},
		{Fingerprints{}, ""},
	}
	for _, c := range cases {
		id, kind := l.Match(c.fp)
		if kind != c.kind || (kind != "" && id != "net-a") {
			t.Errorf("%+v: id=%q kind=%q", c.fp, id, kind)
		}
	}
}

func TestBundledListLoadsAndIsEmpty(t *testing.T) {
	l, err := Parse(data.Networks)
	if err != nil {
		t.Fatal(err)
	}
	if l.Len() != 0 {
		t.Errorf("the bundled list must ship empty, has %d entries", l.Len())
	}
	if id, _ := l.Match(Fingerprints{Company: "x"}); id != "" {
		t.Error("empty list must match nothing")
	}
	var nilList *List
	if id, _ := nilList.Match(Fingerprints{Company: "x"}); id != "" || nilList.Len() != 0 {
		t.Error("nil list must be usable")
	}
}

func TestParseErrors(t *testing.T) {
	for _, bad := range []string{`{`, `{"version":2,"networks":[]}`, `{"version":1,"networks":[{"source":"x"}]}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}
