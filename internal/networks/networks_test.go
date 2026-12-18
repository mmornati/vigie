package networks

import (
	"encoding/json"
	"strings"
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

func TestTrackersMatchAndEntryRoundTrips(t *testing.T) {
	fp := Fingerprints{Company: "Example Trading B.V.", RegistrationNumbers: []string{"12345678"}, RegistrantHash: "abc",
		EmailDomains: []string{"contact.example"}, MyShopify: "abc123-4d.myshopify.com", Trackers: []string{"meta:123456789012345"}}
	entry := fp.Entry()
	entry.ID = "example-network"
	doc, err := json.Marshal(map[string]any{"version": 1, "networks": []Network{entry}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	if id, kind := l.Match(Fingerprints{Trackers: []string{"META:123456789012345"}}); id != "example-network" || kind != "tracker" {
		t.Errorf("got %q, %q", id, kind)
	}
	// An empty shop prints empty lists, not null.
	if raw, _ := json.Marshal(Fingerprints{}.Entry()); strings.Contains(string(raw), "null") {
		t.Errorf("got %s", raw)
	}
}

func TestDigestsSeparateWhatAShopHoldsFromWhatItClaims(t *testing.T) {
	fp := Fingerprints{Company: "Example Trading B.V.", RegistrationNumbers: []string{"12345678", "12345678"}, EmailDomains: []string{"contact.example"},
		MyShopify: "abc123-4d.myshopify.com", Trackers: []string{"meta:123456789012345"}, RegistrantHash: "abc"}
	held, claimed := fp.Digests()
	if len(held) != 3 || len(claimed) != 1 {
		t.Fatalf("a holder, a store and an account; one number: got %d and %d", len(held), len(claimed))
	}
	for _, h := range append(held, claimed...) {
		if len(h) != 64 || strings.Contains(h, "12345678") {
			t.Errorf("not a digest: %q", h)
		}
	}
	// A name or an e-mail domain alone ties nobody to anybody.
	if h, c := (Fingerprints{Company: "Example Trading B.V.", EmailDomains: []string{"contact.example"}}).Digests(); len(h)+len(c) != 0 {
		t.Errorf("got %v %v", h, c)
	}
	// The same value under another kind is another fingerprint.
	a, _ := Fingerprints{MyShopify: "x"}.Digests()
	b, _ := Fingerprints{RegistrantHash: "x"}.Digests()
	_, n := Fingerprints{RegistrationNumbers: []string{"x"}}.Digests()
	if a[0] == b[0] || a[0] == n[0] {
		t.Error("kinds collide")
	}
}
