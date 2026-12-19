package mailcheck

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDNS struct {
	mx    map[string][]*net.MX
	hosts map[string][]string
	fail  map[string]bool
}

func (d *fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if d.fail[name] {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if mx, ok := d.mx[name]; ok {
		return mx, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (d *fakeDNS) LookupHost(_ context.Context, host string) ([]string, error) {
	if h, ok := d.hosts[host]; ok {
		return h, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestDNSLevel(t *testing.T) {
	dns := &fakeDNS{
		mx: map[string][]*net.MX{
			"ok.example.com":   {{Host: "mx2.example.com.", Pref: 20}, {Host: "mx1.example.com.", Pref: 10}},
			"null.example.com": {{Host: ".", Pref: 0}},
		},
		hosts: map[string][]string{"a-only.example.com": {"203.0.114.5"}},
		fail:  map[string]bool{"broken.example.com": true},
	}
	c := &Checker{DNS: dns}
	cases := map[string]Outcome{
		"info@ok.example.com":     Deliverable,
		"info@null.example.com":   NoMailDomain,
		"info@a-only.example.com": Deliverable,
		"info@gone.example.com":   NoMailDomain,
		"info@broken.example.com": Inconclusive,
		"not-an-address":          Inconclusive,
		"@example.com":            Inconclusive,
		"trailing@":               Inconclusive,
	}
	for addr, want := range cases {
		if got := c.Check(context.Background(), addr); got != want {
			t.Errorf("%s: got %s, want %s", addr, got, want)
		}
	}
	hosts, _ := c.mailHosts(context.Background(), "ok.example.com")
	if len(hosts) != 2 || hosts[0] != "mx1.example.com" {
		t.Errorf("MX order: %v", hosts)
	}
}

// smtpServer is a scripted SMTP server recording every command it receives.
type smtpServer struct {
	ln       net.Listener
	rcpt     func(addr string) string // reply line for RCPT TO
	mailFrom string                   // reply for MAIL FROM, default 250
	mu       sync.Mutex
	commands []string
}

func newSMTPServer(t *testing.T, rcpt func(string) string) *smtpServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &smtpServer{ln: ln, rcpt: rcpt, mailFrom: "250 2.1.0 OK"}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *smtpServer) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	fmt.Fprint(conn, "220 mx.test ESMTP\r\n")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		s.mu.Lock()
		s.commands = append(s.commands, line)
		s.mu.Unlock()
		verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch verb {
		case "EHLO", "HELO":
			fmt.Fprint(conn, "250 mx.test\r\n")
		case "MAIL":
			fmt.Fprint(conn, s.mailFrom+"\r\n")
		case "RCPT":
			addr := strings.Trim(strings.TrimPrefix(strings.ToUpper(line), "RCPT TO:"), "<> ")
			fmt.Fprint(conn, s.rcpt(strings.ToLower(addr))+"\r\n")
		case "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "502 not implemented\r\n")
		}
	}
}

func (s *smtpServer) dial(ctx context.Context, _ string, _ uint16) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", s.ln.Addr().String())
}

func probeChecker(s *smtpServer) *Checker {
	dns := &fakeDNS{mx: map[string][]*net.MX{"shop.example.com": {{Host: "mx.shop.example.com.", Pref: 10}}}}
	return &Checker{DNS: dns, Dial: s.dial, HelloName: "vigie.example.org", MailFrom: "probe@vigie.example.org", Timeout: 3 * time.Second}
}

func TestProbeOutcomes(t *testing.T) {
	const target = "info@shop.example.com"
	cases := []struct {
		name string
		rcpt func(string) string
		want Outcome
	}{
		{"mailbox exists", func(a string) string {
			if a == target {
				return "250 2.1.5 OK"
			}
			return "550 5.1.1 user unknown"
		}, Deliverable},
		{"mailbox deleted (gmail wording)", func(string) string {
			return "550 5.1.1 The email account that you tried to reach does not exist."
		}, Rejected},
		{"mailbox deleted (outlook wording)", func(string) string {
			return "550 5.5.0 Requested action not taken: mailbox unavailable"
		}, Rejected},
		{"catch-all server", func(string) string { return "250 2.1.5 Ok" }, CatchAll},
		{"greylisting", func(string) string { return "451 4.7.1 Greylisted, try again later" }, Inconclusive},
		{"our IP is blocked", func(string) string { return "550 5.7.1 Service unavailable; client host blocked using Spamhaus" }, Inconclusive},
		{"relay denied", func(string) string { return "554 5.7.1 Relay access denied" }, Inconclusive},
		{"unexplained 550", func(string) string { return "550 no" }, Inconclusive},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSMTPServer(t, c.rcpt)
			if got := probeChecker(s).Check(context.Background(), target); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, cmd := range s.commands {
				if strings.HasPrefix(strings.ToUpper(cmd), "DATA") {
					t.Fatal("the probe sent DATA: a message must never be sent")
				}
			}
		})
	}
}

func TestProbeSenderRefusedAndDialFailure(t *testing.T) {
	s := newSMTPServer(t, func(string) string { return "250 OK" })
	s.mailFrom = "550 5.7.1 sender rejected"
	if got := probeChecker(s).Check(context.Background(), "info@shop.example.com"); got != Inconclusive {
		t.Errorf("sender refused: got %s", got)
	}
	c := probeChecker(s)
	c.Dial = func(context.Context, string, uint16) (net.Conn, error) { return nil, errors.New("port 25 blocked") }
	if got := c.Check(context.Background(), "info@shop.example.com"); got != Inconclusive {
		t.Errorf("dial failure: got %s", got)
	}
}

func TestClassifyNonSMTPError(t *testing.T) {
	if classify(errors.New("connection reset")) != Inconclusive {
		t.Error("transport errors are inconclusive")
	}
	if classify(&textproto.Error{Code: 552, Msg: "5.2.2 mailbox full"}) != Inconclusive {
		t.Error("a full mailbox exists: not a rejection")
	}
}

// countingDNS notes that it was asked.
type countingDNS struct {
	fakeDNS
	asked int
}

func (d *countingDNS) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	d.asked++
	return d.fakeDNS.LookupMX(ctx, name)
}

func (d *countingDNS) LookupHost(ctx context.Context, host string) ([]string, error) {
	d.asked++
	return d.fakeDNS.LookupHost(ctx, host)
}

func TestNamesOfAPrivateNetworkAreNotLookedUp(t *testing.T) {
	dns := &countingDNS{fakeDNS: fakeDNS{hosts: map[string][]string{"nas.lan": {"192.168.1.20"}}}}
	c := &Checker{DNS: dns}
	for _, address := range []string{"contact@nas.lan", "a@diskstation.home", "a@router", "a@192.168.1.1", "a@localhost"} {
		if got := c.Check(context.Background(), address); got != Inconclusive {
			t.Errorf("%s: %v, want inconclusive", address, got)
		}
	}
	if dns.asked != 0 {
		t.Errorf("the resolver was asked %d times about names that are not public", dns.asked)
	}
}
