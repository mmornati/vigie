package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Limits of plan 5.2.
const (
	maxRedirects      = 3
	defaultMaxBody    = 2 << 20
	connectTimeout    = 3 * time.Second
	headerTimeout     = 5 * time.Second
	requestTimeout    = 8 * time.Second
	maxHeaderBytes    = 64 << 10
	maxConnsPerTarget = 4
)

// Errors returned by Session.Get in addition to ErrBlocked.
var (
	ErrBudget           = errors.New("netguard: fetch budget exhausted")
	ErrOffDomain        = errors.New("netguard: URL outside the analysed domain")
	ErrContentType      = errors.New("netguard: content type not allowed")
	ErrTooManyRedirects = errors.New("netguard: too many redirects")
)

// DefaultContentTypes is the allow-list for shop pages.
var DefaultContentTypes = []string{"text/html", "application/json", "application/xml", "text/xml", "text/plain"}

// Resolver is the subset of net.Resolver used by the fetcher.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Options configures a Fetcher.
type Options struct {
	Policy    Policy
	UserAgent string
	// Resolver defaults to the system resolver.
	Resolver Resolver
}

// Fetcher performs HTTP GETs to untrusted destinations.
type Fetcher struct {
	userAgent string
	resolver  Resolver
	client    *http.Client
	maxBody   int64

	// checkAddr and portAllowed are fixed at construction. They are fields
	// only so that tests in this package can point the fetcher at a local
	// test server; no exported API can change them.
	checkAddr   func(netip.Addr) error
	portAllowed func(port string) bool
	checkURL    func(*url.URL) (Target, error)
	// ipv4Only drops a name's IPv6 addresses instead of refusing the name.
	ipv4Only bool
}

// NewFetcher builds a Fetcher that only ever connects to public addresses
// on ports 80 and 443.
func NewFetcher(o Options) *Fetcher {
	f := &Fetcher{
		userAgent:   o.UserAgent,
		resolver:    o.Resolver,
		maxBody:     defaultMaxBody,
		checkAddr:   o.Policy.Check,
		ipv4Only:    o.Policy.IPv4Only,
		portAllowed: func(p string) bool { return p == "80" || p == "443" },
		checkURL:    validateURL,
	}
	if f.resolver == nil {
		f.resolver = net.DefaultResolver
	}
	if f.userAgent == "" {
		f.userAgent = "Vigie (+https://github.com/mmornati/vigie)"
	}
	tr := &http.Transport{
		Proxy:                  nil, // never read proxy settings from the environment
		DialContext:            f.dial,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    connectTimeout,
		ResponseHeaderTimeout:  headerTimeout,
		MaxResponseHeaderBytes: maxHeaderBytes,
		MaxConnsPerHost:        maxConnsPerTarget,
		MaxIdleConns:           16,
		IdleConnTimeout:        30 * time.Second,
	}
	f.client = &http.Client{
		Transport: tr,
		Timeout:   requestTimeout,
		// Redirects are followed by Session.Get so that every hop is validated.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return f
}

// dial resolves the host itself, validates every address, and connects to an
// approved IP. The name is never handed to the OS resolver a second time, so
// a DNS answer cannot change between check and use (DNS rebinding).
func (f *Fetcher) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: bad dial address", ErrBlocked)
	}
	if !f.portAllowed(port) {
		return nil, fmt.Errorf("%w: port %s", ErrBlocked, port)
	}
	addrs, err := f.resolveAllowed(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: connectTimeout, Control: f.control}
	var lastErr error
	for _, a := range addrs {
		conn, derr := d.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

// resolveAllowed returns the addresses of host. If any single address is
// refused by the policy, the whole name is refused.
func (f *Fetcher) resolveAllowed(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if cerr := f.checkAddr(ip); cerr != nil {
			return nil, cerr
		}
		return []netip.Addr{ip.Unmap()}, nil
	}
	addrs, err := f.resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("netguard: resolving %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("netguard: %s has no address", host)
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		// Never dialled, so not judged: a shop with both kinds of address
		// is read over IPv4.
		if f.ipv4Only && a.Unmap().Is6() {
			continue
		}
		if cerr := f.checkAddr(a); cerr != nil {
			return nil, cerr
		}
		out = append(out, a.Unmap())
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s has no IPv4 address", ErrBlocked, host)
	}
	return out, nil
}

// control runs immediately before connect(2) with the real destination. It
// is the last line of defence: whatever path led here, no socket is opened
// to a refused address or port.
func (f *Fetcher) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: bad socket address", ErrBlocked)
	}
	if !f.portAllowed(fmt.Sprint(ap.Port())) {
		return fmt.Errorf("%w: port %d", ErrBlocked, ap.Port())
	}
	return f.checkAddr(ap.Addr())
}

// DialGuarded opens a TCP connection to host:port under the same address
// policy, for non-HTTP probes (SMTP). The port is the caller's choice; the
// address rules are not.
func (f *Fetcher) DialGuarded(ctx context.Context, host string, port uint16) (net.Conn, error) {
	addrs, err := f.resolveAllowed(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: connectTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, perr := netip.ParseAddrPort(address)
		if perr != nil || ap.Port() != port {
			return fmt.Errorf("%w: bad socket address", ErrBlocked)
		}
		return f.checkAddr(ap.Addr())
	}}
	var lastErr error
	for _, a := range addrs {
		conn, derr := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a, port).String())
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

// Response is a fully read, size-capped HTTP response.
type Response struct {
	Status int
	// URL is the final URL after redirects.
	URL    *url.URL
	Header http.Header
	Body   []byte
	// Truncated is true when the body exceeded the size cap.
	Truncated bool
}

// Session carries the per-check budgets (plan 2.2) and the domain lock.
type Session struct {
	f *Fetcher

	mu        sync.Mutex
	requests  int
	bytesLeft int64
	// reserved is what running reads hold out of bytesLeft; freed is
	// signalled when one of them gives back what it did not use.
	reserved int64
	freed    *sync.Cond
	domain   string
}

// NewSession starts a budgeted series of fetches.
func (f *Fetcher) NewSession(maxRequests int, maxBytes int64) *Session {
	s := &Session{f: f, requests: maxRequests, bytesLeft: maxBytes}
	s.freed = sync.NewCond(&s.mu)
	return s
}

// Restrict locks all further fetches, including redirect hops, to URLs whose
// registrable domain is domain.
func (s *Session) Restrict(domain string) {
	s.mu.Lock()
	s.domain = domain
	s.mu.Unlock()
}

// Get fetches rawURL, following at most three redirects and validating every
// hop. accept overrides the content-type allow-list when non-empty.
func (s *Session) Get(ctx context.Context, rawURL string, accept ...string) (*Response, error) {
	if len(accept) == 0 {
		accept = DefaultContentTypes
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: unparsable URL", ErrBlocked)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	for hop := 0; ; hop++ {
		if hop > maxRedirects {
			return nil, ErrTooManyRedirects
		}
		target, verr := s.f.checkURL(u)
		if verr != nil {
			return nil, verr
		}
		if err := s.take(target.Domain); err != nil {
			return nil, err
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, target.URL.String(), nil)
		if rerr != nil {
			return nil, fmt.Errorf("%w: bad request", ErrBlocked)
		}
		req.Header.Set("User-Agent", s.f.userAgent)
		req.Header.Set("Accept", strings.Join(accept, ", ")+", */*;q=0.1")
		req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9,en;q=0.5")

		resp, derr := s.f.client.Do(req)
		if derr != nil {
			return nil, derr
		}
		if isRedirect(resp.StatusCode) {
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			next, perr := target.URL.Parse(loc)
			if loc == "" || perr != nil {
				return nil, fmt.Errorf("%w: bad redirect", ErrBlocked)
			}
			u = next
			continue
		}
		out, berr := s.read(resp, target.URL, accept)
		resp.Body.Close()
		return out, berr
	}
}

// take consumes one request from the budget and enforces the domain lock.
func (s *Session) take(domain string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.domain != "" && domain != s.domain {
		return ErrOffDomain
	}
	// Bytes held by a running read are not spent yet: read waits for them.
	if s.requests <= 0 || (s.bytesLeft <= 0 && s.reserved == 0) {
		return ErrBudget
	}
	s.requests--
	return nil
}

func (s *Session) read(resp *http.Response, final *url.URL, accept []string) (*Response, error) {
	out := &Response{Status: resp.StatusCode, URL: final, Header: resp.Header}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !contains(accept, mt) {
		return out, fmt.Errorf("%w: %q", ErrContentType, mt)
	}
	// Reserve the bytes before reading, under the lock: concurrent fetches of
	// one session must never be able to overdraw the budget together. A read
	// reserves a whole body and gives back what it did not use, so parallel
	// reads of small pages could hold the entire budget for a moment: wait
	// for their refund instead of failing or reading a truncated page.
	s.mu.Lock()
	for s.bytesLeft < s.f.maxBody && s.reserved > 0 {
		s.freed.Wait()
	}
	limit := min(s.f.maxBody, s.bytesLeft)
	if limit <= 0 {
		s.mu.Unlock()
		return out, ErrBudget
	}
	s.bytesLeft -= limit
	s.reserved += limit
	s.mu.Unlock()

	// The transport transparently decompresses gzip, so the cap applies to
	// decompressed bytes and a compression bomb stops at the limit.
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(body)) > limit {
		body = body[:limit]
		out.Truncated = true
	}
	// Refund what was reserved but not used.
	s.mu.Lock()
	s.bytesLeft += limit - int64(len(body))
	s.reserved -= limit
	s.freed.Broadcast()
	s.mu.Unlock()
	out.Body = body
	if err != nil && len(body) == 0 {
		return out, err
	}
	return out, nil
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
