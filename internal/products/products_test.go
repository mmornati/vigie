package products

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/mmornati/vigie/internal/netguard"
)

const shopifyDoc = `{"products":[
 {"created_at":"2026-08-10T10:00:00+02:00","variants":[{"price":"39.95","compare_at_price":"79.90"},{"price":"39.95","compare_at_price":null}]},
 {"created_at":"2026-08-12T10:00:00+02:00","variants":[{"price":"30.00","compare_at_price":"50.00"}]},
 {"created_at":"2026-09-01T10:00:00+02:00","variants":[{"price":"20.00","compare_at_price":"20.00"}]},
 {"created_at":"2026-09-02T10:00:00+02:00","variants":[{"price":"15.00","compare_at_price":""}]},
 {"created_at":"bad","variants":[{"price":"0.00","compare_at_price":"10.00"}]},
 {"created_at":"2026-09-03T10:00:00+02:00","variants":[]}
]}`

func TestParseShopify(t *testing.T) {
	st, err := ParseShopify([]byte(shopifyDoc))
	if err != nil {
		t.Fatal(err)
	}
	if st.Sampled != 4 || st.Discounted != 2 {
		t.Fatalf("Sampled=%d Discounted=%d", st.Sampled, st.Discounted)
	}
	if math.Abs(st.MedianDiscount-0.45) > 0.001 { // median of 50 % and 40 %
		t.Errorf("MedianDiscount = %v", st.MedianDiscount)
	}
	if st.DiscountedShare() != 0.5 {
		t.Errorf("DiscountedShare = %v", st.DiscountedShare())
	}
	if st.Oldest.Format("2006-01-02") != "2026-08-10" || st.Newest.Format("2006-01-02") != "2026-09-02" {
		t.Errorf("Oldest=%v Newest=%v", st.Oldest, st.Newest)
	}
}

func TestParseWooCommerce(t *testing.T) {
	doc := `[{"prices":{"price":"2500","regular_price":"5000","sale_price":"2500"}},{"prices":{"price":"1000","regular_price":"1000"}},{"prices":{"price":"","regular_price":""}}]`
	st, err := ParseWooCommerce([]byte(doc))
	if err != nil || st.Sampled != 2 || st.Discounted != 1 || st.MedianDiscount != 0.5 {
		t.Fatalf("st=%+v err=%v", st, err)
	}
}

func TestParseShopifyTruncatedBodyKeepsCompleteProducts(t *testing.T) {
	cut := strings.LastIndex(shopifyDoc, `{"created_at":"2026-09-02`) + 30
	st, err := ParseShopify([]byte(shopifyDoc[:cut]))
	if err != nil {
		t.Fatal(err)
	}
	if st.Sampled != 3 || st.Discounted != 2 {
		t.Fatalf("Sampled=%d Discounted=%d, want the 3 complete products", st.Sampled, st.Discounted)
	}
}

func TestParseGarbage(t *testing.T) {
	if _, err := ParseShopify([]byte("<html>local_rate_limited")); err == nil {
		t.Error("expected an error")
	}
	if st, _ := ParseShopify([]byte(`{"products":[]}`)); st.Sampled != 0 {
		t.Error("empty catalogue")
	}
}

func TestCollectFallsBackToUnavailable(t *testing.T) {
	var asked []string
	get := func(_ context.Context, u string, _ ...string) (*netguard.Response, error) {
		asked = append(asked, u)
		return &netguard.Response{Status: 429, Body: []byte("local_rate_limited")}, nil
	}
	_, err := Collect(context.Background(), get, "https://shop.example.com", "", Listing{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if len(asked) != 2 || !strings.HasSuffix(asked[0], "/products.json?limit=100") {
		t.Errorf("each source must be tried exactly once: %v", asked)
	}
}

func TestCollectShopify(t *testing.T) {
	get := func(_ context.Context, u string, _ ...string) (*netguard.Response, error) {
		return &netguard.Response{Status: 200, Body: []byte(shopifyDoc)}, nil
	}
	st, err := Collect(context.Background(), get, "https://shop.example.com", "shopify", Listing{})
	if err != nil || st.Source != "shopify" || st.Sampled != 4 {
		t.Fatalf("st=%+v err=%v", st, err)
	}
}

func FuzzParseShopify(f *testing.F) {
	f.Add([]byte(shopifyDoc))
	f.Fuzz(func(t *testing.T, in []byte) {
		st, err := ParseShopify(in)
		if err != nil {
			return
		}
		if st.Discounted > st.Sampled || st.MedianDiscount < 0 || st.MedianDiscount >= 1 {
			t.Fatalf("inconsistent stats %+v", st)
		}
	})
}
