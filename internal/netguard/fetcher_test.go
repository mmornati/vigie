package netguard

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeResolver maps host names to scripted answers. Each lookup of a name
// consumes the next answer; the last one repeats.
type fakeResolver struct {
	mu      sync.Mutex
	answers map[string][][]string
	calls   map[string]int
}

func (r *fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seq, ok := r.answers[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if r.calls == nil {
		r.calls = map[string]int{}
	}
	i := min(r.calls[host], len(seq)-1)
	r.calls[host]++
	out := make([]netip.Addr, len(seq[i]))
	for j, s := range seq[i] {
		out[j] = netip.MustParseAddr(s)
	}
	return out, nil
}

// newLocalFetcher returns a fetcher whose hooks accept the loopback test
// server (standing in for "a public address") on its random port. Everything
// else keeps the production rules.
func newLocalFetcher(t *testing.T, srv *httptest.Server, res *fakeResolver) *Fetcher {
	t.Helper()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	f := NewFetcher(Options{Resolver: res})
	f.checkAddr = func(a netip.Addr) error {
		if a.Unmap() == netip.MustParseAddr("127.0.0.1") {
			return nil
		}
		return Policy{}.Check(a)
	}
	f.portAllowed = func(p string) bool { return p == port }
	f.checkURL = func(u *url.URL) (Target, error) {
		c := *u
		if c.Port() == port {
			c.Host = c.Hostname()
		}
		tg, err := validateURL(&c)
		if err != nil {
			return tg, err
		}
		tg.URL.Host = net.JoinHostPort(tg.Host, port)
		return tg, nil
	}
	f.client.Transport.(*http.Transport).DisableKeepAlives = true
	return f
}

func shopURL(srv *httptest.Server, path string) string {
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	return "http://shop.example.com:" + port + path
}

func TestProductionFetcherRefusesPrivateResolution(t *testing.T) {
	res := &fakeResolver{answers: map[string][][]string{
		"loop.example.com":   {{"127.0.0.1"}},
		"meta.example.com":   {{"169.254.169.254"}},
		"mixed.example.com":  {{"8.8.8.8", "10.0.0.5"}},
		"mapped.example.com": {{"::ffff:192.168.1.1"}},
		"ula.example.com":    {{"fd00::1"}},
		"docker.example.com": {{"172.17.0.1"}},
		"noaddr.example.com": {{}},
	}}
	f := NewFetcher(Options{Resolver: res})
	for host := range res.answers {
		_, err := f.NewSession(5, 1<<20).Get(context.Background(), "https://"+host+"/")
		if host == "noaddr.example.com" {
			if err == nil {
				t.Errorf("%s: expected an error", host)
			}
			continue
		}
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: expected ErrBlocked, got %v", host, err)
		}
	}
}

func TestProductionFetcherRefusesConfiguredOwnIP(t *testing.T) {
	res := &fakeResolver{answers: map[string][][]string{"self.example.com": {{"203.0.114.10"}}}}
	f := NewFetcher(Options{Resolver: res, Policy: Policy{Extra: []netip.Prefix{netip.MustParsePrefix("203.0.114.10/32")}}})
	if _, err := f.NewSession(5, 1<<20).Get(context.Background(), "https://self.example.com/"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
}

func TestControlHook(t *testing.T) {
	f := NewFetcher(Options{})
	blocked := []string{"127.0.0.1:443", "10.0.0.1:443", "[::1]:443", "169.254.169.254:80", "8.8.8.8:22", "8.8.8.8:8080", "garbage"}
	for _, a := range blocked {
		if err := f.control("tcp", a, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("control(%s): expected ErrBlocked, got %v", a, err)
		}
	}
	for _, a := range []string{"8.8.8.8:443", "1.1.1.1:80", "[2606:4700:4700::1111]:443"} {
		if err := f.control("tcp", a, nil); err != nil {
			t.Errorf("control(%s): %v", a, err)
		}
	}
}

func TestGetBasicAndHeaders(t *testing.T) {
	// A proxy variable in the environment must be ignored.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	var gotUA, gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotHost = r.UserAgent(), r.Host
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<html>ok</html>")
	}))
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{"shop.example.com": {{"127.0.0.1"}}}}
	f := newLocalFetcher(t, srv, res)
	resp, err := f.NewSession(5, 1<<20).Get(context.Background(), shopURL(srv, "/"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 200 || string(resp.Body) != "<html>ok</html>" || resp.Truncated {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if !strings.HasPrefix(gotUA, "Vigie") || !strings.HasPrefix(gotHost, "shop.example.com") {
		t.Fatalf("UA=%q Host=%q", gotUA, gotHost)
	}
}

func TestRedirectRules(t *testing.T) {
	mux := http.NewServeMux()
	hop := func(to string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }
	}
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "landed")
	})
	mux.HandleFunc("/r1", hop("/r2"))
	mux.HandleFunc("/r2", hop("/r3"))
	mux.HandleFunc("/r3", hop("/ok"))
	mux.HandleFunc("/r0", hop("/r1")) // four hops in total
	mux.HandleFunc("/to-metadata", hop("http://169.254.169.254/latest/meta-data/"))
	mux.HandleFunc("/to-localhost", hop("http://localhost/admin"))
	mux.HandleFunc("/to-private-name", hop("http://intranet.example.com/"))
	mux.HandleFunc("/to-file", hop("file:///etc/passwd"))
	mux.HandleFunc("/to-creds", hop("http://user:pw@shop.example.com/ok"))
	mux.HandleFunc("/to-other", hop("http://other.example.org/ok"))
	mux.HandleFunc("/to-port", hop("http://shop.example.com:22/"))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{
		"shop.example.com":     {{"127.0.0.1"}},
		"other.example.org":    {{"127.0.0.1"}},
		"intranet.example.com": {{"10.1.2.3"}},
	}}
	f := newLocalFetcher(t, srv, res)
	get := func(path string, restrict string) (*Response, error) {
		s := f.NewSession(10, 1<<20)
		if restrict != "" {
			s.Restrict(restrict)
		}
		return s.Get(context.Background(), shopURL(srv, path))
	}

	if resp, err := get("/r1", ""); err != nil || string(resp.Body) != "landed" {
		t.Fatalf("three redirects should be followed: %v", err)
	}
	if resp, err := get("/r1", ""); err != nil || resp.URL.Path != "/ok" {
		t.Fatalf("final URL not reported: %v", err)
	}
	if _, err := get("/r0", ""); !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("four redirects: expected ErrTooManyRedirects, got %v", err)
	}
	for _, p := range []string{"/to-metadata", "/to-localhost", "/to-private-name", "/to-file", "/to-creds", "/to-port"} {
		if _, err := get(p, ""); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: expected ErrBlocked, got %v", p, err)
		}
	}
	// Without a lock, another public domain is reachable; with it, it is not.
	if _, err := get("/to-other", ""); err != nil {
		t.Errorf("/to-other unrestricted: %v", err)
	}
	if _, err := get("/to-other", "example.com"); !errors.Is(err, ErrOffDomain) {
		t.Errorf("/to-other restricted: expected ErrOffDomain, got %v", err)
	}
}

func TestDNSRebindingIsRevalidatedOnEveryConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	// First answer: the allowed stand-in. Second answer: a private address.
	res := &fakeResolver{answers: map[string][][]string{
		"shop.example.com": {{"127.0.0.1"}, {"192.168.0.10"}},
	}}
	f := newLocalFetcher(t, srv, res)
	s := f.NewSession(10, 1<<20)
	if _, err := s.Get(context.Background(), shopURL(srv, "/")); err != nil {
		t.Fatalf("first request: %v", err)
	}
	if _, err := s.Get(context.Background(), shopURL(srv, "/")); !errors.Is(err, ErrBlocked) {
		t.Fatalf("second request after rebinding: expected ErrBlocked, got %v", err)
	}
	if res.calls["shop.example.com"] != 2 {
		t.Fatalf("expected one resolution per connection, got %d", res.calls["shop.example.com"])
	}
}

func TestBodyLimits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(strings.Repeat("a", 3<<20)))
	})
	mux.HandleFunc("/bomb", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		zero := make([]byte, 1<<20)
		for i := 0; i < 64; i++ { // 64 MB of zeros, a few KB on the wire
			zw.Write(zero)
		}
		zw.Close()
	})
	mux.HandleFunc("/png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("\x89PNG"))
	})
	mux.HandleFunc("/small", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(strings.Repeat("b", 1000)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{"shop.example.com": {{"127.0.0.1"}}}}
	f := newLocalFetcher(t, srv, res)
	ctx := context.Background()

	for _, p := range []string{"/big", "/bomb"} {
		resp, err := f.NewSession(5, 100<<20).Get(ctx, shopURL(srv, p))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if !resp.Truncated || int64(len(resp.Body)) != defaultMaxBody {
			t.Errorf("%s: truncated=%v len=%d, want cap %d", p, resp.Truncated, len(resp.Body), defaultMaxBody)
		}
	}
	if _, err := f.NewSession(5, 1<<20).Get(ctx, shopURL(srv, "/png")); !errors.Is(err, ErrContentType) {
		t.Errorf("/png: expected ErrContentType, got %v", err)
	}

	// Request budget.
	s := f.NewSession(2, 1<<20)
	for i := 0; i < 2; i++ {
		if _, err := s.Get(ctx, shopURL(srv, "/small")); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if _, err := s.Get(ctx, shopURL(srv, "/small")); !errors.Is(err, ErrBudget) {
		t.Errorf("third request: expected ErrBudget, got %v", err)
	}

	// Byte budget: 1500 bytes allow one full page and a truncated second one.
	s = f.NewSession(10, 1500)
	if r, err := s.Get(ctx, shopURL(srv, "/small")); err != nil || len(r.Body) != 1000 {
		t.Fatalf("first page: %v", err)
	}
	if r, err := s.Get(ctx, shopURL(srv, "/small")); err != nil || len(r.Body) != 500 || !r.Truncated {
		t.Fatalf("second page should be cut at the byte budget: len=%d err=%v", len(r.Body), err)
	}
	if _, err := s.Get(ctx, shopURL(srv, "/small")); !errors.Is(err, ErrBudget) {
		t.Errorf("after byte budget: expected ErrBudget, got %v", err)
	}
}

func TestDialGuarded(t *testing.T) {
	res := &fakeResolver{answers: map[string][][]string{
		"mx.internal.example.com": {{"10.0.0.25"}},
		"mx.loop.example.com":     {{"127.0.0.1"}},
	}}
	f := NewFetcher(Options{Resolver: res})
	for host := range res.answers {
		if _, err := f.DialGuarded(context.Background(), host, 25); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: expected ErrBlocked, got %v", host, err)
		}
	}
}

// TestConcurrentFetchesCannotOverdrawByteBudget runs many fetches of one
// session at once. The total kept must never exceed the budget, and nothing
// may panic when the budget runs out mid-flight.
func TestConcurrentFetchesCannotOverdrawByteBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(strings.Repeat("c", 1000)))
	}))
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{"shop.example.com": {{"127.0.0.1"}}}}
	f := newLocalFetcher(t, srv, res)
	const budget = 2500
	s := f.NewSession(100, budget)

	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := s.Get(context.Background(), shopURL(srv, "/"))
			if err != nil && !errors.Is(err, ErrBudget) {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if resp != nil {
				mu.Lock()
				total += len(resp.Body)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if total > budget {
		t.Fatalf("kept %d bytes with a budget of %d", total, budget)
	}
	s.mu.Lock()
	left := s.bytesLeft
	s.mu.Unlock()
	if left < 0 {
		t.Fatalf("byte budget went negative: %d", left)
	}
}

// TestConcurrentSmallPagesDoNotExhaustByteBudget is the case of a shop whose
// policy pages are read in parallel: each read reserves a whole body, so the
// reservations alone exceed the budget, yet the pages are small and all of
// them must be read.
func TestConcurrentSmallPagesDoNotExhaustByteBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		time.Sleep(20 * time.Millisecond)
		w.Write([]byte(strings.Repeat("c", 1000)))
	}))
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{"shop.example.com": {{"127.0.0.1"}}}}
	f := newLocalFetcher(t, srv, res)
	s := f.NewSession(100, f.maxBody+10_000)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := s.Get(context.Background(), shopURL(srv, "/"))
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if len(resp.Body) != 1000 || resp.Truncated {
				t.Errorf("got %d bytes, truncated=%v", len(resp.Body), resp.Truncated)
			}
		}()
	}
	wg.Wait()
}

func TestIPv4OnlyReadsADualStackSiteOverIPv4(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	res := &fakeResolver{answers: map[string][][]string{
		// The IPv6 address is a device of the house: never dialled.
		"shop.example.com":   {{"2a01:e0a:1234:5678::10", "127.0.0.1"}},
		"v6only.example.com": {{"2a01:e0a:1234:5678::10"}},
	}}
	f := newLocalFetcher(t, srv, res)
	f.ipv4Only = true
	if _, err := f.NewSession(10, 1<<20).Get(context.Background(), shopURL(srv, "/")); err != nil {
		t.Fatalf("dual-stack site: %v", err)
	}
	if _, err := f.resolveAllowed(context.Background(), "v6only.example.com"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("a name with IPv6 only should be refused, got %v", err)
	}
}
