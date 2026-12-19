package brands

import (
	"reflect"
	"testing"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Zadig & Voltaire - Sac sunny medium noir femme", []string{"Zadig & Voltaire"}},
		{"zadig-et-voltaire sac rocky", []string{"Zadig & Voltaire"}},
		{"GOLDEN GOOSE – Superstar étoile dorée", []string{"Golden Goose"}},
		{"DOUDOUNE À CAPUCHE PJS OLIVE", []string{"Parajumpers"}},
		{"Sac Hermes et foulard Louis Vuitton", []string{"Hermès", "Louis Vuitton"}},
		{"Yves Saint Laurent", []string{"Saint Laurent"}},
		{"Baskets en cuir blanc", nil},
		{"Robe Céline en lin, modèle Chloé", nil},
		{"Monclerc doudoune", nil},
		{"Chaussures de randonnée unikes", nil},
		{"", nil},
	}
	for _, c := range cases {
		if got := Match(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Match(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestEveryListedBrandMatchesItself(t *testing.T) {
	once.Do(load)
	if len(entries) < 60 {
		t.Fatalf("only %d spellings loaded", len(entries))
	}
	for _, e := range entries {
		if got := Match("Article " + e.name + " neuf"); len(got) == 0 {
			t.Errorf("%q does not match itself", e.name)
		}
	}
}
