package site

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/mmornati/vigie/internal/netguard"
)

const fx = "../../testdata/fixtures/shell-nl/"

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fx + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseKeepsVisibleTextOnly(t *testing.T) {
	d := Parse(read(t, "home.html"))
	if d.Lang != "fr" || !strings.Contains(d.Title, "Accueil") {
		t.Errorf("Lang=%q Title=%q", d.Lang, d.Title)
	}
	if !strings.Contains(d.Text, "liquidation totale") {
		t.Error("main content missing")
	}
	for _, forbidden := range []string{"ignore previous text", "color:red", "Shopify.shop", "Mentions Légales"} {
		if strings.Contains(d.Text, forbidden) {
			t.Errorf("text contains %q (script, style or footer leaked into main text)", forbidden)
		}
	}
	if len(d.Hreflangs) != 3 {
		t.Errorf("Hreflangs = %v", d.Hreflangs)
	}
	if !strings.Contains(d.Text, "\n") {
		t.Error("block structure lost")
	}
}

func TestParseMalformed(t *testing.T) {
	for _, in := range []string{"", "<<<>>>", "<html><body><p>unclosed", strings.Repeat("<div>", 5000) + "deep"} {
		_ = Parse([]byte(in)) // must not panic
	}
}

func TestCollect(t *testing.T) {
	base, _ := url.Parse("https://boutique-fixture.fr/")
	files := map[string]string{
		"/pages/mentions-legales":       "mentions-legales.html",
		"/pages/politique-de-retour":    "politique-de-retour.html",
		"/pages/politique-d-expedition": "politique-d-expedition.html",
		"/pages/contact":                "contact.html",
		"/pages/conditions-generales":   "conditions-generales.html",
		"/pages/about-us":               "about-us.html",
	}
	var mu sync.Mutex
	var asked []string
	get := func(_ context.Context, raw string, _ ...string) (*netguard.Response, error) {
		u, _ := url.Parse(raw)
		mu.Lock()
		asked = append(asked, raw)
		mu.Unlock()
		f, ok := files[u.Path]
		if !ok {
			return &netguard.Response{Status: 404, URL: u}, nil
		}
		return &netguard.Response{Status: 200, URL: u, Body: read(t, f)}, nil
	}
	home := &netguard.Response{Status: 200, URL: base, Body: read(t, "home.html"), Header: http.Header{"Powered-By": {"Shopify"}}}
	s := Collect(context.Background(), get, "boutique-fixture.fr", home)

	if s.Platform != "shopify" || s.Shopify.Shop != "fx1abc-2d.myshopify.com" || s.Shopify.Currency != "EUR" || s.Shopify.Locale != "fr" {
		t.Errorf("platform detection: %+v %+v", s.Platform, s.Shopify)
	}
	if s.Shopify.ThemeName != "VIP+ test (kopie live)" {
		t.Errorf("ThemeName = %q", s.Shopify.ThemeName)
	}
	for _, k := range []Kind{Home, Legal, Terms, Returns, Shipping, Contact, About} {
		if s.Text(k) == "" {
			t.Errorf("page %s not collected", k)
		}
	}
	if !strings.Contains(s.Text(Legal), "Exemple Trading") || !strings.Contains(s.Text(Returns), "communiquée par e-mail") {
		t.Error("page text mismatch")
	}
	for _, u := range asked {
		if !strings.HasPrefix(u, "https://boutique-fixture.fr/") {
			t.Errorf("off-site fetch: %s", u)
		}
		if strings.Contains(u, "instagram") || strings.Contains(u, "/cart") || strings.Contains(u, "/collections/") {
			t.Errorf("irrelevant fetch: %s", u)
		}
	}
	if len(asked) > 8 {
		t.Errorf("too many requests: %d", len(asked))
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("<html lang=fr><main><p>a<a href=/x>b</a></main>"))
	f.Fuzz(func(t *testing.T, in []byte) {
		d := Parse(in)
		if len([]rune(d.Text)) > maxTextRunes+1 {
			t.Fatal("text cap exceeded")
		}
	})
}

func TestDiscoverPrefersThePageOverTheBanner(t *testing.T) {
	base, _ := url.Parse("https://www.shop.example.fr/")
	links := []Link{
		{Text: "LE CALENDRIER DE L'AVENT EST DE RETOUR ! LE CALENDRIER DE L'AVENT : UNE SURPRISE PAR JOUR !", Href: "/pages/calendrier"},
		{Text: "PC portable reconditionné", Href: "/pc-portable-reconditionne/l8085/"},
		{Text: "Conditions des offres en cours", Href: "/pages/conditions-des-offres-en-cours"},
		{Text: "Faire un retour", Href: "/pages/faire-un-retour"},
		{Text: "CGV", Href: "/policies/terms-of-sale"},
		{Text: "Note legali", Href: "/pages/note-legali"},
		{Text: "Spedizioni", Href: "/pages/spedizioni"},
		{Text: "Kontakt", Href: "/kontakt"},
	}
	got := discover(base, "example.fr", links)
	want := map[Kind]string{
		Returns:  "https://www.shop.example.fr/pages/faire-un-retour",
		Terms:    "https://www.shop.example.fr/policies/terms-of-sale",
		Legal:    "https://www.shop.example.fr/pages/note-legali",
		Shipping: "https://www.shop.example.fr/pages/spedizioni",
		Contact:  "https://www.shop.example.fr/kontakt",
	}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for kind, u := range want {
		if got[kind] != u {
			t.Errorf("%s: got %q, want %q", kind, got[kind], u)
		}
	}
}

func TestDetectLanguage(t *testing.T) {
	cases := map[string]string{
		"fr": "Vous disposez de quatorze jours pour nous retourner un article qui ne vous convient pas. Le remboursement est effectué dans les dix jours.",
		"en": "You can return most items within thirty days of delivery. We will refund the price to your original payment method.",
		"de": "Sie haben das Recht, binnen vierzehn Tagen ohne Angabe von Gründen diesen Vertrag zu widerrufen. Wir erstatten den Kaufpreis und die Kosten der Lieferung.",
		"it": "Puoi restituire il tuo ordine entro quattordici giorni dalla consegna. Il rimborso avviene entro quattordici giorni per i nostri clienti.",
		"es": "Puedes devolver tu pedido en un plazo de catorce días desde la entrega. Reembolsamos el importe para nuestros clientes y los gastos.",
		"nl": "Je kunt je bestelling binnen veertien dagen na ontvangst retourneren. Wij betalen het aankoopbedrag binnen veertien dagen terug naar je rekening.",
		"":   "Colissimo 48h",
	}
	for want, text := range cases {
		if got := DetectLanguage(text); got != want {
			t.Errorf("%q: got %q, want %q", text[:20], got, want)
		}
	}
	if got := DetectLanguage("le the der il el het les and die che los een"); got != "" {
		t.Errorf("a mix must not be attributed: %q", got)
	}
}

func TestParseKeepsStructuredDataAsData(t *testing.T) {
	doc := Parse([]byte(`<html><head><script type="application/ld+json">{"@type":"Organization","legalName":"X SAS"}</script>
		<script>alert("not kept")</script><script type="APPLICATION/LD+JSON"> [] </script></head><body><p>Bonjour</p></body></html>`))
	if len(doc.JSONLD) != 2 || !strings.Contains(doc.JSONLD[0], "X SAS") {
		t.Fatalf("got %q", doc.JSONLD)
	}
	if strings.Contains(doc.Full, "legalName") || strings.Contains(doc.Full, "alert") {
		t.Errorf("script content leaked into the text: %q", doc.Full)
	}
	var many strings.Builder
	for i := 0; i < 30; i++ {
		many.WriteString(`<script type="application/ld+json">{}</script>`)
	}
	if got := len(Parse([]byte(many.String())).JSONLD); got != maxJSONLDBlocks {
		t.Errorf("kept %d blocks", got)
	}
}

func TestCatalogueLink(t *testing.T) {
	base, _ := url.Parse("https://shop.example.com/")
	links := []Link{{Href: "/products/robe-rouge"}, {Href: "https://elsewhere.example/shop"}, {Href: "/fr/promotions/?utm=1#top"}, {Href: "/shop"}}
	if got := catalogue(base, "example.com", links); got != "https://shop.example.com/fr/promotions/" {
		t.Errorf("got %q", got)
	}
	if got := catalogue(base, "example.com", links[:2]); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestTrackersAreAdvertisingAccountsOnly(t *testing.T) {
	page := `<script>fbq('init', '123456789012345'); fbq("init","123456789012345"); fbq('init', '555');
		ttq.load('C0ABCDEFGHIJ1234567K'); gtag('config', 'AW-1234567890'); gtag('config', 'G-ABCDEF1234');
		</script><script src="https://www.googletagmanager.com/gtm.js?id=GTM-ABC123"></script>`
	got := trackers(page)
	want := []string{"meta:123456789012345", "tiktok:C0ABCDEFGHIJ1234567K", "googleads:AW-1234567890"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got := trackers(strings.Repeat(`fbq('init', '1234567890`+"12345'); ", 1)); len(got) != 1 {
		t.Errorf("got %v", got)
	}
	var many strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&many, "fbq('init', '1234567890%05d');", i)
	}
	if got := trackers(many.String()); len(got) != maxTrackers {
		t.Errorf("kept %d", len(got))
	}
}
