package main

import (
	"bytes"
	"testing"
)

func TestPrintStats(t *testing.T) {
	var b bytes.Buffer
	printStats(&b, 30, map[string]int{"verdict.red": 2, "verdict.green": 5, "cached": 3}, 2)
	want := "Last 30 days: 7 answers, 3 of them from the cache.\n" +
		"  high risk            2\n" +
		"  no worrying signal   5\n" +
		"Shops remembered as found at high risk: 2.\n"
	if b.String() != want {
		t.Errorf("got:\n%s", b.String())
	}
	b.Reset()
	printStats(&b, 7, map[string]int{}, 0)
	if want := "Last 7 days: 0 answers.\nShops remembered as found at high risk: 0.\n"; b.String() != want {
		t.Errorf("got:\n%s", b.String())
	}
}
