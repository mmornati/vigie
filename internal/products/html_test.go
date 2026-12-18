package products

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

func card(ref, price string) string {
	old := ""
	if ref != "" {
		old = `<span class="regular-price">` + ref + `</span>`
	}
	return `<article class="product-miniature"><h3>Thing</h3><div class="product-price-and-shipping">` + old + `<span class="price">` + price + `</span></div></article>`
}

func TestParseHTMLReadsOneProductPerPriceBlock(t *testing.T) {
	page := "<html><body><div class='products'>" +
		card("100,00 €", "40,00 €") + card("59,90 €", "29,95 €") + card("", "15,00 €") +
		// Another theme: struck-through element, currency first, an instalment.
		`<div class="price-box"><del>£80.00</del> <ins>£60.00</ins> <small>or 3 x £20.00</small></div>` +
		// Thousands separators.
		`<p class="price"><s>1 299,00 €</s> 999,00 €</p>` +
		// Not prices.
		`<script>var price = "5,00 €"</script><p>Livraison offerte dès 50 €</p>` +
		"</div></body></html>"
	st := ParseHTML([]byte(page))
	if st.Source != "html" || st.Sampled != 5 || st.Discounted != 4 {
		t.Fatalf("got %+v", st)
	}
	// Reductions: 60 %, 50 %, 25 %, 23.1 %: median of four is (25+50)/2.
	if math.Abs(st.MedianDiscount-0.375) > 0.01 {
		t.Errorf("median %.3f", st.MedianDiscount)
	}
	if !st.Oldest.IsZero() {
		t.Error("a listing page has no dates")
	}
}

func TestParseHTMLDescendsIntoAWrapperNamedPrice(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<section class="price-list">`)
	for i := 0; i < 6; i++ {
		b.WriteString(card("20,00 €", "10,00 €"))
	}
	b.WriteString(`</section>`)
	if st := ParseHTML([]byte(b.String())); st.Sampled != 6 || st.Discounted != 6 {
		t.Errorf("got %+v", st)
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]float64{"49,90": 49.9, "49.9": 49.9, "49": 49, "1 299,00": 1299, "1,299.00": 1299, "1.299,00": 1299, "1.299": 1299, "12\u00a0000": 12000} {
		if got, ok := parseAmount(in); !ok || math.Abs(got-want) > 0.001 {
			t.Errorf("%q: got %v", in, got)
		}
	}
	if _, ok := parseAmount("0"); ok {
		t.Error("zero is no price")
	}
}

func TestParseHTMLToleratesAnything(t *testing.T) {
	for _, in := range []string{"", "<<<>>>", "<div class=price>", strings.Repeat("<div class='price'>", 2000)} {
		if st := ParseHTML([]byte(in)); st.Sampled != 0 {
			t.Errorf("%q: %+v", in[:min(len(in), 20)], st)
		}
	}
}

// With no feed, the home page is read, and the catalogue page only when the
// home page shows too few products.
func TestCollectFallsBackOnPrintedPrices(t *testing.T) {
	listing := func(n int) []byte {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(card("50,00 €", fmt.Sprintf("%d,00 €", 20+i)))
		}
		return []byte(b.String())
	}
	var asked []string
	get := func(_ context.Context, rawURL string, _ ...string) (*netguard.Response, error) {
		asked = append(asked, rawURL)
		u, _ := url.Parse(rawURL)
		if u.Path == "/promotions" {
			return &netguard.Response{Status: 200, URL: u, Body: listing(24)}, nil
		}
		return &netguard.Response{Status: 404, URL: u}, nil
	}
	st, err := Collect(context.Background(), get, "https://shop.example.com", "prestashop",
		Listing{Home: listing(4), Catalogue: "https://shop.example.com/promotions"})
	if err != nil || st.Source != "html" || st.Sampled != 24 {
		t.Fatalf("got %+v, %v", st, err)
	}
	if len(asked) != 1 {
		t.Errorf("a platform without a feed costs one request, asked %v", asked)
	}

	asked = nil
	st, err = Collect(context.Background(), get, "https://shop.example.com", "prestashop",
		Listing{Home: listing(30), Catalogue: "https://shop.example.com/promotions"})
	if err != nil || st.Sampled != 30 || len(asked) != 0 {
		t.Errorf("a home page with enough products needs no other page: %+v, asked %v", st, asked)
	}
	if _, err := Collect(context.Background(), get, "https://shop.example.com", "", Listing{Home: []byte("<p>Bienvenue</p>")}); err != ErrUnavailable {
		t.Errorf("no price anywhere: %v", err)
	}
}

// Wrappers named "price" nested hundreds deep around a long text must not
// make the reader search the same text once per wrapper without limit.
func TestParseHTMLWorkIsBounded(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString(`<div class="price">`)
	}
	for i := 0; i < 20000; i++ {
		b.WriteString(`<i>x</i>`)
	}
	start := time.Now()
	ParseHTML([]byte(b.String()))
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
	// The same nesting around one long text, with and without amounts in it.
	for _, text := range []string{strings.Repeat("lorem ipsum ", 80000), strings.Repeat("1,00 € ", 80000)} {
		start = time.Now()
		ParseHTML([]byte(strings.Repeat(`<div class="price">`, 400) + text))
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("one long text: took %v", d)
		}
	}
	var many strings.Builder
	for i := 0; i < 2000; i++ {
		many.WriteString(card("", "9,00 €"))
	}
	if st := ParseHTML([]byte(many.String())); st.Sampled != maxHTMLProducts {
		t.Errorf("sampled %d", st.Sampled)
	}
}
