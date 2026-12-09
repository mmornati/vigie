package rdap

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/netguard"
)

func fixtureGetter(t *testing.T, wantURL string, status int, file string) Getter {
	t.Helper()
	return func(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
		if rawURL != wantURL {
			t.Fatalf("unexpected URL %s, want %s", rawURL, wantURL)
		}
		var body []byte
		if file != "" {
			var err error
			if body, err = os.ReadFile(file); err != nil {
				t.Fatal(err)
			}
		}
		return &netguard.Response{Status: status, Body: body}, nil
	}
}

func TestBootstrapEmbedded(t *testing.T) {
	c, err := NewClient(data.RDAPBootstrap, "salt")
	if err != nil {
		t.Fatal(err)
	}
	for tld, want := range map[string]string{"example.fr": "https://rdap.nic.fr/", "example.com": "https://rdap.verisign.com/com/v1/"} {
		if got := c.server(tld); got != want {
			t.Errorf("server(%s) = %q, want %q", tld, got, want)
		}
	}
	if c.server("example.nosuchtld") != "" {
		t.Error("unknown TLD should have no server")
	}
}

func TestLookupParsesAndReducesPersonalData(t *testing.T) {
	c, _ := NewClient(data.RDAPBootstrap, "salt")
	get := fixtureGetter(t, "https://rdap.nic.fr/domain/boutique-fixture.fr", 200, "../../testdata/fixtures/shell-nl/rdap.json")
	info, err := c.Lookup(context.Background(), get, "boutique-fixture.fr")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 8, 4, 17, 2, 6, 871697000, time.UTC); !info.Registered.Equal(want) {
		t.Errorf("Registered = %v", info.Registered)
	}
	if info.Registrar != "Example Registrar GmbH" {
		t.Errorf("Registrar = %q", info.Registrar)
	}
	r := info.Registrant
	if r == nil || r.Country != "NL" || len(r.Names) != 2 {
		t.Fatalf("Registrant = %+v", r)
	}
	if len(r.EmailHash) != 64 || strings.Contains(r.EmailHash, "@") {
		t.Errorf("EmailHash = %q", r.EmailHash)
	}
	// A different salt must give a different hash.
	c2, _ := NewClient(data.RDAPBootstrap, "other")
	info2, _ := c2.Lookup(context.Background(), get, "boutique-fixture.fr")
	if info2.Registrant.EmailHash == r.EmailHash {
		t.Error("e-mail hash is not salted")
	}
}

func TestLookupErrors(t *testing.T) {
	c, _ := NewClient(data.RDAPBootstrap, "salt")
	if _, err := c.Lookup(context.Background(), nil, "example.nosuchtld"); !errors.Is(err, ErrNoServer) {
		t.Errorf("unknown TLD: %v", err)
	}
	get := fixtureGetter(t, "https://rdap.nic.fr/domain/gone.fr", 404, "")
	if _, err := c.Lookup(context.Background(), get, "gone.fr"); !errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
}

func TestRedactedRegistrant(t *testing.T) {
	c, _ := NewClient(data.RDAPBootstrap, "salt")
	body := `{"events":[{"eventAction":"registration","eventDate":"2020-01-01T00:00:00Z"}],
	"entities":[{"roles":["registrant"],"vcardArray":["vcard",[["fn",{},"text","REDACTED FOR PRIVACY"]]]}]}`
	info, err := c.parse([]byte(body))
	if err != nil || info.Registrant != nil || info.Registered.Year() != 2020 {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}
