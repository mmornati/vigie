package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/netguard"
)

// Recorder keeps every answer a live check received, so that the check can
// be replayed offline as a fixture. It backs "vigie record".
//
// What it saves is the shop's real pages and its real registration data. A
// recording is a working copy for the person who made it: it must be
// rewritten with invented names before anything is committed (see
// CONTRIBUTING.md, "Fixtures are invented").
type Recorder struct {
	mu     sync.Mutex
	routes map[string]saved
	mx     map[string]bool
}

type saved struct {
	status int
	header map[string]string
	body   []byte
}

// keptHeaders are the response headers the pipeline reads.
var keptHeaders = []string{"Content-Type", "Powered-By"}

// NewRecorder returns an empty recorder.
func NewRecorder() *Recorder {
	return &Recorder{routes: map[string]saved{}, mx: map[string]bool{}}
}

// Session wraps a fetch session: every answer goes through unchanged and is
// kept under the address that was asked for.
func (r *Recorder) Session(inner check.Session) check.Session {
	return &recordingSession{r: r, inner: inner}
}

type recordingSession struct {
	r     *Recorder
	inner check.Session
}

func (s *recordingSession) Restrict(domain string) { s.inner.Restrict(domain) }

func (s *recordingSession) Get(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error) {
	resp, err := s.inner.Get(ctx, rawURL, accept...)
	if err != nil {
		return resp, err
	}
	sv := saved{status: resp.Status, header: map[string]string{}, body: resp.Body}
	for _, h := range keptHeaders {
		if v := resp.Header.Get(h); v != "" {
			sv.header[h] = v
		}
	}
	if strings.Contains(sv.header["Content-Type"], "rdap") || strings.Contains(rawURL, "/domain/") {
		sv.body = reduceRDAP(sv.body)
	}
	s.r.mu.Lock()
	s.r.routes[rawURL] = sv
	s.r.mu.Unlock()
	return resp, nil
}

// DNS wraps a resolver and remembers which domains receive mail.
func (r *Recorder) DNS(inner interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}) *RecordingDNS {
	return &RecordingDNS{r: r, inner: inner}
}

// RecordingDNS is the resolver returned by Recorder.DNS.
type RecordingDNS struct {
	r     *Recorder
	inner interface {
		LookupMX(ctx context.Context, name string) ([]*net.MX, error)
		LookupHost(ctx context.Context, host string) ([]string, error)
	}
}

// LookupMX implements mailcheck.DNS.
func (d *RecordingDNS) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	mx, err := d.inner.LookupMX(ctx, name)
	if err == nil && len(mx) > 0 {
		d.r.mu.Lock()
		d.r.mx[name] = true
		d.r.mu.Unlock()
	}
	return mx, err
}

// LookupHost implements mailcheck.DNS.
func (d *RecordingDNS) LookupHost(ctx context.Context, host string) ([]string, error) {
	return d.inner.LookupHost(ctx, host)
}

// reduceRDAP keeps what Vigie reads from a registration record (dates,
// roles, names, country) and drops the rest: e-mail addresses, phone
// numbers and street addresses never reach the disk. A body that is not
// such a record is returned unchanged.
func reduceRDAP(body []byte) []byte {
	var doc struct {
		LDHName string `json:"ldhName"`
		Events  []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
		Entities []struct {
			Roles      []string          `json:"roles"`
			VCardArray []json.RawMessage `json:"vcardArray"`
		} `json:"entities"`
	}
	if json.Unmarshal(body, &doc) != nil || (len(doc.Events) == 0 && len(doc.Entities) == 0) {
		return body
	}
	type entity struct {
		Roles      []string `json:"roles"`
		VCardArray []any    `json:"vcardArray,omitempty"`
	}
	out := struct {
		ObjectClassName string   `json:"objectClassName"`
		LDHName         string   `json:"ldhName"`
		Events          any      `json:"events"`
		Entities        []entity `json:"entities"`
	}{ObjectClassName: "domain", LDHName: doc.LDHName, Events: doc.Events}
	for _, e := range doc.Entities {
		kept := entity{Roles: e.Roles}
		if len(e.VCardArray) == 2 {
			var props [][]json.RawMessage
			if json.Unmarshal(e.VCardArray[1], &props) == nil {
				card := []any{[]any{"version", map[string]any{}, "text", "4.0"}}
				for _, p := range props {
					if len(p) < 4 {
						continue
					}
					var name string
					_ = json.Unmarshal(p[0], &name)
					switch strings.ToLower(name) {
					case "fn", "org":
						card = append(card, []any{name, map[string]any{}, "text", p[3]})
					case "adr":
						var params struct {
							CC string `json:"cc"`
						}
						_ = json.Unmarshal(p[1], &params)
						if params.CC != "" {
							card = append(card, []any{"adr", map[string]any{"cc": params.CC}, "text", []string{"", "", "", "", "", "", ""}})
						}
					}
				}
				kept.VCardArray = []any{"vcard", card}
			}
		}
		out.Entities = append(out.Entities, kept)
	}
	reduced, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return body
	}
	return append(reduced, '\n')
}

var reUnsafeName = regexp.MustCompile(`[^a-z0-9]+`)

// Write saves the recording under dir as a fixture: one file per answer and
// a fixture.json that expects exactly what rep says. dir must not exist or
// must be empty.
func (r *Recorder) Write(dir, sharedURL string, rep *check.Report) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	f := Fixture{URL: sharedURL, Now: rep.CheckedAt.UTC().Truncate(time.Second), Expect: string(rep.Verdict),
		Signals: map[string]string{}, Routes: map[string]Route{}}
	for _, s := range rep.Signals {
		f.Signals[s.ID] = string(s.State) + "/" + s.Code
	}
	for d := range r.mx {
		f.MX = append(f.MX, d)
	}
	sort.Strings(f.MX)

	urls := make([]string, 0, len(r.routes))
	for u := range r.routes {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	used := map[string]bool{"fixture.json": true}
	for _, u := range urls {
		sv := r.routes[u]
		name := fileName(u, sv, used)
		if err := os.WriteFile(filepath.Join(dir, name), sv.body, 0o600); err != nil {
			return err
		}
		route := Route{File: name, Header: sv.header}
		if sv.status != 200 {
			route.Status = sv.status
		}
		if len(route.Header) == 0 {
			route.Header = nil
		}
		f.Routes[u] = route
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "fixture.json"), append(raw, '\n'), 0o600)
}

// fileName derives a readable, unique file name from an address.
func fileName(rawURL string, sv saved, used map[string]bool) string {
	ext := ".html"
	if ct := sv.header["Content-Type"]; strings.Contains(ct, "json") || json.Valid(sv.body) {
		ext = ".json"
	}
	rest := rawURL
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	host, path, _ := strings.Cut(rest, "/")
	base := reUnsafeName.ReplaceAllString(strings.ToLower(path), "-")
	base = strings.Trim(base, "-")
	switch {
	case base == "":
		base = "home"
	case ext == ".json":
		// Answers of other hosts (registers) carry the host in their name.
		base = reUnsafeName.ReplaceAllString(strings.ToLower(host), "-") + "-" + base
	}
	if len(base) > 60 {
		base = base[:60]
	}
	name := base + ext
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s-%d%s", base, i, ext)
	}
	used[name] = true
	return name
}
