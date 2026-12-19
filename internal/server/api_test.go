package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/config"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/netguard"
	"github.com/mmornati/vigie/internal/signals"
)

const goodToken = "vg_0a1b2c3d_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type fakeVerifier struct{ tokens map[string]string }

func (f fakeVerifier) Verify(_ context.Context, plaintext string) (string, bool) {
	id, ok := f.tokens[plaintext]
	return id, ok
}

type fakeChecker struct {
	refreshes atomic.Int32
	articles  atomic.Int32
	cached    bool
	calls     atomic.Int32
	running   atomic.Int32
	peak      atomic.Int32
	delay     time.Duration
}

func (f *fakeChecker) Check(ctx context.Context, rawURL string) (*check.Report, error) {
	f.calls.Add(1)
	if check.Refreshing(ctx) {
		f.refreshes.Add(1)
	}
	// An article of a listed brand leaves a mark in the context.
	if check.ArticleNamed(ctx) {
		f.articles.Add(1)
	}
	n := f.running.Add(1)
	defer f.running.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
		}
	}
	t, err := netguard.ParseTarget(rawURL)
	if err != nil {
		return nil, err
	}
	return &check.Report{Domain: t.Domain, Host: t.Host, Reachable: true, Verdict: "red", Score: 20, Coverage: 80, Cached: f.cached && !check.Refreshing(ctx),
		Signals: []signals.Result{{ID: "S1", State: signals.Hit, Penalty: 20, Code: "domain_age_lt_6m", Params: map[string]any{"months": 4}}}}, nil
}

type harness struct {
	h       http.Handler
	checker *fakeChecker
	counter *fakeCounter
	logs    *bytes.Buffer
	now     *time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	hn := &harness{checker: &fakeChecker{}, counter: &fakeCounter{counts: map[string]int{}}, logs: &bytes.Buffer{}, now: &now}
	api := &API{
		Checker:  hn.checker,
		Verifier: fakeVerifier{tokens: map[string]string{goodToken: "0a1b2c3d", goodToken[:len(goodToken)-1] + "B": "0b0b0b0b"}},
		Now:      func() time.Time { return *hn.now },
		Counter:  hn.counter,
	}
	hn.h = New(config.Config{CheckDeadline: time.Second}, slog.New(slog.NewJSONHandler(&lockedWriter{w: hn.logs}, nil)), api).Handler()
	return hn
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

type reqOpt func(*http.Request)

func bearer(tok string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}
func from(addr string) reqOpt { return func(r *http.Request) { r.RemoteAddr = addr } }
func header(k, v string) reqOpt {
	return func(r *http.Request) { r.Header.Set(k, v) }
}

func (hn *harness) post(body string, opts ...reqOpt) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/check", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.7:40000"
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	hn.h.ServeHTTP(rec, req)
	return rec
}

func TestCheckRequiresAuthentication(t *testing.T) {
	hn := newHarness(t)
	const body = `{"url":"https://shop.example.com/"}`
	cases := map[string][]reqOpt{
		"no header":    nil,
		"wrong token":  {bearer("vg_ffffffff_" + strings.Repeat("A", 43))},
		"empty bearer": {header("Authorization", "Bearer ")},
		"basic auth":   {header("Authorization", "Basic dmlnaWU6dmlnaWU=")},
		"token in body": {func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(`{"url":"https://a.fr","token":"` + goodToken + `"}`))
		}},
		"token in query": {func(r *http.Request) { r.URL.RawQuery = "token=" + goodToken }},
		"cookie":         {header("Cookie", "token="+goodToken)},
	}
	i := 0
	for name, opts := range cases {
		i++
		// A distinct client each time, so the failure limiter is not what answers.
		rec := hn.post(body, append(opts, from("198.51.100."+string(rune('0'+i))+":1"))...)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: status %d", name, rec.Code)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"unauthorized"}` {
			t.Errorf("%s: body %s", name, got)
		}
	}
	if n := hn.checker.calls.Load(); n != 0 {
		t.Fatalf("the checker ran %d times without authentication", n)
	}
}

func TestCheckHappyPath(t *testing.T) {
	hn := newHarness(t)
	rec := hn.post(`{"url":"https://shop.example.com/produit?id=1","lang":"fr"}`, bearer(goodToken))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out checkResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Domain != "example.com" || out.Verdict != "red" || out.VerdictLabel != "Risque élevé" || out.Score != 20 {
		t.Errorf("response: %+v", out)
	}
	if len(out.Signals) != 1 || out.Signals[0].Message != "Le nom de domaine a été créé il y a 4 mois." {
		t.Errorf("signals: %+v", out.Signals)
	}
	// English through Accept-Language when the body gives no language.
	rec = hn.post(`{"url":"https://shop.example.com/"}`, bearer(goodToken), header("Accept-Language", "en-GB,en;q=0.9"))
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.VerdictLabel != "High risk" {
		t.Errorf("label = %q", out.VerdictLabel)
	}
	for k := range rec.Header() {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Errorf("CORS header %s", k)
		}
	}
}

func TestCheckRejectsBadRequests(t *testing.T) {
	hn := newHarness(t)
	cases := []struct {
		name string
		body string
		opts []reqOpt
		want int
		code string
	}{
		{"form post", "url=https://a.fr", []reqOpt{header("Content-Type", "application/x-www-form-urlencoded")}, 415, "unsupported_media_type"},
		{"text/plain json", `{"url":"https://a.fr"}`, []reqOpt{header("Content-Type", "text/plain")}, 415, "unsupported_media_type"},
		{"not json", `hello`, nil, 400, "invalid_request"},
		{"unknown field", `{"url":"https://a.fr","debug":true}`, nil, 400, "invalid_request"},
		{"two documents", `{"url":"https://a.fr"}{"url":"https://b.fr"}`, nil, 400, "invalid_request"},
		{"wrong type", `{"url":["https://a.fr"]}`, nil, 400, "invalid_request"},
		{"too large", `{"url":"https://a.fr/` + strings.Repeat("a", 5000) + `"}`, nil, 413, "request_too_large"},
		{"empty url", `{"url":""}`, nil, 400, "url_refused"},
		{"loopback", `{"url":"http://127.0.0.1/"}`, nil, 400, "url_refused"},
		{"metadata", `{"url":"http://169.254.169.254/latest/meta-data/"}`, nil, 400, "url_refused"},
		{"localhost", `{"url":"http://localhost:8080/healthz"}`, nil, 400, "url_refused"},
		{"file", `{"url":"file:///etc/passwd"}`, nil, 400, "url_refused"},
		{"credentials", `{"url":"https://user:pw@shop.example.com/"}`, nil, 400, "url_refused"},
		{"decimal ip", `{"url":"http://2130706433/"}`, nil, 400, "url_refused"},
	}
	for _, c := range cases {
		rec := hn.post(c.body, append([]reqOpt{bearer(goodToken)}, c.opts...)...)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%s: %d %s", c.name, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		// Error bodies carry a code and nothing else.
		var m map[string]string
		if json.Unmarshal(rec.Body.Bytes(), &m) != nil || len(m) != 1 {
			t.Errorf("%s: error body is not a single code: %s", c.name, rec.Body)
		}
	}
	if n := hn.checker.calls.Load(); n != 0 {
		t.Fatalf("the checker ran %d times on refused requests", n)
	}
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		req := httptest.NewRequest(m, "/v1/check", nil)
		req.Header.Set("Authorization", "Bearer "+goodToken)
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec := httptest.NewRecorder()
		hn.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s /v1/check: %d", m, rec.Code)
		}
	}
}

func TestPerTokenRateLimit(t *testing.T) {
	hn := newHarness(t)
	const body = `{"url":"https://shop.example.com/"}`
	for i := 0; i < checksPerTokenPerHour; i++ {
		if rec := hn.post(body, bearer(goodToken)); rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	rec := hn.post(body, bearer(goodToken))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("31st request: %d", rec.Code)
	}
	// Another person's token is unaffected.
	if rec := hn.post(body, bearer(goodToken[:len(goodToken)-1]+"B")); rec.Code != http.StatusOK {
		t.Fatalf("other token: %d", rec.Code)
	}
	*hn.now = hn.now.Add(time.Hour)
	if rec := hn.post(body, bearer(goodToken)); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d", rec.Code)
	}
}

func TestFailedAuthenticationLockout(t *testing.T) {
	hn := newHarness(t)
	const body = `{"url":"https://shop.example.com/"}`
	attacker := from("203.0.113.9:5555")
	for i := 0; i < authFailuresPerMinute; i++ {
		if rec := hn.post(body, attacker, bearer("vg_00000000_"+strings.Repeat("x", 43))); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	// Locked out: the next wrong token is refused before it is counted.
	if rec := hn.post(body, attacker, bearer("vg_00000000_"+strings.Repeat("y", 43))); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("locked-out client got %d", rec.Code)
	}
	// An address is shared (a proxy, a carrier): the right token coming
	// from the same one still works, or anybody could lock the family out.
	if rec := hn.post(body, attacker, bearer(goodToken)); rec.Code != http.StatusOK {
		t.Fatalf("valid token behind the locked-out address got %d", rec.Code)
	}
	// Someone else is not affected.
	if rec := hn.post(body, bearer(goodToken)); rec.Code != http.StatusOK {
		t.Fatalf("other client: %d", rec.Code)
	}
	*hn.now = hn.now.Add(time.Minute)
	if rec := hn.post(body, attacker, bearer(goodToken)); rec.Code != http.StatusOK {
		t.Fatalf("after the window: %d", rec.Code)
	}
}

func TestClientKey(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	mk := func(remote string, xff ...string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/v1/check", nil)
		r.RemoteAddr = remote
		for _, x := range xff {
			r.Header.Add("X-Forwarded-For", x)
		}
		return r
	}
	cases := []struct {
		name string
		r    *http.Request
		want string
	}{
		{"direct", mk("203.0.113.9:1"), "203.0.113.9"},
		{"direct client lying", mk("203.0.113.9:1", "1.2.3.4"), "203.0.113.9"},
		{"through proxy", mk("10.0.0.2:1", "198.51.100.7"), "198.51.100.7"},
		{"spoofed left entry", mk("10.0.0.2:1", "1.2.3.4, 198.51.100.7"), "198.51.100.7"},
		{"two trusted hops", mk("10.0.0.2:1", "198.51.100.7, 10.0.0.3"), "198.51.100.7"},
		{"garbage header", mk("10.0.0.2:1", "not-an-ip"), "10.0.0.2"},
		{"ipv6 grouped by /64", mk("[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:1"), "2001:db8:1:2::/64"},
		{"mapped ipv4", mk("[::ffff:203.0.113.9]:1"), "203.0.113.9"},
	}
	for _, c := range cases {
		if got := clientKey(c.r, proxies); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestConcurrencyAndSingleFlight(t *testing.T) {
	hn := newHarness(t)
	hn.checker.delay = 150 * time.Millisecond
	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Twelve different hosts at once: at most four run together.
			url := `{"url":"https://shop` + string(rune('a'+i)) + `.example.com/"}`
			codes[i] = hn.post(url, bearer(goodToken)).Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Errorf("request %d: %d", i, c)
		}
	}
	if p := hn.checker.peak.Load(); p > concurrentChecks {
		t.Fatalf("%d analyses ran at once, limit %d", p, concurrentChecks)
	}

	// The same host requested five times at once is never analysed twice in parallel.
	hn.checker.peak.Store(0)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hn.post(`{"url":"https://same.example.com/"}`, bearer(goodToken))
		}()
	}
	wg.Wait()
	if p := hn.checker.peak.Load(); p != 1 {
		t.Fatalf("same host analysed %d times in parallel", p)
	}
}

func TestAccessLogHoldsNoURLNoAddressNoToken(t *testing.T) {
	hn := newHarness(t)
	hn.post(`{"url":"https://secret-shop.example.com/panier?client=42"}`, bearer(goodToken), from("198.51.100.77:1234"))
	hn.post(`{"url":"https://secret-shop.example.com/"}`, bearer("vg_deadbeef_"+strings.Repeat("z", 43)), from("198.51.100.78:1234"))
	logs := hn.logs.String()
	if !strings.Contains(logs, `"route":"POST /v1/check"`) || !strings.Contains(logs, `"token":"0a1b2c3d"`) {
		t.Fatalf("access log missing expected fields: %s", logs)
	}
	for _, leak := range []string{"secret-shop", "panier", "client=42", "198.51.100.77", "198.51.100.78", goodToken, strings.Repeat("z", 43), "AAAAAAAA"} {
		if strings.Contains(logs, leak) {
			t.Errorf("access log contains %q: %s", leak, logs)
		}
	}
}

func TestNoCheckEndpointWithoutAuthentication(t *testing.T) {
	for name, api := range map[string]*API{
		"nil":         nil,
		"no verifier": {Checker: &fakeChecker{}},
		"no checker":  {Verifier: fakeVerifier{}},
	} {
		h := New(config.Config{CheckDeadline: time.Second}, slog.New(slog.NewTextHandler(io.Discard, nil)), api).Handler()
		req := httptest.NewRequest(http.MethodPost, "/v1/check", strings.NewReader(`{"url":"https://a.fr"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: the endpoint exists without full authentication wiring (status %d)", name, rec.Code)
		}
	}
}

func TestPlainText(t *testing.T) {
	out := checkResponse{Domain: "boutique-fixture.fr", VerdictLabel: "Risque élevé", Score: 0, Coverage: 90, Signals: []signalView{
		{State: "hit", Message: "Le nom de domaine a été créé il y a 4 mois."},
		{State: "clear", Message: "Le vendeur est identifié."},
		{State: "unknown", Message: "Non vérifié."},
	}}
	want := "Risque élevé — boutique-fixture.fr\nScore 0/100 · 90 % des vérifications ont pu être faites\n• Le nom de domaine a été créé il y a 4 mois."
	if got := plainText(out, "fr"); got != want {
		t.Fatalf("plainText:\n got %q\nwant %q", got, want)
	}
	if got := plainText(checkResponse{Domain: "a.fr", VerdictLabel: "No worrying signal", Score: 100, Coverage: 80}, "en"); got != "No worrying signal — a.fr\nScore 100/100 · 80 % of checks could be run" {
		t.Fatalf("plainText en: %q", got)
	}
}

type fakeCounter struct {
	mu     sync.Mutex
	counts map[string]int
	fail   bool
}

func (f *fakeCounter) Count(_ context.Context, day, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("database is locked")
	}
	f.counts[day+" "+name]++
	return nil
}

func TestRefreshIsAskedOnlyWhenTheClientSaysSo(t *testing.T) {
	hn := newHarness(t)
	hn.checker.cached = true
	var out checkResponse
	rec := hn.post(`{"url":"https://shop.example.com/"}`, bearer(goodToken))
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || !out.Cached || hn.checker.refreshes.Load() != 0 {
		t.Fatalf("ordinary check: %d, cached=%v, refreshes=%d", rec.Code, out.Cached, hn.checker.refreshes.Load())
	}
	rec = hn.post(`{"url":"https://shop.example.com/","refresh":true}`, bearer(goodToken))
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out.Cached || hn.checker.refreshes.Load() != 1 {
		t.Errorf("refresh: %d, cached=%v, refreshes=%d", rec.Code, out.Cached, hn.checker.refreshes.Load())
	}
	// Not a boolean: refused like any malformed body.
	if rec = hn.post(`{"url":"https://shop.example.com/","refresh":"yes"}`, bearer(goodToken)); rec.Code != http.StatusBadRequest {
		t.Errorf("status %d", rec.Code)
	}
	// A refresh is a check like another for the hourly limit.
	for i := 0; i < checksPerTokenPerHour; i++ {
		rec = hn.post(`{"url":"https://shop.example.com/","refresh":true}`, bearer(goodToken))
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status %d after the limit", rec.Code)
	}
}

func TestAnswersAreCountedWithoutSiteOrPerson(t *testing.T) {
	hn := newHarness(t)
	counter := hn.counter
	hn.post(`{"url":"https://shop.example.com/"}`, bearer(goodToken))
	hn.checker.cached = true
	hn.post(`{"url":"https://other.example.org/"}`, bearer(goodToken))
	hn.post(`{"url":"not a url"}`, bearer(goodToken))
	hn.post(`{"url":"https://shop.example.com/"}`, bearer("vg_00000000_nope"))
	day := hn.now.UTC().Format("2006-01-02")
	want := map[string]int{day + " verdict.red": 2, day + " cached": 1}
	if !reflect.DeepEqual(counter.counts, want) {
		t.Errorf("got %v, want %v", counter.counts, want)
	}
	// A counter that fails never fails an answer.
	counter.fail = true
	if rec := hn.post(`{"url":"https://shop.example.com/"}`, bearer(goodToken)); rec.Code != http.StatusOK {
		t.Errorf("status %d", rec.Code)
	}
}

func TestProductOfTheOpenPageIsPassedOn(t *testing.T) {
	hn := newHarness(t)
	rec := hn.post(`{"url":"https://shop.example.com/","product":{"name":"Golden Goose - Superstar","brand":"Ma boutique"}}`, bearer(goodToken))
	if rec.Code != http.StatusOK || hn.checker.articles.Load() != 1 {
		t.Fatalf("a product of a listed brand: %d, articles=%d", rec.Code, hn.checker.articles.Load())
	}
	rec = hn.post(`{"url":"https://shop.example.com/","product":{"name":"Sac en toile"}}`, bearer(goodToken))
	if rec.Code != http.StatusOK || hn.checker.articles.Load() != 1 {
		t.Errorf("a product of no listed brand: %d, articles=%d", rec.Code, hn.checker.articles.Load())
	}
	long := strings.Repeat("Nike ", 100)
	rec = hn.post(`{"url":"https://shop.example.com/","product":{"name":"`+long+`"}}`, bearer(goodToken))
	if rec.Code != http.StatusOK || hn.checker.articles.Load() != 1 {
		t.Errorf("an oversized product is ignored, not refused: %d, articles=%d", rec.Code, hn.checker.articles.Load())
	}
	for _, body := range []string{
		`{"url":"https://shop.example.com/","product":"Nike"}`,
		`{"url":"https://shop.example.com/","product":{"name":"Nike","price":12}}`,
	} {
		if rec = hn.post(body, bearer(goodToken)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, rec.Code)
		}
	}
}

func TestAnswerSaysWhyASiteWasNotReadAndWhereReviewsAre(t *testing.T) {
	rep := &check.Report{Domain: "shop.example.com", Verdict: "unknown", Unread: check.UnreadRefused}
	fr := view(rep, "fr")
	if fr.Unread != "refused" || !strings.Contains(fr.Notice, "refusé") || !strings.Contains(fr.Text, fr.Notice) {
		t.Errorf("notice: %q %q\n%s", fr.Unread, fr.Notice, fr.Text)
	}
	if len(fr.Links) != 2 || fr.Links[0].URL != "https://fr.trustpilot.com/search?query=shop.example.com" ||
		fr.Links[1].URL != "https://www.signal-arnaques.com/?q=shop.example.com" {
		t.Errorf("links: %+v", fr.Links)
	}
	en := view(&check.Report{Domain: "shop.example.com", Verdict: "green", Reachable: true}, "en")
	if en.Unread != "" || en.Notice != "" || len(en.Links) != 2 || !strings.HasPrefix(en.Links[0].URL, "https://www.trustpilot.com/") {
		t.Errorf("a site that was read: %+v", en)
	}
	for _, code := range []string{check.UnreadRefused, check.UnreadMissing, check.UnreadServerError, check.UnreadTimeout, check.UnreadNoConnection, check.UnreadNotAPage} {
		for _, lang := range []string{"fr", "en"} {
			if msg := i18n.Message(lang, "unread_"+code, nil); msg == "unread_"+code || msg == "" {
				t.Errorf("no %s sentence for %s", lang, code)
			}
		}
	}
}
