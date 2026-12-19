// Package brands recognises the names of widely counterfeited brands in
// short texts such as product titles. It returns names from its own list
// only, never the text it was given.
package brands

import (
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/mmornati/vigie/data"
)

// maxText bounds what is read from one text.
const maxText = 300

type entry struct {
	name   string // as the brand writes it
	needle string // " normalised spelling "
}

var (
	once    sync.Once
	entries []entry
)

func load() {
	for _, line := range strings.Split(data.Brands, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		spellings := strings.Split(line, "=")
		name := strings.TrimSpace(spellings[0])
		for _, sp := range spellings {
			if n := normalise(sp); n != "" {
				entries = append(entries, entry{name: name, needle: " " + n + " "})
			}
		}
	}
}

// fold maps the accented letters met in brand names and titles.
var fold = strings.NewReplacer("é", "e", "è", "e", "ê", "e", "ë", "e", "à", "a", "â", "a", "ä", "a",
	"ô", "o", "ö", "o", "î", "i", "ï", "i", "û", "u", "ü", "u", "ù", "u", "ç", "c")

// normalise lowers s, folds accents and keeps letters and digits only,
// separated by single spaces. "&", "et" and "and" between words are dropped,
// so "Zadig & Voltaire", "zadig-et-voltaire" and "ZADIG VOLTAIRE" agree.
func normalise(s string) string {
	s = fold.Replace(strings.ToLower(s))
	words := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	out := words[:0]
	for i, w := range words {
		if (w == "et" || w == "and") && i > 0 && i < len(words)-1 {
			continue
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// Match returns the listed brands named in text, in alphabetical order.
func Match(text string) []string {
	once.Do(load)
	if len(text) > maxText {
		text = strings.ToValidUTF8(text[:maxText], "")
	}
	hay := " " + normalise(text) + " "
	if len(hay) < 5 {
		return nil
	}
	var found []string
	for _, e := range entries {
		if strings.Contains(hay, e.needle) && !contains(found, e.name) {
			found = append(found, e.name)
		}
	}
	sort.Strings(found)
	return found
}

// Listed reports whether name is a brand of the list, written as the list
// writes it.
func Listed(name string) bool {
	once.Do(load)
	for _, e := range entries {
		if e.name == name {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
