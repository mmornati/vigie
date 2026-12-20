package check

import (
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mmornati/vigie/internal/brands"
	"github.com/mmornati/vigie/internal/i18n"
	"github.com/mmornati/vigie/internal/legal"
	"github.com/mmornati/vigie/internal/llm"
	"github.com/mmornati/vigie/internal/signals"
	"github.com/mmornati/vigie/internal/site"
)

// RemoteRead is what one remote executor sent back about a site.
type RemoteRead struct {
	Report *Report
	// Pages is the start of the text of the pages it read, by kind; empty
	// unless it was asked for and the executor's owner allows it.
	Pages map[string]string
}

// completeWait bounds the wait for executors when this server already has an
// answer, only an incomplete one.
const completeWait = 25 * time.Second

// turnedAway reports whether a status says "not to you" rather than "there
// is no such page".
func turnedAway(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusUnavailableForLegalReasons, http.StatusServiceUnavailable:
		return true
	}
	return false
}

var (
	reRemoteCode     = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	reRemotePlatform = regexp.MustCompile(`^[a-z0-9_-]{0,24}$`)
	reRemoteParam    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,24}$`)
)

// remoteParams keeps numbers, booleans, short plain strings and short lists
// of those; anything else refuses the report.
func remoteParams(in map[string]any) (map[string]any, bool) {
	if len(in) == 0 {
		return nil, true
	}
	if len(in) > 8 {
		return nil, false
	}
	plain := func(v any) bool {
		switch x := v.(type) {
		case float64, bool, int:
			return true
		case string:
			// A short token (a country, a platform) or a brand this
			// server knows: nothing that reads as an address or a phrase.
			return reRemoteParam.MatchString(x) || brands.Listed(x)
		}
		return false
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if !reRemoteCode.MatchString(k) {
			return nil, false
		}
		if list, ok := v.([]any); ok {
			if len(list) > 8 {
				return nil, false
			}
			for _, e := range list {
				if !plain(e) {
					return nil, false
				}
			}
		} else if !plain(v) {
			return nil, false
		}
		out[k] = v
	}
	return out, true
}

// claimed returns the signals of a remote report about domain, when it has
// the shape of one. The executor is another machine: it is believed about
// what it found, never about what a report is. Ids, order and weights are
// this server's; states, codes and parameters are checked one by one.
func claimed(domain string, remote *Report) ([]signals.Result, bool) {
	shape := signals.All(signals.Evidence{})
	if remote == nil || !remote.Reachable || remote.Domain != domain ||
		len(remote.Signals) != len(shape) || !reRemotePlatform.MatchString(remote.Platform) {
		return nil, false
	}
	out := make([]signals.Result, len(shape))
	for i, local := range shape {
		r := remote.Signals[i]
		// A code this server has no sentence for would be shown as written:
		// an executor does not get to write to the people who ask.
		if r.ID != local.ID || !reRemoteCode.MatchString(r.Code) || !i18n.Has(r.Code) || r.Penalty < 0 || r.Penalty > signals.FullWeight(r.ID) {
			return nil, false
		}
		switch r.State {
		case signals.Hit:
		case signals.Clear, signals.Unknown:
			if r.Penalty != 0 {
				return nil, false
			}
		default:
			return nil, false
		}
		params, ok := remoteParams(r.Params)
		if !ok {
			return nil, false
		}
		out[i] = signals.Result{ID: local.ID, State: r.State, Penalty: r.Penalty, Code: r.Code, Params: params}
		out[i].Weight = signals.Weight(out[i])
	}
	return out, true
}

// complete puts what remote executors read into rep, next to what this
// server read itself, and returns the page text they sent for the pages not
// in own. Reads that do not have the shape of a report are dropped whole.
func complete(rep *Report, reads []RemoteRead, own map[string]string) map[string]string {
	local := rep.Signals
	var merged []signals.Result
	if rep.Reachable {
		merged = local
	}
	platform, used := rep.Platform, false
	extra := map[string]string{}
	for _, read := range reads {
		found, ok := claimed(rep.Domain, read.Report)
		if !ok {
			continue
		}
		if merged == nil {
			merged = found
		} else {
			merged = signals.Combine(merged, found)
		}
		if platform == "" {
			platform = read.Report.Platform
		}
		used = true
		for kind, text := range cleanPages(read.Pages) {
			if own[kind] == "" && extra[kind] == "" {
				extra[kind] = text
			}
		}
	}
	if !used {
		return nil
	}
	merged = append([]signals.Result(nil), merged...)
	for i := range merged {
		// The age of the domain was read here, from the registry: a remote
		// answer does not replace it.
		if merged[i].ID == "S1" && local[i].State != signals.Unknown {
			merged[i] = local[i]
		}
	}
	if rep.Reachable && len(extra) == 0 && reflect.DeepEqual(merged, local) {
		return nil // nothing was learnt
	}
	rep.Signals, rep.Platform = merged, platform
	rep.Reachable, rep.Unread, rep.Remote = true, "", true
	return extra
}

// excerptBudgets bounds, in bytes, the text of each page an executor may
// send: what the models are given at most, page by page.
var excerptBudgets = func() map[string]int {
	out := map[string]int{}
	for _, budgets := range []map[string]int{decideBudgets, extractBudgets} {
		for kind, n := range budgets {
			out[kind] = max(out[kind], n)
		}
	}
	return out
}()

// excerpts is the start of the text of each page of snap, as a model would
// be given it: cut, and without bank numbers.
func excerpts(snap *site.Snapshot) map[string]string {
	if snap == nil {
		return nil
	}
	out := map[string]string{}
	for kind, budget := range excerptBudgets {
		if text := llm.Excerpt(snap.Text(site.Kind(kind)), budget); text != "" {
			out[kind] = text
		}
	}
	return out
}

// cleanPages keeps, of the text an executor sent, the kinds of page this
// server knows, as plain text within the same budgets.
func cleanPages(in map[string]string) map[string]string {
	out := map[string]string{}
	for kind, budget := range excerptBudgets {
		text := strings.Map(func(r rune) rune {
			if r == '\n' || r == '\t' || !unicode.IsControl(r) {
				return r
			}
			return -1
		}, strings.ToValidUTF8(in[kind], ""))
		if text = llm.Excerpt(text, budget); text != "" {
			out[kind] = text
		}
	}
	return out
}

// withPages returns ev with the text of pages this server did not read
// itself. It serves the models only: the findings the rules draw from that
// text are the executor's, already in its report.
func withPages(ev signals.Evidence, rep *Report, extra map[string]string) signals.Evidence {
	snap := &site.Snapshot{Domain: ev.Domain, Platform: rep.Platform}
	if ev.Snapshot != nil {
		c := *ev.Snapshot
		snap = &c
	}
	pages := map[site.Kind]*site.Page{}
	for kind, p := range snap.Pages {
		pages[kind] = p
	}
	for kind, text := range extra {
		pages[site.Kind(kind)] = &site.Page{Kind: site.Kind(kind), Text: text}
	}
	snap.Pages = pages
	if snap.Lang == "" {
		snap.Lang = site.DetectLanguage(snap.AllText())
	}
	ev.Snapshot = snap
	ev.Legal = legal.Extract(snap.AllText(site.Legal, site.Terms, site.Contact))
	ev.Legal.AddContacts(snap.Text(site.Home))
	ev.Legal.AddStructured(snap.JSONLD)
	return ev
}

// onlyFromModel keeps, of the signals evaluated with a model's answers, what
// those answers changed. Text sent by an executor is cut and comes without
// the rest of the evidence (registers, product lists): evaluated again from
// it, a rule could "find" that something is missing. A country or a company
// name given by a model fills a gap and nothing else: base may know better.
func onlyFromModel(base, without, with []signals.Result) []signals.Result {
	out := append([]signals.Result(nil), base...)
	for i, r := range with {
		if reflect.DeepEqual(r, without[i]) {
			continue
		}
		switch r.ID {
		case "S8", "S9", "S10":
			out[i] = r
		default:
			if base[i].State == signals.Unknown {
				out[i] = r
			}
		}
	}
	return out
}
