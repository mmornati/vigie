// Package products computes discount and catalogue-age statistics from the
// product data a shop exposes.
package products

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/brands"
	"github.com/mmornati/vigie/internal/netguard"
)

// ErrUnavailable means no product source could be read; signals depending on
// product data must report "unknown".
var ErrUnavailable = errors.New("products: no usable source")

// Stats summarises a product sample.
type Stats struct {
	Source     string // "shopify", "woocommerce" or "html"
	Sampled    int    // products with a usable price
	Discounted int    // products sold below their reference price
	// MedianDiscount is the median reduction among discounted products, 0..1.
	MedianDiscount float64
	// Oldest and Newest are product creation dates; zero when unknown.
	Oldest time.Time
	Newest time.Time
	// Named is how many products came with a title, and Brands how many of
	// them name each widely counterfeited brand (names from Vigie's own
	// list, never the shop's text). Both are zero when prices were read
	// from HTML, where titles are not reliable.
	Named  int
	Brands map[string]int
}

// DiscountedShare is Discounted/Sampled, or 0 for an empty sample.
func (s Stats) DiscountedShare() float64 {
	if s.Sampled == 0 {
		return 0
	}
	return float64(s.Discounted) / float64(s.Sampled)
}

// Getter is the guarded fetch function (netguard.Session.Get).
type Getter func(ctx context.Context, rawURL string, accept ...string) (*netguard.Response, error)

// Listing is what the shop's own pages can tell about prices when no feed
// answers: the home page already fetched, and the address of a page that
// lists products, if the home page links to one.
type Listing struct {
	Home      []byte
	Catalogue string
}

// minSample is the smallest sample S5 accepts; below it, a second listing
// page is worth one more request.
const minSample = 20

// Collect tries the sources in order (plan 3.4). Each source gets one
// request and no retry: a 429 simply moves on. With an unknown platform both
// feeds are tried; with a detected one, only its own. When no feed answers,
// the prices printed on the shop's pages are read.
func Collect(ctx context.Context, get Getter, baseURL, platform string, pages Listing) (Stats, error) {
	type source struct {
		platform, path string
		parse          func([]byte) (Stats, error)
	}
	sources := []source{
		{"shopify", "/products.json?limit=100", ParseShopify},
		{"woocommerce", "/wp-json/wc/store/v1/products?per_page=100", ParseWooCommerce},
	}
	for _, src := range sources {
		if platform != "" && src.platform != platform {
			continue
		}
		resp, err := get(ctx, baseURL+src.path, "application/json")
		if err != nil || resp.Status != 200 {
			continue
		}
		st, err := src.parse(resp.Body)
		if err == nil && st.Sampled > 0 {
			return st, nil
		}
	}
	st := ParseHTML(pages.Home)
	if st.Sampled < minSample && pages.Catalogue != "" {
		if resp, err := get(ctx, pages.Catalogue, "text/html"); err == nil && resp.Status == 200 {
			if more := ParseHTML(resp.Body); more.Sampled > st.Sampled {
				st = more
			}
		}
	}
	if st.Sampled > 0 {
		return st, nil
	}
	return Stats{}, ErrUnavailable
}

type shopifyProduct struct {
	Title     string `json:"title"`
	Vendor    string `json:"vendor"`
	CreatedAt string `json:"created_at"`
	Variants  []struct {
		Price          string  `json:"price"`
		CompareAtPrice *string `json:"compare_at_price"`
	} `json:"variants"`
}

// ParseShopify reads a Shopify /products.json document. It decodes product
// by product, so a body cut by the size cap still yields the products that
// arrived complete.
func ParseShopify(body []byte) (Stats, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := expectDelim(dec, '{'); err != nil {
		return Stats{}, err
	}
	// Find the "products" key at the top level.
	for {
		tok, err := dec.Token()
		if err != nil {
			return Stats{}, err
		}
		if key, ok := tok.(string); ok && key == "products" {
			break
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return Stats{}, err
		}
	}
	if err := expectDelim(dec, '['); err != nil {
		return Stats{}, err
	}
	b := builder{source: "shopify"}
	for dec.More() {
		var p shopifyProduct
		if err := dec.Decode(&p); err != nil {
			break // truncated or malformed tail: keep what was read
		}
		price, ref := 0.0, 0.0
		for _, v := range p.Variants {
			vp, err := strconv.ParseFloat(v.Price, 64)
			if err != nil || vp <= 0 {
				continue
			}
			vr := 0.0
			if v.CompareAtPrice != nil {
				vr, _ = strconv.ParseFloat(*v.CompareAtPrice, 64)
			}
			// Keep the variant with the largest reduction.
			if price == 0 || (vr > vp && (ref <= price || vr/vp > ref/price)) {
				price, ref = vp, vr
			}
		}
		created, _ := time.Parse(time.RFC3339, p.CreatedAt)
		b.add(price, ref, created)
		b.name(p.Title, p.Vendor)
	}
	return b.stats(), nil
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return errors.New("products: unexpected JSON structure")
	}
	return nil
}

// ParseWooCommerce reads a WooCommerce Store API product list. Prices are
// strings in the currency's minor unit.
func ParseWooCommerce(body []byte) (Stats, error) {
	var doc []struct {
		Name   string `json:"name"`
		Prices struct {
			Price        string `json:"price"`
			RegularPrice string `json:"regular_price"`
		} `json:"prices"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return Stats{}, err
	}
	b := builder{source: "woocommerce"}
	for _, p := range doc {
		price, _ := strconv.ParseFloat(p.Prices.Price, 64)
		ref, _ := strconv.ParseFloat(p.Prices.RegularPrice, 64)
		b.add(price, ref, time.Time{})
		b.name(p.Name)
	}
	return b.stats(), nil
}

type builder struct {
	source     string
	sampled    int
	reductions []float64
	oldest     time.Time
	newest     time.Time
	named      int
	brands     map[string]int
}

// maxNamed bounds how many titles are searched for brand names.
const maxNamed = 500

// name records the brands named in one product's title or vendor.
func (b *builder) name(texts ...string) {
	text := strings.TrimSpace(strings.Join(texts, " "))
	if text == "" || b.named >= maxNamed {
		return
	}
	b.named++
	for _, brand := range brands.Match(text) {
		if b.brands == nil {
			b.brands = map[string]int{}
		}
		b.brands[brand]++
	}
}

func (b *builder) add(price, ref float64, created time.Time) {
	if price <= 0 {
		return
	}
	b.sampled++
	if ref > price {
		b.reductions = append(b.reductions, (ref-price)/ref)
	}
	if !created.IsZero() {
		if b.oldest.IsZero() || created.Before(b.oldest) {
			b.oldest = created
		}
		if created.After(b.newest) {
			b.newest = created
		}
	}
}

func (b *builder) stats() Stats {
	st := Stats{Source: b.source, Sampled: b.sampled, Discounted: len(b.reductions), Oldest: b.oldest.UTC(), Newest: b.newest.UTC(),
		Named: b.named, Brands: b.brands}
	if n := len(b.reductions); n > 0 {
		sort.Float64s(b.reductions)
		if n%2 == 1 {
			st.MedianDiscount = b.reductions[n/2]
		} else {
			st.MedianDiscount = (b.reductions[n/2-1] + b.reductions[n/2]) / 2
		}
	}
	return st
}
