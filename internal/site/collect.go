package site

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/mmornati/vigie/internal/netguard"
)

// Kind names the role of a page.
type Kind string

// Page kinds collected for the signals.
const (
	Home     Kind = "home"
	Legal    Kind = "legal"
	Terms    Kind = "terms"
	Returns  Kind = "returns"
	Shipping Kind = "shipping"
	Contact  Kind = "contact"
	About    Kind = "about"
)

// Page is one fetched page reduced to text.
type Page struct {
	Kind      Kind
	URL       string
	Text      string
	Truncated bool
}

// Shopify holds the storefront metadata a Shopify theme exposes.
type Shopify struct {
	Shop      string // "*.myshopify.com" handle
	ThemeName string
	Locale    string
	Currency  string
}

// Snapshot is everything collected from a shop's own pages.
type Snapshot struct {
	Domain    string
	BaseURL   string
	Platform  string // "shopify", "woocommerce", "prestashop" or ""
	Lang      string
	Title     string
	Hreflangs []string
	Shopify   Shopify
	Pages     map[Kind]*Page
}

// Text returns the text of a page kind, or "".
func (s *Snapshot) Text(k Kind) string {
	if p := s.Pages[k]; p != nil {
		return p.Text
	}
	return ""
}

// AllText concatenates the given kinds (all pages when none is given).
func (s *Snapshot) AllText(kinds ...Kind) string {
	if len(kinds) == 0 {
		kinds = []Kind{Home, Legal, Terms, Returns, Shipping, Contact, About}
	}
	var b strings.Builder
	for _, k := range kinds {
		b.WriteString(s.Text(k))
		b.WriteByte('\n')
	}
	return b.String()
}

// Getter is the guarded fetch function (netguard.Session.Get).
type Getter func(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)

// kindRules classify a link by its path or its anchor text. Order matters:
// the first matching kind wins for a link.
var kindRules = []struct {
	kind Kind
	re   *regexp.Regexp
}{
	{Legal, regexp.MustCompile(`(?i)mentions|legal-?notice|imprint|impressum|legal$|informations? l[ée]gales|colofon`)},
	{Returns, regexp.MustCompile(`(?i)retour|refund|return|rembours|r[ée]tractation`)},
	{Shipping, regexp.MustCompile(`(?i)livraison|exp[ée]dition|shipping|delivery|verzend`)},
	{Terms, regexp.MustCompile(`(?i)conditions|cgv|terms|algemene`)},
	{Contact, regexp.MustCompile(`(?i)contact`)},
	{About, regexp.MustCompile(`(?i)about|propos|notre-histoire|notre histoire|qui sommes|over-ons`)},
}

// shopifyDefaults are the standard policy URLs of a Shopify shop, tried when
// the home page links to no page of that kind.
var shopifyDefaults = map[Kind]string{
	Legal:    "/policies/legal-notice",
	Terms:    "/policies/terms-of-service",
	Returns:  "/policies/refund-policy",
	Shipping: "/policies/shipping-policy",
	Contact:  "/pages/contact",
}

var (
	reShopifyShop  = regexp.MustCompile(`Shopify\.shop\s*=\s*"([a-z0-9][a-z0-9-]{0,80}\.myshopify\.com)"`)
	reShopifyTheme = regexp.MustCompile(`Shopify\.theme\s*=\s*(\{[^;<]{0,600}\})`)
	reShopifyLoc   = regexp.MustCompile(`Shopify\.locale\s*=\s*"([A-Za-z-]{2,10})"`)
	reShopifyCur   = regexp.MustCompile(`Shopify\.currency\s*=\s*\{"active":"([A-Z]{3})"`)
)

// Collect builds a Snapshot from the already fetched home page and fetches
// the policy pages it links to, all on the same registrable domain.
func Collect(ctx context.Context, get Getter, domain string, home *netguard.Response) *Snapshot {
	doc := Parse(home.Body)
	snap := &Snapshot{
		Domain:    domain,
		BaseURL:   home.URL.Scheme + "://" + home.URL.Host,
		Lang:      doc.Lang,
		Title:     clip(doc.Title, 200),
		Hreflangs: doc.Hreflangs,
		// The home page keeps its header and footer: announcement bars and
		// contact details usually live there.
		Pages: map[Kind]*Page{Home: {Kind: Home, URL: home.URL.String(), Text: doc.Full, Truncated: home.Truncated}},
	}
	detectPlatform(snap, home)

	targets := discover(home.URL, domain, doc.Links)
	if snap.Platform == "shopify" {
		for kind, path := range shopifyDefaults {
			if _, ok := targets[kind]; !ok {
				targets[kind] = snap.BaseURL + path
			}
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, 4)
	for kind, u := range targets {
		wg.Add(1)
		go func(kind Kind, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			resp, err := get(ctx, u, "text/html")
			if err != nil || resp.Status != 200 {
				return
			}
			d := Parse(resp.Body)
			if len(d.Text) < 80 {
				return
			}
			mu.Lock()
			snap.Pages[kind] = &Page{Kind: kind, URL: resp.URL.String(), Text: d.Text, Truncated: resp.Truncated}
			mu.Unlock()
		}(kind, u)
	}
	wg.Wait()
	return snap
}

// discover picks at most one same-domain URL per page kind.
func discover(base *url.URL, domain string, links []Link) map[Kind]string {
	out := map[Kind]string{}
	for _, l := range links {
		if strings.HasPrefix(l.Href, "#") || strings.HasPrefix(l.Href, "mailto:") || strings.HasPrefix(l.Href, "tel:") || strings.HasPrefix(l.Href, "javascript:") {
			continue
		}
		u, err := base.Parse(l.Href)
		if err != nil {
			continue
		}
		target, err := netguard.ParseTarget(u.String())
		if err != nil || target.Domain != domain {
			continue
		}
		target.URL.RawQuery = ""
		path := strings.ToLower(target.URL.Path)
		if path == "/" || strings.Contains(path, "/products/") || strings.Contains(path, "/collections/") || strings.Contains(path, "/cart") {
			continue
		}
		for _, rule := range kindRules {
			if rule.re.MatchString(path) || rule.re.MatchString(l.Text) {
				if _, taken := out[rule.kind]; !taken {
					out[rule.kind] = target.URL.String()
				}
				break
			}
		}
	}
	return out
}

func detectPlatform(snap *Snapshot, home *netguard.Response) {
	body := home.Body
	if len(body) > 1<<20 {
		body = body[:1<<20]
	}
	s := string(body)
	switch {
	case strings.EqualFold(home.Header.Get("Powered-By"), "Shopify") || strings.Contains(s, "cdn.shopify.com") || reShopifyShop.MatchString(s):
		snap.Platform = "shopify"
	case strings.Contains(s, "wp-content/plugins/woocommerce") || strings.Contains(s, "woocommerce-"):
		snap.Platform = "woocommerce"
	case strings.Contains(s, "prestashop") || strings.Contains(s, "PrestaShop"):
		snap.Platform = "prestashop"
	}
	if snap.Platform != "shopify" {
		return
	}
	if m := reShopifyShop.FindStringSubmatch(s); m != nil {
		snap.Shopify.Shop = m[1]
	}
	if m := reShopifyLoc.FindStringSubmatch(s); m != nil {
		snap.Shopify.Locale = strings.ToLower(m[1])
	}
	if m := reShopifyCur.FindStringSubmatch(s); m != nil {
		snap.Shopify.Currency = m[1]
	}
	if m := reShopifyTheme.FindStringSubmatch(s); m != nil {
		var theme struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(m[1]), &theme) == nil {
			snap.Shopify.ThemeName = clip(theme.Name, 120)
		}
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
