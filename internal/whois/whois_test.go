package whois

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
)

var testNow = time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)

func TestParseReadsTheCreationDate(t *testing.T) {
	cases := map[string]struct {
		body, want, registrar string
	}{
		"gTLD style":   {"Domain Name: shop.co\nRegistry Expiry Date: 2027-10-12T05:04:07.0Z\nCreation Date: 2026-10-12T05:04:07.0Z\nRegistrar: Example Registrar, Inc.\nRegistrant Name: REDACTED\n", "2026-10-12", "Example Registrar, Inc."},
		"padded":       {"Domain:             shop.it\nStatus:             ok\nCreated:            1996-05-15 00:00:00\nRegistrar\n  Created:          2020-11-17 18:26:41\n", "1996-05-15", ""},
		"lower case":   {"domain:        SHOP.RU\nregistrar:     EXAMPLE-RU\ncreated:       1997-09-23T09:45:07Z\n", "1997-09-23", "EXAMPLE-RU"},
		"time label":   {"Domain Name: shop.cn\nRegistration Time: 2003-03-17 12:20:05\n", "2003-03-17", ""},
		"weekday":      {"Domain:\tshop.be\nStatus:\tNOT AVAILABLE\nRegistered:\tThu Feb 22 1996\n", "1996-02-22", ""},
		"sentence":     {"Relevant dates:\n     Registered on 26th February 2015 at 22:52:30.894\nRegistration status:\n     Registered until cancelled\n", "2015-02-26", ""},
		"status first": {"Registered: yes\nCreation Date: 2020-01-02T00:00:00Z\n", "2020-01-02", ""},
	}
	for name, c := range cases {
		info, ok := Parse(c.body, testNow)
		if !ok || info.Registered.Format("2006-01-02") != c.want || info.Registrar != c.registrar {
			t.Errorf("%s: got %v %q ok=%v, want %s %q", name, info.Registered, info.Registrar, ok, c.want, c.registrar)
		}
		if info.Registrant != nil {
			t.Errorf("%s: a WHOIS answer must never yield a registrant", name)
		}
	}
}

func TestParseRefusesWhatIsNotADate(t *testing.T) {
	for name, body := range map[string]string{
		"not registered": "No match for \"SHOP.CO\".\n",
		"future":         "Creation Date: 2031-01-01T00:00:00Z\n",
		"too old":        "Creation Date: 1970-01-01T00:00:00Z\n",
		"words":          "Created: by the registrar\n",
		"empty":          "",
	} {
		if info, ok := Parse(body, testNow); ok {
			t.Errorf("%s: read %v", name, info.Registered)
		}
	}
}

func TestEmbeddedListParses(t *testing.T) {
	c, err := NewClient(data.Whois, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Covers("shop.co") || c.Covers("shop.com") || c.Covers("shop.de") {
		t.Errorf("unexpected coverage: %v", c.servers)
	}
	if _, err := NewClient("co whois.example", nil); err == nil {
		t.Error("a malformed line must be refused")
	}
}

func TestLookupSendsOneLineAndReadsTheAnswer(t *testing.T) {
	var asked, host string
	dial := func(_ context.Context, h string, p uint16) (net.Conn, error) {
		if p != 43 {
			t.Errorf("port %d", p)
		}
		host = h
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			buf := make([]byte, 256)
			n, _ := server.Read(buf)
			asked = string(buf[:n])
			_, _ = io.WriteString(server, "Creation Date: 2026-10-12T05:04:07.0Z\r\nRegistrar: Example\r\n")
		}()
		return client, nil
	}
	c, err := NewClient("co = whois.registry.example", dial)
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return testNow }
	info, err := c.Lookup(context.Background(), "Shop.CO")
	if err != nil || info.Registered.Format("2006-01-02") != "2026-10-12" {
		t.Fatalf("got %v, %v", info, err)
	}
	if asked != "shop.co\r\n" || host != "whois.registry.example" {
		t.Errorf("asked %q of %q", asked, host)
	}
	if _, err := c.Lookup(context.Background(), "shop.com"); !errors.Is(err, ErrNoServer) {
		t.Errorf("no server: %v", err)
	}
	if _, err := c.Lookup(context.Background(), "a b\r\nhelp.co"); err == nil || strings.Contains(asked, "help") {
		t.Errorf("a name with a line break must not be sent: %v", err)
	}
}
