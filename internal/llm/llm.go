// Package llm is the optional model layer (plan 4). A model answers narrow
// questions about a shop's pages or copies a fact out of them; it never
// produces a score or a verdict, and everything it returns is validated
// here before any other package sees it.
package llm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Errors shared by the adapters. They carry no page text and no key.
var (
	// ErrBudget means the daily call cap was reached.
	ErrBudget = errors.New("llm: daily call budget exhausted")
	// ErrInvalid means the model's output did not pass validation.
	ErrInvalid = errors.New("llm: invalid model output")
	// ErrRefused means the model declined or was cut short.
	ErrRefused = errors.New("llm: no usable answer")
)

// Answer values of a yes/no question.
const (
	Yes = "yes"
	No  = "no"
)

// Choice is one allowed answer of a multiple-choice question.
type Choice struct {
	Key         string
	Description string
}

// Question is one closed question. Without Choices it is a yes/no question.
type Question struct {
	ID          string
	Instruction string
	Choices     []Choice
	// Positive lists the answers that can raise a signal. Only those need
	// evidence; the others change nothing.
	Positive func(value string) bool
}

// Answer is one validated answer.
type Answer struct {
	// Value is Yes, No or a choice key.
	Value string
	// Prob is the model's probability for Value, between 0 and 1. Generative
	// models have no calibrated probability: theirs is 1 and Quote is set.
	Prob float64
	// Quote is a passage of the page text that supports Value. It has been
	// checked to occur in the text. Decision models return none.
	Quote string
}

// Answers maps question IDs to answers. A missing key means "no answer".
type Answers map[string]Answer

// Is reports whether question id was answered value with at least the given
// probability.
func (a Answers) Is(id, value string, threshold float64) bool {
	ans, ok := a[id]
	return ok && ans.Value == value && ans.Prob >= threshold
}

// Decider answers closed questions about a text.
type Decider interface {
	Decide(ctx context.Context, doc Document, questions []Question) (Answers, error)
}

// Facts are free-form facts copied out of the legal pages.
type Facts struct {
	// CompanyName is the seller's legal name, verbatim from the page.
	CompanyName string
}

// Extractor copies facts out of a text.
type Extractor interface {
	Extract(ctx context.Context, doc Document) (Facts, error)
}

// Summary is a short text in each supported language.
type Summary struct {
	FR string `json:"fr"`
	EN string `json:"en"`
}

// Summariser rewrites Vigie's own findings as a few plain sentences. It is
// never given page text.
type Summariser interface {
	Summarise(ctx context.Context, verdict string, findings []string) (Summary, error)
}

// Section is one page given to a model.
type Section struct {
	Name string
	Text string
}

// Document is the bounded page text given to a model.
type Document struct {
	Sections []Section
	// Truncated is true when at least one page was cut to fit its budget.
	Truncated bool
}

// MaxDocumentBytes bounds a Document. It stays under the size at which some
// hosts switch a decision model to a slower, less accurate long-context mode.
const MaxDocumentBytes = 30000

// NewDocument builds a Document from sections, cutting each one to its
// budget (in bytes, on a character boundary). Empty sections are dropped,
// and bank account and card numbers are replaced by a fixed mark.
func NewDocument(budgets map[string]int, sections ...Section) Document {
	var doc Document
	total := 0
	for _, s := range sections {
		text := maskBankNumbers(strings.TrimSpace(s.Text))
		limit := min(budgets[s.Name], MaxDocumentBytes-total)
		if text == "" || limit <= 0 {
			continue
		}
		if len(text) > limit {
			text = cut(text, limit)
			doc.Truncated = true
		}
		total += len(text)
		doc.Sections = append(doc.Sections, Section{Name: s.Name, Text: text})
	}
	return doc
}

// cut shortens text to limit bytes, on a character boundary.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// Excerpt is the start of a page as a Document would carry it: at most limit
// bytes, bank account and card numbers replaced by a fixed mark.
func Excerpt(text string, limit int) string {
	return cut(maskBankNumbers(strings.TrimSpace(text)), limit)
}

// Empty reports whether there is nothing to send.
func (d Document) Empty() bool { return len(d.Sections) == 0 }

// Text is the whole document as searchable text, for quote checks.
func (d Document) Text() string {
	parts := make([]string, 0, len(d.Sections))
	for _, s := range d.Sections {
		parts = append(parts, s.Text)
	}
	return strings.Join(parts, "\n")
}

// render lays the document out as delimited data. The delimiter carries a
// random nonce, so page text cannot close a section or open a fake one.
func (d Document) render() string {
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	tag := hex.EncodeToString(nonce)
	var b strings.Builder
	for _, s := range d.Sections {
		b.WriteString("<<<PAGE " + s.Name + " " + tag + ">>>\n")
		b.WriteString(s.Text)
		b.WriteString("\n<<<END " + tag + ">>>\n")
	}
	return b.String()
}

// squash collapses whitespace, so a quote survives line wrapping.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// Quote lengths accepted as evidence.
const (
	minQuote = 8
	maxQuote = 400
)

// quoted reports whether quote is a verbatim passage of text.
func quoted(text, quote string) bool {
	q := squash(quote)
	return len(q) >= minQuote && len(q) <= maxQuote && strings.Contains(squash(text), q)
}

// Budget caps the number of model calls per UTC day. The count lives in
// memory: a restart resets it, which only ever allows one extra day's worth.
type Budget struct {
	Max int
	Now func() time.Time

	mu   sync.Mutex
	day  string
	used int
}

// Take reserves one call, or reports that the day's budget is spent.
func (b *Budget) Take() bool {
	if b == nil {
		return true
	}
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	day := now().UTC().Format(time.DateOnly)
	b.mu.Lock()
	defer b.mu.Unlock()
	if day != b.day {
		b.day, b.used = day, 0
	}
	if b.used >= b.Max {
		return false
	}
	b.used++
	return true
}
