// Package data holds the reference files compiled into the binary.
package data

import _ "embed"

// RDAPBootstrap is the IANA "RDAP bootstrap file for DNS" (RFC 9224),
// fetched from https://data.iana.org/rdap/dns.json. Refresh it with
// scripts/update-data.sh.
//
//go:embed rdap-dns.json
var RDAPBootstrap []byte
