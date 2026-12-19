package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/auth"
	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/executor"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/ratelimit"
)

// Limits of plan 5.4.
const (
	checksPerTokenPerHour = 30
	authFailuresPerMinute = 10
	concurrentChecks      = 4
	queueWait             = 5 * time.Second
)

// Checker runs one analysis.
type Checker interface {
	Check(ctx context.Context, rawURL string) (*check.Report, error)
}

// Verifier authenticates a bearer token and returns its id.
type Verifier interface {
	Verify(ctx context.Context, plaintext string) (id string, ok bool)
}

// API holds what the authenticated endpoints need.
type API struct {
	Checker  Checker
	Verifier Verifier
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed.
	TrustedProxies []netip.Prefix
	// Now is the clock; defaults to time.Now.
	Now func() time.Time
	// Counter, when set, counts answers per day and verdict. It is never
	// told a site, a token or an address.
	Counter Counter
	// Executors and ExecutorVerifier, when both set, open the two routes a
	// remote executor uses to take work and return it.
	Executors        *executor.Hub
	ExecutorVerifier ExecutorVerifier
	// ExecutorLog, when set, is told when executors ask for work.
	ExecutorLog ExecutorLog
}

// Counter adds one to a named count of a day ("2006-01-02").
type Counter interface {
	Count(ctx context.Context, day, name string) error
}

type api struct {
	API
	perToken  *ratelimit.Limiter
	authFails *ratelimit.Limiter
	slots     chan struct{}

	mu       sync.Mutex
	inFlight map[string]chan struct{}
}

func newAPI(a API) *api {
	if a.Now == nil {
		a.Now = time.Now
	}
	return &api{
		API:       a,
		perToken:  ratelimit.New(checksPerTokenPerHour, time.Hour),
		authFails: ratelimit.New(authFailuresPerMinute, time.Minute),
		slots:     make(chan struct{}, concurrentChecks),
		inFlight:  map[string]chan struct{}{},
	}
}

type checkRequest struct {
	URL  string `json:"url"`
	Lang string `json:"lang"`
	// Refresh reads the site again instead of answering from the cache.
	Refresh bool `json:"refresh"`
	// Product is what the client read on the product page the person has
	// open: nothing but its title and the brand it declares.
	Product *struct {
		Name  string `json:"name"`
		Brand string `json:"brand"`
	} `json:"product"`
}

// maxProductField bounds each field of the product a client describes.
const maxProductField = 300

// linkView is a page about the site on a fixed third-party service. The
// address is built from the analysed domain alone.
type linkView struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

// reviewLinks returns where to read what customers say about domain.
func reviewLinks(domain, lang string) []linkView {
	if domain == "" {
		return nil
	}
	q := url.QueryEscape(domain)
	if lang == "fr" {
		return []linkView{
			{Kind: "reviews", Label: "Avis sur Trustpilot", URL: "https://fr.trustpilot.com/search?query=" + q},
			{Kind: "reports", Label: "Signalements sur Signal-Arnaques", URL: "https://www.signal-arnaques.com/?q=" + q},
		}
	}
	return []linkView{
		{Kind: "reviews", Label: "Reviews on Trustpilot", URL: "https://www.trustpilot.com/search?query=" + q},
		{Kind: "reports", Label: "Reports on Signal-Arnaques (in French)", URL: "https://www.signal-arnaques.com/?q=" + q},
	}
}

type signalView struct {
	ID      string         `json:"id"`
	State   string         `json:"state"`
	Penalty int            `json:"penalty"`
	Code    string         `json:"code"`
	Params  map[string]any `json:"params,omitempty"`
	Message string         `json:"message"`
}

type checkResponse struct {
	Domain       string `json:"domain"`
	Verdict      string `json:"verdict"`
	VerdictLabel string `json:"verdict_label"`
	Score        int    `json:"score"`
	Coverage     int    `json:"coverage"`
	Reachable    bool   `json:"reachable"`
	// Unread and Notice say why the site could not be read: a code and a
	// sentence in the requested language. Absent when it was read.
	Unread string `json:"unread,omitempty"`
	Notice string `json:"notice,omitempty"`
	// Remote is true when a remote executor read the site.
	Remote bool `json:"remote,omitempty"`
	// Links lead to what other people say about the site. Vigie does not
	// read those pages: the person opens them.
	Links     []linkView   `json:"links,omitempty"`
	Cached    bool         `json:"cached"`
	CheckedAt time.Time    `json:"checked_at"`
	Signals   []signalView `json:"signals"`
	// Model says what the optional model layer did; absent when it is off.
	Model *check.ModelInfo `json:"model,omitempty"`
	// Summary is a short notice in the requested language, when a model
	// wrote one. Plain text: clients must not render it as markup.
	Summary string `json:"summary,omitempty"`
	// Text is the whole answer as a few plain lines, for clients that can
	// only display a string (phone shortcuts): verdict, site, score, then
	// one line per hit. Built from Vigie's own messages only.
	Text string `json:"text"`
}

// plainText renders a response for clients that only show a string.
func plainText(out checkResponse, lang string) string {
	var b strings.Builder
	checked := "of checks could be run"
	if lang == "fr" {
		checked = "des vérifications ont pu être faites"
	}
	fmt.Fprintf(&b, "%s — %s\nScore %d/100 · %d %% %s", out.VerdictLabel, out.Domain, out.Score, out.Coverage, checked)
	if out.Notice != "" {
		b.WriteString("\n" + out.Notice)
	}
	for _, s := range out.Signals {
		if s.State == "hit" {
			b.WriteString("\n• " + s.Message)
		}
	}
	return b.String()
}

// handleCheck is POST /v1/check. Order matters: nothing about the request is
// examined before the caller is authenticated.
func (a *api) handleCheck(w http.ResponseWriter, r *http.Request) {
	now := a.Now()
	ip := clientKey(r, a.TrustedProxies)

	// The token is verified first. An address that keeps failing gets 429
	// for its failures only: addresses are shared (a proxy, a mobile
	// carrier), and a stranger's wrong tokens must not lock out a valid one.
	token, ok := auth.Bearer(r.Header.Get("Authorization"))
	var tokenID string
	if ok {
		tokenID, ok = a.Verifier.Verify(r.Context(), token)
	}
	if !ok {
		if blocked, retry := a.authFails.Blocked(ip, now); blocked {
			tooMany(w, retry)
			return
		}
		a.authFails.Hit(ip, now)
		w.Header().Set("WWW-Authenticate", `Bearer realm="vigie"`)
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	setTokenID(r, tokenID)

	if allowed, retry := a.perToken.Hit(tokenID, now); !allowed {
		tooMany(w, retry)
		return
	}

	// JSON only: an HTML form cannot produce this content type, so a web
	// page cannot make a browser submit a request here.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return
	}
	var req checkRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	target, err := netguard.ParseTarget(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "url_refused")
		return
	}

	// At most one analysis per host at a time: the others wait for it and
	// are then answered from the cache.
	release, err := a.enter(r.Context(), strings.ToLower(target.Host))
	if err != nil {
		busy(w)
		return
	}
	defer release()

	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	case <-time.After(queueWait):
		busy(w)
		return
	case <-r.Context().Done():
		busy(w)
		return
	}

	ctx := r.Context()
	if req.Refresh {
		ctx = check.WithRefresh(ctx)
	}
	if p := req.Product; p != nil && len(p.Name) <= maxProductField && len(p.Brand) <= maxProductField {
		ctx = check.WithArticle(ctx, check.Article{Name: p.Name, Brand: p.Brand})
	}
	rep, err := a.Checker.Check(ctx, req.URL)
	if err != nil {
		// The reason is not echoed: it could describe the server's network.
		writeError(w, http.StatusBadRequest, "url_refused")
		return
	}
	a.count(r.Context(), now, rep)
	lang := i18n.Lang(req.Lang)
	if req.Lang == "" {
		lang = i18n.Lang(r.Header.Get("Accept-Language"))
	}
	writeJSON(w, http.StatusOK, view(rep, lang))
}

// count records that an answer was given: how many, of which verdict, how
// many from the cache. A failure to count never fails the answer.
func (a *api) count(ctx context.Context, now time.Time, rep *check.Report) {
	if a.Counter == nil {
		return
	}
	ctx, day := context.WithoutCancel(ctx), now.UTC().Format("2006-01-02")
	_ = a.Counter.Count(ctx, day, "verdict."+string(rep.Verdict))
	if rep.Cached {
		_ = a.Counter.Count(ctx, day, "cached")
	} else if rep.Remote {
		_ = a.Counter.Count(ctx, day, "remote")
	} else if rep.Unread != "" {
		// Why sites could not be read, without naming them.
		_ = a.Counter.Count(ctx, day, "unread."+rep.Unread)
	}
}

func view(rep *check.Report, lang string) checkResponse {
	out := checkResponse{
		Domain: rep.Domain, Verdict: string(rep.Verdict), VerdictLabel: i18n.Verdict(lang, string(rep.Verdict)),
		Score: rep.Score, Coverage: rep.Coverage, Reachable: rep.Reachable, Cached: rep.Cached, CheckedAt: rep.CheckedAt, Model: rep.Model,
		Signals: make([]signalView, 0, len(rep.Signals)),
		Links:   reviewLinks(rep.Domain, lang),
		Remote:  rep.Remote,
	}
	if rep.Unread != "" {
		out.Unread, out.Notice = rep.Unread, i18n.Message(lang, "unread_"+rep.Unread, nil)
	}
	if rep.Summary != nil {
		out.Summary = rep.Summary.EN
		if lang == "fr" {
			out.Summary = rep.Summary.FR
		}
	}
	for _, s := range rep.Signals {
		out.Signals = append(out.Signals, signalView{
			ID: s.ID, State: string(s.State), Penalty: s.Penalty, Code: s.Code, Params: s.Params,
			Message: i18n.Message(lang, s.Code, s.Params),
		})
	}
	out.Text = plainText(out, lang)
	return out
}

// enter waits until no other analysis of host is running, bounded by
// queueWait, and returns the function that ends this one.
func (a *api) enter(ctx context.Context, host string) (func(), error) {
	deadline := time.NewTimer(queueWait)
	defer deadline.Stop()
	for {
		a.mu.Lock()
		running, busy := a.inFlight[host]
		if !busy {
			done := make(chan struct{})
			a.inFlight[host] = done
			a.mu.Unlock()
			return func() {
				a.mu.Lock()
				delete(a.inFlight, host)
				a.mu.Unlock()
				close(done)
			}, nil
		}
		a.mu.Unlock()
		select {
		case <-running:
		case <-deadline.C:
			return nil, context.DeadlineExceeded
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func tooMany(w http.ResponseWriter, retry time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(int(retry.Seconds())+1, 1)))
	writeError(w, http.StatusTooManyRequests, "rate_limited")
}

func busy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	writeError(w, http.StatusServiceUnavailable, "busy")
}

// clientKey identifies the caller for the failed-authentication limiter:
// the IPv4 address, or the /64 of an IPv6 address. X-Forwarded-For is read
// only when the connection comes from a trusted proxy, and from the right,
// skipping trusted hops: the leftmost entries are whatever the client sent.
func clientKey(r *http.Request, trusted []netip.Prefix) string {
	addr := remoteAddr(r.RemoteAddr)
	if addr.IsValid() && inAny(addr, trusted) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			hop = hop.Unmap()
			addr = hop
			if !inAny(hop, trusted) {
				break
			}
		}
	}
	if !addr.IsValid() {
		return "unknown"
	}
	if addr.Is6() {
		p, _ := addr.Prefix(64)
		return p.String()
	}
	return addr.String()
}

func remoteAddr(s string) netip.Addr {
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		host = s
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

func inAny(a netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
