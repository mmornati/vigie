// Package netguard is the only way Vigie talks to hosts derived from user
// input or from fetched content. It enforces the SSRF rules of plan 5.2.
package netguard

import (
	"errors"
	"fmt"
	"net/netip"
)

// ErrBlocked is returned when an address or URL is refused by the policy.
var ErrBlocked = errors.New("netguard: destination not allowed")

// denied lists every special-purpose range from the IANA IPv4 and IPv6
// special-purpose address registries, plus multicast and reserved space.
// Go has no "is public" predicate: netip.Addr.IsGlobalUnicast is true for
// private ranges, so the list is explicit.
var denied = mustPrefixes(
	"0.0.0.0/8",       // "this network"
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // carrier-grade NAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, cloud metadata
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // deprecated 6to4 relay anycast
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast
	"64:ff9b::/96",    // NAT64
	"64:ff9b:1::/48",  // local-use NAT64
	"100::/64",        // discard-only
	"2001::/23",       // IETF protocol assignments (Teredo, ORCHID, ...)
	"2001:db8::/32",   // documentation
	"2002::/16",       // 6to4
	"3fff::/20",       // documentation
	"5f00::/16",       // SRv6 SIDs
)

// globalUnicastV6 is the only IPv6 block from which public addresses are
// allocated. Everything outside it (loopback, ULA, link-local, multicast,
// unspecified, IPv4-compatible) is refused without needing a deny entry.
var globalUnicastV6 = netip.MustParsePrefix("2000::/3")

// Policy decides whether a destination address may be contacted.
type Policy struct {
	// Extra holds additional denied prefixes, typically the server's own
	// public addresses (VIGIE_DENY_IPS).
	Extra []netip.Prefix
	// IPv4Only refuses every IPv6 destination. On a home network the
	// devices of the house have global IPv6 addresses, which no list of
	// private ranges can tell from a shop's: an executor there reads over
	// IPv4, where the house is behind one address.
	IPv4Only bool
}

// Check returns nil when addr is a public unicast address that is not
// explicitly denied, and an error wrapping ErrBlocked otherwise.
func (p Policy) Check(addr netip.Addr) error {
	if !addr.IsValid() {
		return fmt.Errorf("%w: invalid address", ErrBlocked)
	}
	if addr.Zone() != "" {
		return fmt.Errorf("%w: zoned address", ErrBlocked)
	}
	// ::ffff:127.0.0.1 must be judged as 127.0.0.1.
	addr = addr.Unmap()
	if addr.Is6() && p.IPv4Only {
		return fmt.Errorf("%w: IPv6 is not used here", ErrBlocked)
	}
	if addr.Is6() && !globalUnicastV6.Contains(addr) {
		return fmt.Errorf("%w: %s is not global unicast", ErrBlocked, addr)
	}
	for _, pfx := range denied {
		if pfx.Contains(addr) {
			return fmt.Errorf("%w: %s is in %s", ErrBlocked, addr, pfx)
		}
	}
	for _, pfx := range p.Extra {
		if pfx.Contains(addr) {
			return fmt.Errorf("%w: %s is denied by configuration", ErrBlocked, addr)
		}
	}
	return nil
}

// ParseDenyList parses a comma-separated list of addresses or CIDR prefixes.
// A bare IPv6 address stands for its /64: a network is given a prefix, not
// one address, and its other devices live in the same one.
func ParseDenyList(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range splitAndTrim(s) {
		if pfx, err := netip.ParsePrefix(item); err == nil {
			out = append(out, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("invalid address or prefix %q", item)
		}
		addr = addr.Unmap()
		bits := addr.BitLen()
		if addr.Is6() {
			bits = 64
		}
		out = append(out, netip.PrefixFrom(addr, bits).Masked())
	}
	return out, nil
}

func splitAndTrim(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			item := trimSpace(s[start:i])
			if item != "" {
				out = append(out, item)
			}
			start = i + 1
		}
	}
	return out
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func mustPrefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}
