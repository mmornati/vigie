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
	// JSONLD are the schema.org blocks of the pages read, home page first.
	JSONLD []string
	// Catalogue is the address of a page that lists products, when the home
	// page links to one.
	Catalogue string
	// Trackers are the advertising accounts the home page reports to
	// ("meta:<pixel id>", "tiktok:<pixel id>", "googleads:AW-<id>"). Shops
	// run by one operator often share them.
	Trackers []string
	// Absent holds the kinds of page the site itself said it does not have:
	// the address the page would be at answered 404 or 410. It tells a shop
	// without a legal notice from a shop that could not be browsed.
	Absent map[Kind]bool
}

var (
	reMetaPixel   = regexp.MustCompile(`fbq\(\s*['"]init['"]\s*,\s*['"](\d{10,20})['"]`)
	reTikTokPixel = regexp.MustCompile(`ttq\.load\(\s*['"]([A-Z0-9]{16,24})['"]`)
	reGoogleAds   = regexp.MustCompile(`['"=](AW-\d{8,12})\b`)
)

// maxTrackers bounds what is kept from one page.
const maxTrackers = 6

// trackers reads the advertising accounts named in a page's scripts.
// Analytics and tag-manager identifiers are left out: themes and apps ship
// their vendor's own, which says nothing about who runs the shop.
func trackers(body string) []string {
	var out []string
	seen := map[string]bool{}
	for _, src := range []struct {
		kind string
		re   *regexp.Regexp
	}{{"meta", reMetaPixel}, {"tiktok", reTikTokPixel}, {"googleads", reGoogleAds}} {
		for _, m := range src.re.FindAllStringSubmatch(body, maxTrackers) {
			if id := src.kind + ":" + m[1]; !seen[id] && len(out) < maxTrackers {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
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
// the first matching kind wins for a link. A strong match names the page
// itself ("mentions légales", "CGV"); a weak one is a word that also appears
// in unrelated links ("conditions des offres en cours").
var kindRules = []struct {
	kind         Kind
	strong, weak *regexp.Regexp
}{
	{Legal,
		regexp.MustCompile(`(?i)mentions[- ]l[ée]gales|legal-?notice|imprint|impressum|informations?[- ]l[ée]gales|colofon|note[- ]legali|aviso[- ]legal|anbieterkennzeichnung`),
		regexp.MustCompile(`(?i)mentions|legal$`)},
	{Returns,
		regexp.MustCompile(`(?i)politique[- ]de[- ]retour|retours?[- ]et[- ]|faire[- ]un[- ]retour|refund|returns?[- ]policy|rembours|r[ée]tractation|\bresi\b|\breso\b|recesso|r[üu]cksend|r[üu]ckgabe|widerruf|devoluci|retourneren`),
		regexp.MustCompile(`(?i)retour|return`)},
	{Shipping,
		regexp.MustCompile(`(?i)politique[- ]d[- ']exp[ée]dition|livraison|exp[ée]dition|shipping|delivery|verzend|spedizion|consegna|versand|lieferung|\benv[ií]os?\b`),
		nil},
	{Terms,
		regexp.MustCompile(`(?i)\bcgv\b|conditions[- ]g[ée]n[ée]rales|terms|algemene|\bagb\b|condizioni[- ]generali|termini|condiciones[- ]generales`),
		regexp.MustCompile(`(?i)\bconditions\b|\bcondizioni\b`)},
	{Contact, regexp.MustCompile(`(?i)contact|contatt|kontakt`), nil},
	{About,
		regexp.MustCompile(`(?i)about|propos|notre-histoire|notre histoire|qui sommes|over-ons|chi[- ]siamo|[üu]ber[- ]uns|quienes[- ]somos`),
		nil},
}

// maxAnchorText is the longest anchor text read as the name of a page: a
// longer one is a sentence (a promotion banner), not a menu entry.
const maxAnchorText = 60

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
	snap.JSONLD = append(snap.JSONLD, doc.JSONLD...)
	detectPlatform(snap, home)
	snap.Catalogue = catalogue(home.URL, domain, doc.Links)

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
			if err == nil && (resp.Status == 404 || resp.Status == 410) {
				mu.Lock()
				if snap.Absent == nil {
					snap.Absent = map[Kind]bool{}
				}
				snap.Absent[kind] = true
				mu.Unlock()
			}
			if err != nil || resp.Status != 200 {
				return
			}
			d := Parse(resp.Body)
			if len(d.Text) < 80 {
				return
			}
			mu.Lock()
			snap.Pages[kind] = &Page{Kind: kind, URL: resp.URL.String(), Text: d.Text, Truncated: resp.Truncated}
			if (kind == Legal || kind == Contact || kind == About) && len(snap.JSONLD) < 3*maxJSONLDBlocks {
				snap.JSONLD = append(snap.JSONLD, d.JSONLD...)
			}
			mu.Unlock()
		}(kind, u)
	}
	wg.Wait()
	return snap
}

var reCatalogue = regexp.MustCompile(`(?i)^/(?:[a-z]{2}/)?(?:collections(?:/all)?|shop|boutique|catalogue|catalog|products|produits|tous-les-produits|all-products|promotions?|soldes|sale|nouveaut[ée]s|new|angebote|prodotti|productos|producten)/?$`)

// catalogue returns the first same-domain link of the home page that leads
// to a list of products, or "".
func catalogue(base *url.URL, domain string, links []Link) string {
	for _, l := range links {
		u, err := base.Parse(l.Href)
		if err != nil {
			continue
		}
		target, err := netguard.ParseTarget(u.String())
		if err != nil || target.Domain != domain || !reCatalogue.MatchString(target.URL.Path) {
			continue
		}
		target.URL.RawQuery, target.URL.Fragment = "", ""
		return target.URL.String()
	}
	return ""
}

// discover picks at most one same-domain URL per page kind: the first
// strong match, or failing that the first weak one.
func discover(base *url.URL, domain string, links []Link) map[Kind]string {
	out := map[Kind]string{}
	strength := map[Kind]int{}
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
		text := l.Text
		if len([]rune(text)) > maxAnchorText {
			text = ""
		}
		for _, rule := range kindRules {
			got := 0
			switch {
			case rule.strong.MatchString(path) || rule.strong.MatchString(text):
				got = 2
			case rule.weak != nil && (rule.weak.MatchString(path) || rule.weak.MatchString(text)):
				got = 1
			}
			if got == 0 {
				continue
			}
			if got > strength[rule.kind] {
				out[rule.kind], strength[rule.kind] = target.URL.String(), got
			}
			break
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
	snap.Trackers = trackers(s)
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
