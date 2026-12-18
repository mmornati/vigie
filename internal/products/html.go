package products

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Shops whose platform exposes no product feed (PrestaShop, Magento, Wix,
// custom sites) still print their prices. ParseHTML reads them from a
// listing page: every element whose class names a price is one product, a
// struck-through amount inside it is the reference price.

var (
	reAmount = regexp.MustCompile(`(?:€|EUR|£|\$|CHF)\s?(\d{1,5}(?:[.,\s\x{00a0}\x{202f}]\d{3})*(?:[.,]\d{1,2})?)|(\d{1,5}(?:[.,\s\x{00a0}\x{202f}]\d{3})*(?:[.,]\d{1,2})?)\s?(?:€|EUR|£|\$|CHF)`)
	// reReferenceClass marks the element that holds the price before
	// reduction, in the class names the common shop themes use.
	reReferenceClass = regexp.MustCompile(`(?i)regular|compare|old|was|original|strike|before|barr[ée]|crossed|list-?price|rrp|msrp|ancien|initial|without-reduction`)
)

// maxAmountsPerProduct separates the price block of one product from a
// wrapper around a whole listing.
const maxAmountsPerProduct = 4

// Bounds on the work one page can cost. A page nests "price" wrappers at
// will, and each one is searched: the budget, spent by every node visited
// and every 64 bytes of text read, caps the total however the page is built.
const (
	maxHTMLProducts = 500
	maxHTMLNodes    = 400_000
)

type amount struct {
	value     float64
	reference bool
}

// ParseHTML reads the prices printed on a listing page. It has no dates:
// S14 stays unknown for this source.
func ParseHTML(body []byte) Stats {
	st, _ := parseHTML(body)
	return st
}

// parseHTML also returns how much of the page's budget was spent.
func parseHTML(body []byte) (Stats, int) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return Stats{Source: "html"}, 0
	}
	b := builder{source: "html"}
	budget, products := maxHTMLNodes, 0
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		if budget--; budget < 0 || products >= maxHTMLProducts {
			return
		}
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Template, atom.Noscript:
				return
			}
			if strings.Contains(strings.ToLower(attrOf(n, "class")), "price") {
				var found []amount
				amounts(n, false, &found, &budget)
				if len(found) >= 1 && len(found) <= maxAmountsPerProduct {
					if price, ref, ok := priceOf(found); ok {
						b.add(price, ref, time.Time{})
						products++
					}
					return
				}
				if len(found) == 0 {
					// No amount anywhere below: nothing a nested block
					// could find by searching the same text again.
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(root)
	return b.stats(), maxHTMLNodes - budget
}

// amounts collects the money amounts under n. reference is true inside a
// struck-through element or one whose class names the former price. It
// stops as soon as there are too many for one product, or when the page's
// node budget is spent.
func amounts(n *html.Node, reference bool, out *[]amount, budget *int) {
	if *budget--; *budget < 0 || len(*out) > maxAmountsPerProduct {
		return
	}
	if n.Type == html.TextNode {
		// Reading text costs in proportion to its length.
		*budget -= len(n.Data) / 64
		for _, m := range reAmount.FindAllStringSubmatch(n.Data, 8) {
			raw := m[1]
			if raw == "" {
				raw = m[2]
			}
			if v, ok := parseAmount(raw); ok && len(*out) <= maxAmountsPerProduct {
				*out = append(*out, amount{v, reference})
			}
		}
		return
	}
	if n.Type == html.ElementNode {
		switch n.DataAtom {
		case atom.Script, atom.Style, atom.Template:
			return
		case atom.Del, atom.S, atom.Strike:
			reference = true
		}
		if reReferenceClass.MatchString(attrOf(n, "class")) {
			reference = true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		amounts(c, reference, out, budget)
	}
}

// priceOf picks the selling price and the reference price of one product.
// With a reference, the selling price is the highest amount below it: an
// instalment ("3 x 16,63 €") printed next to the price must not pass for it.
func priceOf(found []amount) (price, ref float64, ok bool) {
	for _, a := range found {
		if a.reference && a.value > ref {
			ref = a.value
		}
	}
	for _, a := range found {
		if a.reference {
			continue
		}
		switch {
		case ref > 0 && a.value < ref && a.value > price:
			price = a.value
		case ref == 0 && (price == 0 || a.value < price):
			price = a.value
		}
	}
	if price == 0 {
		// Only a reference, or a "reference" not above the price: the
		// markup is not what this reader expects.
		for _, a := range found {
			if !a.reference {
				return a.value, 0, true
			}
		}
		return 0, 0, false
	}
	return price, ref, true
}

// parseAmount reads "1 299,00", "1,299.00", "49.90" or "49".
func parseAmount(s string) (float64, bool) {
	s = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "").Replace(s)
	last := strings.LastIndexAny(s, ".,")
	if last >= 0 && len(s)-last-1 <= 2 {
		// The last separator is the decimal one.
		s = strings.NewReplacer(".", "", ",", "").Replace(s[:last]) + "." + s[last+1:]
	} else {
		s = strings.NewReplacer(".", "", ",", "").Replace(s)
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && v > 0
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
