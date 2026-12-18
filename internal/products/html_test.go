package products

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"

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

// Wrappers named "price" nested hundreds deep must not make the reader
// search the same content once per wrapper. The work is counted, not timed:
// a node visited costs one, text read costs one per 64 bytes.
func TestParseHTMLWorkIsBounded(t *testing.T) {
	nested := strings.Repeat(`<div class="price">`, 400)

	// Nothing to find: the content is read once, by the outermost wrapper.
	nodes := strings.Repeat(`<i>x</i>`, 20000)
	if _, spent := parseHTML([]byte(nested + nodes)); spent > 2*(400+2*20000) {
		t.Errorf("many nodes: spent %d", spent)
	}
	text := strings.Repeat("lorem ipsum ", 8000)
	if _, spent := parseHTML([]byte(nested + text)); spent > 2*(400+len(text)/64) {
		t.Errorf("one text without amounts: spent %d, one pass costs about %d", spent, 400+len(text)/64)
	}
	// Too many amounts for one product: every wrapper looks, and the budget
	// of the page ends it. The last step may overdraw it by one text.
	amounts := strings.Repeat("1,00 € ", 80000)
	if _, spent := parseHTML([]byte(nested + amounts)); spent > maxHTMLNodes+len(amounts)/64+2 {
		t.Errorf("one text full of amounts: spent %d of %d", spent, maxHTMLNodes)
	}
	var many strings.Builder
	for i := 0; i < 2000; i++ {
		many.WriteString(card("", "9,00 €"))
	}
	if st := ParseHTML([]byte(many.String())); st.Sampled != maxHTMLProducts {
		t.Errorf("sampled %d", st.Sampled)
	}
}
