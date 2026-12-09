package netguard

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestParseTargetAccepts(t *testing.T) {
	cases := []struct{ in, url, host, domain string }{
		{"boutique-fixture.fr", "https://boutique-fixture.fr/", "boutique-fixture.fr", "boutique-fixture.fr"},
		{"https://WWW.Example.CO.UK/a?b=c#frag", "https://www.example.co.uk/a?b=c", "www.example.co.uk", "example.co.uk"},
		{"http://example.com:80/x", "http://example.com:80/x", "example.com", "example.com"},
		{"https://example.com.:443", "https://example.com/", "example.com", "example.com"},
		{"https://boutique-été.fr/", "https://xn--boutique-t-j7ab.fr/", "xn--boutique-t-j7ab.fr", "xn--boutique-t-j7ab.fr"},
		{"https://abc.myshopify.com/", "https://abc.myshopify.com/", "abc.myshopify.com", "abc.myshopify.com"},
	}
	for _, c := range cases {
		got, err := ParseTarget(c.in)
		if err != nil {
			t.Errorf("%q: unexpected error %v", c.in, err)
			continue
		}
		// Port is only kept when it was explicit and default; compare loosely.
		if got.Host != c.host || got.Domain != c.domain {
			t.Errorf("%q: host=%q domain=%q, want %q %q", c.in, got.Host, got.Domain, c.host, c.domain)
		}
		if u := got.URL.String(); u != c.url && u != strings.Replace(c.url, ":80", "", 1) && u != strings.Replace(c.url, ":443", "", 1) {
			t.Errorf("%q: url=%q, want %q", c.in, u, c.url)
		}
	}
}

func TestParseTargetRejects(t *testing.T) {
	cases := []string{
		"", "   ", "ftp://example.com/", "file:///etc/passwd", "gopher://example.com/", "javascript:alert(1)",
		"https://user:pass@example.com/", "https://user@example.com/",
		"https://example.com:8080/", "http://example.com:443/", "https://example.com:22/",
		"http://127.0.0.1/", "http://127.1/", "http://2130706433/", "http://0x7f000001/", "http://0x7f.0.0.1/",
		"http://017700000001/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/", "http://localhost/", "http://localhost.localdomain/", "http://router.lan/",
		"http://nas.local/", "http://service.internal/", "http://coolify/", "http://vigie.home.arpa./",
		"https://exa mple.com/", "https://-bad-.com/", "https://" + strings.Repeat("a", 3000) + ".com/",
	}
	for _, in := range cases {
		if got, err := ParseTarget(in); !errors.Is(err, ErrBlocked) {
			t.Errorf("%q: expected ErrBlocked, got %v (%+v)", in, err, got.URL)
		}
	}
}

func FuzzParseTarget(f *testing.F) {
	for _, s := range []string{"boutique-fixture.fr", "https://example.com/a?b", "http://127.0.0.1/", "http://[::1]/", "https://user@x.fr", "HTTP://ÉTÉ.fr:443/%zz"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got, err := ParseTarget(in)
		if err != nil {
			return
		}
		if got.Host == "" || got.Domain == "" || got.Host != strings.ToLower(got.Host) {
			t.Fatalf("%q: bad host %q / domain %q", in, got.Host, got.Domain)
		}
		if _, perr := netip.ParseAddr(got.Host); perr == nil {
			t.Fatalf("%q: accepted IP literal %q", in, got.Host)
		}
		if got.URL.User != nil || (got.URL.Scheme != "http" && got.URL.Scheme != "https") {
			t.Fatalf("%q: bad canonical URL %s", in, got.URL)
		}
		if !strings.HasSuffix(got.Host, got.Domain) {
			t.Fatalf("%q: domain %q is not a suffix of host %q", in, got.Domain, got.Host)
		}
		// Re-validating the canonical form must succeed and be stable.
		again, err := ParseTarget(got.URL.String())
		if err != nil || again.Host != got.Host {
			t.Fatalf("%q: canonical form %q not stable: %v", in, got.URL, err)
		}
	})
}
