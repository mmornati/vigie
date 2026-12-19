package netguard

import (
	"errors"
	"net/netip"
	"testing"
)

func TestPolicyCheck(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.254",
		"127.0.0.1", "127.1.2.3", "169.254.169.254", "172.16.0.1", "172.31.255.255",
		"192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.1.1", "198.18.0.1", "198.19.255.255",
		"198.51.100.7", "203.0.113.7", "224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::7f00:1",
		"64:ff9b::7f00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2",
		"2001:db8::1", "2002:7f00:1::1", "3fff::1", "5f00::1",
		"fc00::1", "fd12:3456:789a::1", "fe80::1", "ff02::1", "fec0::1",
	}
	for _, s := range blocked {
		if err := (Policy{}).Check(netip.MustParseAddr(s)); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: expected ErrBlocked, got %v", s, err)
		}
	}
	allowed := []string{
		"1.1.1.1", "8.8.8.8", "23.227.38.65", "100.63.255.255", "100.128.0.1", "172.15.255.255",
		"172.32.0.1", "192.0.1.1", "198.17.255.255", "198.20.0.1", "223.255.255.254",
		"2606:4700:4700::1111", "2a00:1450:4007:80c::200e", "::ffff:8.8.8.8", "2001:4860:4860::8888",
	}
	for _, s := range allowed {
		if err := (Policy{}).Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s: expected allowed, got %v", s, err)
		}
	}
}

func TestPolicyRejectsZoneAndInvalid(t *testing.T) {
	if err := (Policy{}).Check(netip.Addr{}); !errors.Is(err, ErrBlocked) {
		t.Errorf("zero addr: %v", err)
	}
	if err := (Policy{}).Check(netip.MustParseAddr("2606:4700::1%eth0")); !errors.Is(err, ErrBlocked) {
		t.Errorf("zoned addr: %v", err)
	}
}

func TestPolicyExtra(t *testing.T) {
	extra, err := ParseDenyList(" 8.8.8.8 , 2606:4700::/32,::ffff:9.9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Extra: extra}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111", "9.9.9.9", "::ffff:8.8.8.8"} {
		if err := p.Check(netip.MustParseAddr(s)); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s should be denied by configuration, got %v", s, err)
		}
	}
	if err := p.Check(netip.MustParseAddr("8.8.4.4")); err != nil {
		t.Errorf("8.8.4.4 should stay allowed: %v", err)
	}
	if _, err := ParseDenyList("not-an-ip"); err == nil {
		t.Error("expected an error for a malformed deny list")
	}
}

func TestIPv4OnlyRefusesEveryIPv6Address(t *testing.T) {
	p := Policy{IPv4Only: true}
	for _, s := range []string{"2606:4700:4700::1111", "2a01:e0a:1234:5678::10", "::1"} {
		if err := p.Check(netip.MustParseAddr(s)); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s should be refused, got %v", s, err)
		}
	}
	for _, s := range []string{"8.8.8.8", "::ffff:8.8.8.8"} {
		if err := p.Check(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s is IPv4 and should pass: %v", s, err)
		}
	}
}

func TestDeniedIPv6AddressCoversItsNetwork(t *testing.T) {
	extra, err := ParseDenyList("2a01:e0a:1234:5678:aaaa:bbbb:cccc:dddd, 198.51.100.7")
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Extra: extra}
	// Another device of the same /64.
	if err := p.Check(netip.MustParseAddr("2a01:e0a:1234:5678::42")); !errors.Is(err, ErrBlocked) {
		t.Errorf("the rest of the /64 should be denied, got %v", err)
	}
	if err := p.Check(netip.MustParseAddr("2a01:e0a:1234:9999::42")); err != nil {
		t.Errorf("another network should pass: %v", err)
	}
	// IPv4 stays one address.
	if err := p.Check(netip.MustParseAddr("8.8.4.4")); err != nil {
		t.Errorf("8.8.4.4 should pass: %v", err)
	}
}
