// Package web holds the page a Vigie server serves to people: paste a
// shop's address, read the result. The files are embedded in the binary.
package web

import "embed"

// App is the page and its assets, under "app/".
//
//go:embed app
var App embed.FS
