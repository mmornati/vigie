// Package data holds the reference files compiled into the binary.
package data

import _ "embed"

// RDAPBootstrap is the IANA "RDAP bootstrap file for DNS" (RFC 9224),
// fetched from https://data.iana.org/rdap/dns.json.
//
//go:embed rdap-dns.json
var RDAPBootstrap []byte

// TrancoTop100k is the first 100 000 domains of the Tranco list
// (https://tranco-list.eu), one per line, sorted bytewise.
//
//go:embed tranco-top100k.txt
var TrancoTop100k string

// Networks is the bundled list of known shop networks (see docs/NETWORKS.md).
//
//go:embed networks.json
var Networks []byte

// Brands is the list of widely counterfeited brands read by signal S15, one
// per line (see the comment at the top of the file).
//
//go:embed brands.txt
var Brands string

// Whois lists the WHOIS servers of the TLDs without RDAP, as "tld = server".
//
//go:embed whois.txt
var Whois string
