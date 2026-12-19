package web

import (
	"bytes"
	"os"
	"regexp"
	"testing"
)

// The page and the extension show a result with the same code: the copy
// served here must be the extension's file.
func TestLibIsTheExtensions(t *testing.T) {
	ours, err := App.ReadFile("app/lib.js")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := os.ReadFile("../extension/lib.js")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ours, theirs) {
		t.Error("web/app/lib.js differs from extension/lib.js: copy the extension's file")
	}
}

// The content security policy forbids inline code and other origins; the
// page must not rely on either.
func TestPageLoadsNothingFromElsewhere(t *testing.T) {
	page, err := App.ReadFile("app/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?(https?:)?//`).Match(page) {
		t.Error("the page refers to another origin")
	}
	if regexp.MustCompile(`(?i)<script(\s[^>]*)?>\s*[^<\s]`).Match(page) || regexp.MustCompile(`(?i)\son[a-z]+\s*=|style\s*=|<style`).Match(page) {
		t.Error("the page has inline script, style or event handlers")
	}
	for _, name := range []string{"app/app.js", "app/page.js", "app/lib.js"} {
		js, err := App.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(|new Function`).Match(js) {
			t.Errorf("%s interprets text as markup or code", name)
		}
	}
}
