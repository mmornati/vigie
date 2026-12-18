// Package legal extracts the seller's identity from legal-notice text with
// plain patterns. Everything it returns is treated as untrusted data and is
// re-verified elsewhere (Luhn, registries).
package legal

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// Facts is what the patterns found. Empty fields mean "not found".
type Facts struct {
	// CompanyName is the best candidate for the legal entity's name.
	CompanyName string
	// Country is the ISO 3166-1 alpha-2 code of the legal entity's seat.
	Country string
	// SIREN and SIRET are French identifiers that pass the Luhn check.
	SIREN []string
	SIRET []string
	// InvalidFR are numbers presented as SIREN/SIRET that fail the Luhn check.
	InvalidFR []string
	// VAT are EU VAT numbers, upper-case without spaces.
	VAT []string
	// KVK are Dutch chamber-of-commerce numbers.
	KVK []string
	// OtherIDs are registration numbers of registers Vigie does not query
	// (German Handelsregister, UK company number, Spanish CIF). They show
	// that a company is named; they are not verified.
	OtherIDs []string
	// EntityHint is a company recognised only by its legal form ("Thomann
	// GmbH"). It is enough to say that a seller is named, and too loose to
	// be compared with a register or a domain holder.
	EntityHint string
	Emails     []string
	Phones     []string
	// Placeholder is true when the text contains unfilled template markers.
	Placeholder bool
}

// HasIdentifier reports whether any registration number was found.
func (f Facts) HasIdentifier() bool {
	return len(f.SIREN)+len(f.SIRET)+len(f.InvalidFR)+len(f.VAT)+len(f.KVK) > 0
}

// HasEntity reports whether a legal entity is identifiable at all.
func (f Facts) HasEntity() bool {
	return f.CompanyName != "" || f.EntityHint != "" || f.HasIdentifier() || len(f.OtherIDs) > 0
}

var (
	reFRID = regexp.MustCompile(`(?i)\b(?:siret|siren|r\.?c\.?s\.?|registre du commerce)\b[^0-9\n]{0,60}((?:\d[ .\x{00a0}\x{202f}]?){8,13}\d)`)
	reVAT  = regexp.MustCompile(`\b(FR[0-9A-Z]{2} ?\d{9}|NL\d{9}B\d{2}|DE ?\d{3} ?\d{3} ?\d{3}|BE ?[01]\d{9}|LU ?\d{8}|IT ?\d{11}|ES[A-Z0-9]\d{7}[A-Z0-9]|IE\d{7}[A-Z]{1,2}|PL\d{10}|DK\d{8}|PT\d{9}|AT ?U\d{8}|EE\d{9}|LT\d{9,12}|BG\d{9,10}|CY\d{8}[A-Z]|SE\d{12}|FI\d{8}|CZ\d{8,10}|RO\d{6,10}|HU\d{8}|EL\d{9}|SK\d{10}|SI\d{8}|HR\d{11}|LV\d{11}|MT\d{8})\b`)
	reKVK  = regexp.MustCompile(`(?i)\b(?:kvk|k\.v\.k\.|kamer van koophandel|chamber of commerce|chambre de commerce)\b[^0-9\n]{0,80}(\d{8})\b`)
	// Italian notices give the VAT number without its country prefix.
	rePIVA = regexp.MustCompile(`(?i)\b(?:p\.? ?iva|partita iva)\b[^0-9\n]{0,40}(\d{11})\b`)
	// Registers that are not queried: the number only shows a company is named.
	reOtherID = regexp.MustCompile(`\bHR[AB] ?\d{2,6}\b|(?i:\b(?:company|registered|registration) (?:number|no\.?)[^0-9\n]{0,30}\d{6,8}\b)|\b(?:CIF|NIF)[^A-Z0-9\n]{0,20}[A-Z]\d{7}[A-Z0-9]\b`)
	// reLegalForm finds a capitalised name followed by a company form.
	reLegalForm = regexp.MustCompile(`(?:^|[\s(«"“:])((?:[A-ZÀ-Þ0-9][\p{L}\p{N}&'’.\-]*[ \t]+){1,5})(S\.?A\.?S\.?U?|S\.?A\.?R\.?L\.?|E\.?U\.?R\.?L\.?|S\.à ?r\.l\.|S\.r\.l\.s?|Srls?|SRL|S\.p\.A\.|SpA|GmbH|B\.V\.|BV|N\.V\.|Ltd\.?|Limited|LLC|Inc\.?|S\.L\.U?\.?|OÜ)(?:[\s,.;)»"”]|$)`)
	reEmail     = regexp.MustCompile(`\b[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,24}\b`)
	// International numbers need + or 00; French national numbers are strict.
	rePhone = regexp.MustCompile(`(?:\+|\b00)[1-9]\d{0,2}[ .\x{00a0}-]?(?:\(0\)[ .-]?)?\d(?:[ .\x{00a0}-]?\d){6,11}\b|\b0[1-9](?:[ .\x{00a0}-]?\d{2}){4}\b`)

	// A national number is only read next to a word that announces a phone:
	// outside France, bare digit groups are too easily something else.
	reLabelledPhone = regexp.MustCompile(`(?i)(?:t[ée]l[ée]phone|telefon(?:nummer)?|telefoon(?:nummer)?|telefono|tel[ée]fono|phone|t[ée]l|tel|fon)\s*\.?\s*:?\s*(\(?0\d[\d ()./\x{00a0}-]{5,15}\d)`)
	rePlaceholder   = regexp.MustCompile(`(?i)\[(?:insert|ins[ée]rer|votre|your|nom|adresse|company|soci[ée]t[ée]|num[ée]ro)[^\]\n]{0,40}\]|lorem ipsum|\{\{\s*shop\.|xxx+ ?xxx+|\b0{9}\b`)

	// reCompany captures the name that follows a labelling phrase, up to the
	// end of the line or the first separator.
	reCompany = regexp.MustCompile(`(?i)(?:édité et exploité par|edité et exploité par|est édité par|édité par|exploité par|exploités? par|raison sociale|dénomination sociale|nom de la société|nom de l'entreprise|company name|legal name|operated by|bedrijfsnaam|handelsnaam|ragione sociale|denominazione sociale|razón social|firmenname)\s*:?\s*(?:la société |the company )?([^\n,;:(]{2,80})`)

	// reSeat finds a country named shortly after a word that introduces the
	// registered office, which avoids picking up shipping-country lists.
	reSeat = regexp.MustCompile(`(?i)(?:si[èe]ge(?: social)?|adresse de l'entreprise|adresse du si[èe]ge|registered (?:office|address)|company address|immatricul[ée]e? (?:aux|en|au|à)|soci[ée]t[ée] de droit|[ée]tablie? (?:aux|en|au|à)|vestigingsadres|gevestigd|sede legale|con sede (?:in|a)|sitz der gesellschaft|domicilio social)[^\n]{0,160}`)
)

// countries maps a matching pattern to an ISO code. Order matters only for
// readability; all are tried.
var countries = []struct {
	code string
	re   *regexp.Regexp
}{
	{"NL", regexp.MustCompile(`(?i)\b(?:pays-bas|nederland|the netherlands|netherlands|néerlandais|niederlande)\b`)},
	{"FR", regexp.MustCompile(`(?i)\bfrance\b`)},
	{"BE", regexp.MustCompile(`(?i)\b(?:belgique|belgium|belgië)\b`)},
	{"DE", regexp.MustCompile(`(?i)\b(?:allemagne|germany|deutschland)\b`)},
	{"ES", regexp.MustCompile(`(?i)\b(?:espagne|spain|españa)\b`)},
	{"IT", regexp.MustCompile(`(?i)\b(?:italie|italy|italia)\b`)},
	{"LU", regexp.MustCompile(`(?i)\bluxembourg\b`)},
	{"IE", regexp.MustCompile(`(?i)\b(?:irlande|ireland)\b`)},
	{"GB", regexp.MustCompile(`(?i)\b(?:royaume-uni|united kingdom|england|angleterre)\b`)},
	{"US", regexp.MustCompile(`(?i)\b(?:états-unis|etats-unis|united states|u\.s\.a\.)\b|\bUSA\b`)},
	{"CN", regexp.MustCompile(`(?i)\b(?:chine|china|shenzhen|guangzhou|guangdong)\b`)},
	{"HK", regexp.MustCompile(`(?i)\bhong[ -]?kong\b`)},
	{"SG", regexp.MustCompile(`(?i)\b(?:singapour|singapore)\b`)},
	{"AE", regexp.MustCompile(`(?i)\b(?:dubai|dubaï|émirats arabes unis|united arab emirates)\b`)},
	{"CY", regexp.MustCompile(`(?i)\b(?:chypre|cyprus)\b`)},
	{"EE", regexp.MustCompile(`(?i)\b(?:estonie|estonia)\b`)},
	{"PL", regexp.MustCompile(`(?i)\b(?:pologne|poland)\b`)},
	{"LT", regexp.MustCompile(`(?i)\b(?:lituanie|lithuania)\b`)},
	{"BG", regexp.MustCompile(`(?i)\b(?:bulgarie|bulgaria)\b`)},
	{"CH", regexp.MustCompile(`(?i)\b(?:suisse|switzerland|schweiz)\b`)},
}

// maxInput bounds the text handed to the patterns.
const maxInput = 400_000

var (
	// reProvider introduces a company that serves the shop and is not the
	// seller: its host, its payment provider, its web agency.
	reProvider = regexp.MustCompile(`(?i)h[ée]berg(?:eur|ement|[ée])|\bhosting\b|\bhosted (?:by|on)\b|\bhost(?:ed|er)?\s*:|\bwebhost|\bgehost\b|\bhostingprovider\b|\bospitato\b|\bhosting provider\b|\balojad[oa]\b|\balojamiento\b|\bgehostet\b|\bhoster\b|prestataire (?:de paiement|technique)|payment (?:provider|processor|service)|paiements? (?:sont )?(?:trait[ée]s|s[ée]curis[ée]s) par|zahlungsdienstleister|r[ée]alisation du site|site r[ée]alis[ée] par|conception (?:du site|et r[ée]alisation)|web ?design(?:ed)? by|powered by`)
	// reSeller introduces the seller. Found after a provider on the same
	// line, it ends what is said about the provider.
	reSeller = regexp.MustCompile(`(?i)[ée]dit(?:[ée]|eur|rice)|exploit[ée]|propri[ée]taire|raison sociale|d[ée]nomination sociale|si[èe]ge social|directeur de la publication|directrice de la publication|\bpublisher\b|operated by|company name|registered office|verantwortlich|angaben gem[äa][ßs]|bedrijfsnaam|ragione sociale|raz[óo]n social`)
)

// knownProviders are companies whose name in a legal notice never names the
// seller: hosts, shop platforms, payment and delivery services. A name is
// matched on whole words, lower case.
var knownProviders = []string{
	"shopify", "ovh", "ovhcloud", "o2switch", "ionos", "godaddy", "gandi", "hostinger", "automattic",
	"wordpress", "woocommerce", "prestashop", "wix", "wix.com", "squarespace", "webflow", "jimdo", "bigcommerce",
	"cloudflare", "amazon web services", "aws", "google", "microsoft", "meta platforms", "facebook",
	"paypal", "stripe", "klarna", "mollie", "adyen", "sumup", "payplug",
	"infomaniak", "scaleway", "planethoster", "vercel", "netlify", "strato", "hetzner",
	"kinsta", "siteground", "bluehost", "namecheap", "digitalocean", "trustpilot", "sendcloud", "colissimo",
	"mondial relay", "mailchimp", "klaviyo", "brevo", "sendinblue",
}

var reWord = regexp.MustCompile(`[\p{L}\p{N}.]+`)

// isProvider reports whether name is one of the known service providers.
func isProvider(name string) bool {
	words := reWord.FindAllString(strings.ToLower(name), -1)
	joined := " " + strings.Join(words, " ") + " "
	for _, p := range knownProviders {
		if strings.Contains(joined, " "+p+" ") {
			return true
		}
	}
	return false
}

// withoutProviders removes from text what is said about the shop's service
// providers: on each line, everything from the word that introduces one, up
// to the end of the line or to a word that introduces the seller again. A
// host's company number, e-mail address or country must not be taken for
// the seller's.
func withoutProviders(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		for {
			loc := reProvider.FindStringIndex(line)
			if loc == nil {
				b.WriteString(line)
				break
			}
			b.WriteString(line[:loc[0]])
			rest := line[loc[1]:]
			back := reSeller.FindStringIndex(rest)
			if back == nil {
				break
			}
			line = rest[back[0]:]
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Extract runs every pattern over text.
func Extract(text string) Facts {
	if len(text) > maxInput {
		text = text[:maxInput]
	}
	text = withoutProviders(text)
	var f Facts

	for _, m := range reFRID.FindAllStringSubmatch(text, 20) {
		d := digits(m[1])
		switch {
		case len(d) == 14 && luhn(d):
			f.SIRET = appendUnique(f.SIRET, d)
			f.SIREN = appendUnique(f.SIREN, d[:9])
		case len(d) == 9 && luhn(d):
			f.SIREN = appendUnique(f.SIREN, d)
		case len(d) == 9 || len(d) == 14:
			f.InvalidFR = appendUnique(f.InvalidFR, d)
		}
	}
	for _, m := range reVAT.FindAllString(text, 20) {
		f.VAT = appendUnique(f.VAT, strings.ReplaceAll(m, " ", ""))
	}
	for _, m := range reKVK.FindAllStringSubmatch(text, 20) {
		f.KVK = appendUnique(f.KVK, m[1])
	}
	for _, m := range rePIVA.FindAllStringSubmatch(text, 20) {
		f.VAT = appendUnique(f.VAT, "IT"+m[1])
	}
	for _, m := range reOtherID.FindAllString(text, 20) {
		f.OtherIDs = appendUnique(f.OtherIDs, strings.Join(strings.Fields(m), " "))
	}
	for _, m := range reLegalForm.FindAllStringSubmatch(text, 20) {
		if name := strings.TrimSpace(m[1]); !isProvider(name) {
			f.EntityHint = name + " " + m[2]
			break
		}
	}
	for _, m := range reEmail.FindAllString(text, 50) {
		m = strings.ToLower(m)
		if !ignoredEmail(m) {
			f.Emails = appendUnique(f.Emails, m)
		}
	}
	f.addPhones(text)
	// A French VAT number is a key and the company's SIREN.
	if len(f.SIREN) == 0 {
		for _, v := range f.VAT {
			if len(v) == 13 && strings.HasPrefix(v, "FR") && ValidSIREN(v[4:]) {
				f.SIREN = appendUnique(f.SIREN, v[4:])
			}
		}
	}
	f.Placeholder = rePlaceholder.MatchString(text)
	f.CompanyName = companyName(text)
	f.Country = seatCountry(text, f)
	return f
}

// AddContacts adds the e-mail addresses and phone numbers found in text,
// and nothing else: a home page footer gives contact details, but is no
// place to look for the legal entity.
func (f *Facts) AddContacts(text string) {
	if len(text) > maxInput {
		text = text[:maxInput]
	}
	text = withoutProviders(text)
	for _, m := range reEmail.FindAllString(text, 50) {
		if m = strings.ToLower(m); !ignoredEmail(m) {
			f.Emails = appendUnique(f.Emails, m)
		}
	}
	f.addPhones(text)
}

func (f *Facts) addPhones(text string) {
	for _, m := range rePhone.FindAllString(text, 20) {
		f.Phones = appendUnique(f.Phones, digitsPlus(m))
	}
	for _, m := range reLabelledPhone.FindAllStringSubmatch(text, 20) {
		if d := digits(m[1]); len(d) >= 8 && len(d) <= 12 {
			f.Phones = appendUnique(f.Phones, d)
		}
	}
}

func companyName(text string) string {
	for _, m := range reCompany.FindAllStringSubmatch(text, 10) {
		name := strings.Trim(strings.TrimSpace(m[1]), " .-–—\"«»'")
		// Cut at phrases that continue the sentence rather than the name.
		for _, stop := range []string{" exerçant", " dont le", " immatricul", " société ", " au capital", " sous le", " ayant", " qui ", " which ", " registered", " numéro", " nom commercial"} {
			if i := strings.Index(strings.ToLower(name), stop); i > 0 {
				name = strings.TrimSpace(name[:i])
			}
		}
		if n := len([]rune(name)); n >= 2 && n <= 80 && !strings.Contains(name, "@") && !isProvider(name) {
			return name
		}
	}
	return ""
}

func seatCountry(text string, f Facts) string {
	// 1. A country named right after a "registered office" marker.
	for _, seat := range reSeat.FindAllString(text, 10) {
		best, pos := "", len(seat)+1
		for _, c := range countries {
			if loc := c.re.FindStringIndex(seat); loc != nil && loc[0] < pos {
				best, pos = c.code, loc[0]
			}
		}
		if best != "" {
			return best
		}
	}
	// 2. The identifiers themselves designate a country.
	switch {
	case len(f.KVK) > 0:
		return "NL"
	case len(f.SIREN) > 0:
		return "FR"
	case len(f.VAT) > 0:
		cc := f.VAT[0][:2]
		if cc == "AT" || len(cc) == 2 {
			return cc
		}
	}
	return ""
}

// CountriesMentioned lists every country code named anywhere in text, sorted.
func CountriesMentioned(text string) []string {
	if len(text) > maxInput {
		text = text[:maxInput]
	}
	var out []string
	for _, c := range countries {
		if c.re.MatchString(text) {
			out = append(out, c.code)
		}
	}
	sort.Strings(out)
	return out
}

// luhn reports whether the digit string passes the Luhn checksum used by
// SIREN and SIRET numbers.
func luhn(d string) bool {
	sum := 0
	double := false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}

// ValidSIREN reports whether s is nine digits passing the Luhn check.
func ValidSIREN(s string) bool { return len(s) == 9 && digits(s) == s && luhn(s) }

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func digitsPlus(s string) string {
	d := digits(s)
	if strings.HasPrefix(strings.TrimSpace(s), "+") {
		return "+" + d
	}
	return d
}

// ContactEmail picks the address that best stands for the shop: one on the
// shop's own domain, else the first one found. It returns "" when there is
// none.
func (f Facts) ContactEmail(shopDomain string) string {
	shopDomain = strings.ToLower(shopDomain)
	for _, e := range f.Emails {
		if d := e[strings.LastIndexByte(e, '@')+1:]; shopDomain != "" && (d == shopDomain || strings.HasSuffix(d, "."+shopDomain)) {
			return e
		}
	}
	if len(f.Emails) > 0 {
		return f.Emails[0]
	}
	return ""
}

func ignoredEmail(e string) bool {
	for _, suffix := range []string{"@example.com", "@sentry.io", ".png", ".jpg", ".webp", ".gif", ".svg", "@shopify.com", "@2x.png"} {
		if strings.HasSuffix(e, suffix) {
			return true
		}
	}
	return false
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	if len(list) >= 20 {
		return list
	}
	return append(list, v)
}

// sellerTypes are the schema.org types that describe who publishes a page.
var sellerTypes = map[string]bool{
	"Organization": true, "Corporation": true, "LocalBusiness": true, "Store": true,
	"OnlineStore": true, "OnlineBusiness": true, "ClothingStore": true, "HomeGoodsStore": true,
}

var reCountryCode = regexp.MustCompile(`^[A-Za-z]{2}$`)

// AddStructured reads the schema.org blocks of a shop's pages (JSON-LD) and
// fills what the patterns did not find: a phone number, an e-mail address,
// a VAT number, the legal name and the country of the organisation. Like
// the page text, it is what the shop says about itself, and is verified
// elsewhere. Blocks that do not parse are skipped.
func (f *Facts) AddStructured(blocks []string) {
	for _, raw := range blocks {
		var doc any
		if len(raw) > maxInput || json.Unmarshal([]byte(raw), &doc) != nil {
			continue
		}
		f.walkStructured(doc, 0)
	}
	if len(f.SIREN) == 0 {
		for _, v := range f.VAT {
			if len(v) == 13 && strings.HasPrefix(v, "FR") && ValidSIREN(v[4:]) {
				f.SIREN = appendUnique(f.SIREN, v[4:])
			}
		}
	}
	if f.Country == "" {
		f.Country = seatCountry("", *f)
	}
}

func (f *Facts) walkStructured(v any, depth int) {
	if depth > 4 {
		return
	}
	switch x := v.(type) {
	case []any:
		for i, item := range x {
			if i >= 50 {
				break
			}
			f.walkStructured(item, depth+1)
		}
	case map[string]any:
		if graph, ok := x["@graph"]; ok {
			f.walkStructured(graph, depth+1)
		}
		if !isSellerType(x["@type"]) {
			return
		}
		text := func(key string) string {
			s, _ := x[key].(string)
			if len(s) > 200 {
				return ""
			}
			return strings.TrimSpace(s)
		}
		if tel := text("telephone"); tel != "" {
			if d := digits(tel); len(d) >= 8 && len(d) <= 15 {
				f.Phones = appendUnique(f.Phones, digitsPlus(tel))
			}
		}
		if e := strings.ToLower(strings.TrimPrefix(text("email"), "mailto:")); e != "" && reEmail.FindString(e) == e && !ignoredEmail(e) {
			f.Emails = appendUnique(f.Emails, e)
		}
		for _, key := range []string{"vatID", "taxID"} {
			if m := reVAT.FindString(strings.ToUpper(text(key))); m != "" {
				f.VAT = appendUnique(f.VAT, strings.ReplaceAll(m, " ", ""))
			}
		}
		if name := text("legalName"); f.CompanyName == "" && len([]rune(name)) >= 2 && len([]rune(name)) <= 80 && !isProvider(name) {
			f.CompanyName = name
		}
		if addr, ok := x["address"].(map[string]any); ok && f.Country == "" {
			switch c := addr["addressCountry"].(type) {
			case string:
				if reCountryCode.MatchString(c) {
					f.Country = strings.ToUpper(c)
				}
			case map[string]any:
				if name, _ := c["name"].(string); reCountryCode.MatchString(name) {
					f.Country = strings.ToUpper(name)
				}
			}
		}
	}
}

func isSellerType(t any) bool {
	switch x := t.(type) {
	case string:
		return sellerTypes[x]
	case []any:
		for _, item := range x {
			if s, _ := item.(string); sellerTypes[s] {
				return true
			}
		}
	}
	return false
}
