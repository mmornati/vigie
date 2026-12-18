package eval

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/vigie/internal/check"
	"github.com/mmornati/vigie/internal/mailcheck"
)

// A recording of a check replays to the very same report.
func TestRecordingReplaysToTheSameReport(t *testing.T) {
	fixtures, rc := load(t)
	var src *Fixture
	for i := range fixtures {
		if fixtures[i].Name == "shell-nl" {
			src = &fixtures[i]
		}
	}
	if src == nil {
		t.Fatal("fixture shell-nl not found")
	}
	mx := dns{}
	for _, d := range src.MX {
		mx[d] = true
	}
	rec := NewRecorder()
	c := &check.Checker{
		NewSession: func(int, int64) check.Session { return rec.Session(&session{f: src}) },
		RDAP:       rc,
		Deadline:   30 * time.Second,
		Now:        func() time.Time { return src.Now },
		Mail:       &mailcheck.Checker{DNS: rec.DNS(mx)},
	}
	rep, err := c.Check(context.Background(), src.URL)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "recorded")
	if err := rec.Write(dir, src.URL, rep); err != nil {
		t.Fatal(err)
	}
	if err := rec.Write(dir, src.URL, rep); err == nil {
		t.Error("writing over a recording must be refused")
	}

	replayed, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 1 || len(replayed[0].Signals) != len(rep.Signals) {
		t.Fatalf("recorded fixture: %+v", replayed)
	}
	res := Run(context.Background(), replayed, rc, nil)[0]
	if res.Status() != Pass {
		t.Fatalf("replay: %s %v", res.Status(), res.Mismatches())
	}
	if res.Report.Score != rep.Score || res.Report.Coverage != rep.Coverage {
		t.Errorf("replay score %d/%d, recorded %d/%d", res.Report.Score, res.Report.Coverage, rep.Score, rep.Coverage)
	}
}

// Registration records are reduced before they reach the disk: what the
// signals read stays, contact details go.
func TestRecordedRegistrationDataIsReduced(t *testing.T) {
	in := `{"ldhName":"shop.example","events":[{"eventAction":"registration","eventDate":"2020-01-02T03:04:05Z"}],
	"entities":[{"roles":["registrant"],"vcardArray":["vcard",[
	 ["version",{},"text","4.0"],["fn",{},"text","Jane Roe"],["org",{},"text","Roe Trading"],
	 ["email",{},"text","jane@roe.example"],["tel",{"type":"voice"},"uri","tel:+33.199001234"],
	 ["adr",{"cc":"FR"},"text",["","","1 private street","Paris","","75001",""]]]]}]}`
	out := string(reduceRDAP([]byte(in)))
	for _, gone := range []string{"jane@roe.example", "199001234", "private street", "75001"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q survived the reduction:\n%s", gone, out)
		}
	}
	for _, kept := range []string{"2020-01-02T03:04:05Z", "Roe Trading", `"cc": "FR"`, "registrant"} {
		if !strings.Contains(out, kept) {
			t.Errorf("%q was lost:\n%s", kept, out)
		}
	}
	if !json.Valid([]byte(out)) {
		t.Error("reduced record is not JSON")
	}
	if page := []byte("<html>not a record</html>"); string(reduceRDAP(page)) != string(page) {
		t.Error("a body that is no registration record must be left alone")
	}
}

func TestFileNamesAreReadableAndUnique(t *testing.T) {
	used := map[string]bool{"fixture.json": true}
	html := saved{header: map[string]string{"Content-Type": "text/html"}, body: []byte("<p>x</p>")}
	js := saved{header: map[string]string{"Content-Type": "application/json"}, body: []byte("{}")}
	got := []string{
		fileName("https://shop.example/", html, used),
		fileName("https://shop.example/pages/Mentions-Légales", html, used),
		fileName("https://shop.example/pages/mentions-l-gales", html, used),
		fileName("https://shop.example/products.json?limit=100", js, used),
		fileName("https://rdap.example/domain/shop.example", js, used),
	}
	want := []string{"home.html", "pages-mentions-l-gales.html", "pages-mentions-l-gales-2.html",
		"shop-example-products-json-limit-100.json", "rdap-example-domain-shop-example.json"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("name %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestWriteRefusesAFilledDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder().Write(dir, "https://shop.example/", &check.Report{}); err == nil {
		t.Error("want an error")
	}
}
