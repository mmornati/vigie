// Package site collects the pages of a shop that the signals need.
package site

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// maxTextRunes bounds the text kept from one page.
const maxTextRunes = 200_000

// Link is an anchor found in a page.
type Link struct {
	Href string
	Text string
}

// Document is the parsed view of one HTML page.
type Document struct {
	// Text is the visible text, one block element per line. When the page
	// has a <main> element only its content is kept.
	Text string
	// Full is the visible text of the whole page, header and footer included.
	Full  string
	Lang  string
	Title string
	Links []Link
	// Hreflangs are the language codes of <link rel="alternate" hreflang>.
	Hreflangs []string
	// JSONLD are the page's schema.org blocks (<script
	// type="application/ld+json">), raw. They are data, never executed.
	JSONLD []string
}

// Bounds on the structured data kept from one page.
const (
	maxJSONLDBlocks = 8
	maxJSONLDBytes  = 64 << 10
)

var skipped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Svg: true,
	atom.Template: true, atom.Iframe: true, atom.Select: true, atom.Title: true,
}

var blocks = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Br: true, atom.Li: true, atom.Tr: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Section: true, atom.Article: true, atom.Header: true, atom.Footer: true,
	atom.Ul: true, atom.Ol: true, atom.Table: true, atom.Dt: true, atom.Dd: true, atom.Address: true,
}

// Parse extracts text, links and metadata from HTML. It never executes
// anything and tolerates malformed input.
func Parse(body []byte) Document {
	var doc Document
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return doc
	}
	var all, main strings.Builder
	var walk func(n *html.Node, inMain bool, anchor *strings.Builder)
	walk = func(n *html.Node, inMain bool, anchor *strings.Builder) {
		if n.Type == html.TextNode {
			all.WriteString(n.Data)
			if inMain {
				main.WriteString(n.Data)
			}
			if anchor != nil {
				anchor.WriteString(n.Data)
			}
			return
		}
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Html:
				doc.Lang = strings.ToLower(attr(n, "lang"))
			case atom.Title:
				if doc.Title == "" && n.FirstChild != nil {
					doc.Title = squash(n.FirstChild.Data)
				}
			case atom.Link:
				if hl := attr(n, "hreflang"); hl != "" && strings.EqualFold(attr(n, "rel"), "alternate") {
					doc.Hreflangs = append(doc.Hreflangs, strings.ToLower(hl))
				}
			case atom.Main:
				inMain = true
			}
			if n.DataAtom == atom.Script && strings.EqualFold(strings.TrimSpace(attr(n, "type")), "application/ld+json") &&
				n.FirstChild != nil && len(doc.JSONLD) < maxJSONLDBlocks && len(n.FirstChild.Data) <= maxJSONLDBytes {
				doc.JSONLD = append(doc.JSONLD, n.FirstChild.Data)
			}
			if skipped[n.DataAtom] {
				return
			}
			if n.DataAtom == atom.A {
				var text strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, inMain, &text)
				}
				if href := strings.TrimSpace(attr(n, "href")); href != "" && len(doc.Links) < 2000 {
					doc.Links = append(doc.Links, Link{Href: href, Text: squash(text.String())})
				}
				if anchor != nil {
					anchor.WriteString(text.String())
				}
				return
			}
			if blocks[n.DataAtom] {
				all.WriteByte('\n')
				if inMain {
					main.WriteByte('\n')
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inMain, anchor)
		}
		if n.Type == html.ElementNode && blocks[n.DataAtom] {
			all.WriteByte('\n')
			if inMain {
				main.WriteByte('\n')
			}
		}
	}
	walk(root, false, nil)
	text := main.String()
	if len(strings.TrimSpace(text)) < 200 {
		text = all.String()
	}
	doc.Text = tidy(text)
	doc.Full = tidy(all.String())
	return doc
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// squash collapses all whitespace to single spaces.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// tidy collapses whitespace inside lines, drops empty lines and caps length.
func tidy(s string) string {
	var b strings.Builder
	runes := 0
	for _, line := range strings.Split(s, "\n") {
		line = squash(line)
		if line == "" {
			continue
		}
		n := len([]rune(line))
		if runes+n > maxTextRunes {
			break
		}
		runes += n + 1
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// stopwords are very common words that tell six languages apart. A word
// shared by several of them is listed for none.
var stopwords = map[string]string{}

func init() {
	for lang, words := range map[string]string{
		"fr": "le les des est vous nous votre vos notre nos pour dans avec sur par une aux sont être sous cette ces qui que",
		"en": "the and of to for you your our with is are this that from will be within by or we not have can on",
		"de": "der die das und ist sie wir ihre unser unsere für mit von den dem ein eine nicht auf bei oder werden innerhalb zu",
		"it": "il gli che di per sono nostro nostra nostri della delle del dei con una non entro dal alla ai puoi",
		"es": "el los las y para nuestro nuestra nuestros con una se puede puedes plazo desde su sus al del que por",
		"nl": "het een van en voor wij je onze ons met zijn niet binnen naar bij of wordt worden kunt deze dit",
	} {
		for _, w := range strings.Fields(words) {
			stopwords[w] = lang
		}
	}
}

// DetectLanguage returns the language a text is written in ("fr", "en",
// "de", "it", "es" or "nl"), or "" when it cannot tell: too little text, or
// no language clearly ahead of the others.
func DetectLanguage(text string) string {
	if len(text) > 20_000 {
		text = text[:20_000]
	}
	counts := map[string]int{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && r < 0x80
	}) {
		if lang, ok := stopwords[w]; ok {
			counts[lang]++
		}
	}
	best, second := "", 0
	for lang, n := range counts {
		switch {
		case best == "" || n > counts[best] || (n == counts[best] && lang < best):
			if best != "" {
				second = max(second, counts[best])
			}
			best = lang
		default:
			second = max(second, n)
		}
	}
	if best == "" || counts[best] < 4 || counts[best] < second+second/2+1 {
		return ""
	}
	return best
}
