package history

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// answers maps a host to a status and a body.
type answers map[string]struct {
	status int
	body   string
}

func (a answers) getter(asked *[]string) func() Getter {
	return func() Getter {
		return func(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
			u, _ := url.Parse(rawURL)
			if asked != nil {
				*asked = append(*asked, rawURL)
			}
			r, ok := a[u.Host]
			if !ok {
				return nil, errors.New("unreachable")
			}
			return &netguard.Response{Status: r.status, URL: u, Body: []byte(r.body)}, nil
		}
	}
}

func date(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func TestLookup(t *testing.T) {
	old := `[["timestamp"],["20110314092653"]]`
	certs := `[{"id":1,"not_before":"2024-05-01T00:00:00","not_after":"2024-08-01T00:00:00"},{"id":2,"not_before":"2019-02-03T10:00:00"},{"id":3,"not_before":"bad"}]`
	cases := []struct {
		name       string
		a          answers
		first      string
		conclusive bool
		err        bool
	}{
		{"both, archive older", answers{"web.archive.org": {200, old}, "crt.sh": {200, certs}}, "2011-03-14", true, false},
		{"both, certificate older", answers{"web.archive.org": {200, `[["timestamp"],["20230101000000"]]`}, "crt.sh": {200, certs}}, "2019-02-03", true, false},
		{"never archived, as an empty list", answers{"web.archive.org": {200, `[]`}, "crt.sh": {200, certs}}, "2019-02-03", true, false},
		{"never archived, as an empty body", answers{"web.archive.org": {200, "\n"}, "crt.sh": {200, certs}}, "2019-02-03", true, false},
		{"archive only", answers{"web.archive.org": {200, old}}, "2011-03-14", false, false},
		{"certificates only", answers{"web.archive.org": {503, ""}, "crt.sh": {200, certs}}, "2019-02-03", false, false},
		{"no certificate listed is no answer", answers{"web.archive.org": {200, old}, "crt.sh": {200, `[]`}}, "2011-03-14", false, false},
		{"a cut document keeps what arrived whole", answers{"crt.sh": {200, `[{"not_before":"2018-01-01T00:00:00"},{"not_before":"2017-01-`}}, "2018-01-01", false, false},
		{"garbage", answers{"web.archive.org": {200, "<html>"}, "crt.sh": {200, "<html>"}}, "", false, true},
		{"nothing answers", answers{}, "", false, true},
	}
	for _, c := range cases {
		info, err := Lookup(context.Background(), c.a.getter(nil), "shop.example", true)
		if (err != nil) != c.err {
			t.Errorf("%s: error %v", c.name, err)
		}
		want := time.Time{}
		if c.first != "" {
			want = date(c.first)
		}
		if got := info.FirstSeen().Truncate(24 * time.Hour); !got.Equal(want) || info.Conclusive() != c.conclusive {
			t.Errorf("%s: first seen %v conclusive %v, want %v %v", c.name, got, info.Conclusive(), want, c.conclusive)
		}
	}
}

func TestOnlyTheDomainIsSentAndCertificatesAreOptional(t *testing.T) {
	var asked []string
	a := answers{"web.archive.org": {200, `[]`}, "crt.sh": {200, `[]`}}
	if _, err := Lookup(context.Background(), a.getter(&asked), "shop.example", false); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "https://web.archive.org/cdx/search/cdx?") || !strings.Contains(asked[0], "url=shop.example") {
		t.Errorf("asked: %v", asked)
	}
}
