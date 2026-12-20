package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/mmornati/vigie/data"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/executor"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/rdap"
)

// oneShop answers its home page with status, refuses every other page and
// knows no registry.
type oneShop struct{ status int }

func (oneShop) Restrict(string) {}

func (s oneShop) Get(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host != "shop-fixture.com" {
		return nil, errors.New("no answer")
	}
	resp := &netguard.Response{Status: http.StatusForbidden, URL: u, Header: http.Header{}}
	if u.Path == "/" || u.Path == "" {
		resp.Status = s.status
		resp.Body = []byte(`<html lang="fr"><body><h1>Boutique</h1><a href="/mentions-legales">Mentions légales</a><a href="/cgv">CGV</a></body></html>`)
	}
	return resp, nil
}

// Most people run one server and nothing else. The hub is always there; with
// no executor it changes neither the answer nor the time it takes, whether
// the shop refuses everything or only some pages.
func TestAServerAloneNeedsNoExecutor(t *testing.T) {
	rc, err := rdap.NewClient(data.RDAPBootstrap, "test")
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]int{"home page read, the rest refused": 200, "all refused": 403} {
		run := func(remote bool) *check.Report {
			c := &check.Checker{
				NewSession: func(int, int64) check.Session { return oneShop{status: status} },
				RDAP:       rc,
				Deadline:   5 * time.Second,
				Now:        func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
			}
			if remote {
				c.Remote = executor.NewHub().Do
			}
			start := time.Now()
			rep, err := c.Check(context.Background(), "https://shop-fixture.com/")
			if err != nil {
				t.Fatal(name, err)
			}
			if took := time.Since(start); took > time.Second {
				t.Errorf("%s: waited %s for nobody", name, took)
			}
			return rep
		}
		with, without := run(true), run(false)
		if !reflect.DeepEqual(with, without) || with.Remote || with.Reachable != (status == 200) {
			t.Errorf("%s:\nwith the hub    %+v\nwithout the hub %+v", name, with, without)
		}
	}
}
