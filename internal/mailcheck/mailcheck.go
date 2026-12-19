// Package mailcheck tests whether a contact e-mail address can receive mail
// (plan 3.5): a DNS check that is always on, and an optional SMTP dialogue
// that never sends a message.
package mailcheck

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"sort"
	"strings"
	"time"

	"github.com/mmornati/vigie/internal/netguard"
)

// Outcome is the result for one address.
type Outcome string

// Outcomes. Only NoMailDomain and Rejected are red flags.
const (
	// Deliverable: the domain accepts mail and, if probed, the mailbox was accepted.
	Deliverable Outcome = "deliverable"
	// NoMailDomain: the domain does not exist or cannot receive mail at all.
	NoMailDomain Outcome = "no_mail_domain"
	// Rejected: the server permanently refused this recipient.
	Rejected Outcome = "rejected"
	// CatchAll: the server accepts any recipient, so nothing can be concluded.
	CatchAll Outcome = "catch_all"
	// Inconclusive: temporary failure, policy block of our address, timeout.
	Inconclusive Outcome = "inconclusive"
)

// DNS is the subset of net.Resolver used here.
type DNS interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// Dialer opens a guarded TCP connection (netguard.Fetcher.DialGuarded): the
// MX host is attacker-influenced and must obey the same address policy as
// HTTP targets.
type Dialer func(ctx context.Context, host string, port uint16) (net.Conn, error)

// Checker verifies addresses.
type Checker struct {
	DNS DNS
	// Dial enables the SMTP probe when non-nil.
	Dial Dialer
	// HelloName is the name given in EHLO; it should match the server's PTR.
	HelloName string
	// MailFrom is the envelope sender used for the probe.
	MailFrom string
	// Timeout bounds the whole SMTP dialogue. Zero means 8 seconds.
	Timeout time.Duration
}

// Check evaluates one e-mail address.
func (c *Checker) Check(ctx context.Context, address string) Outcome {
	at := strings.LastIndexByte(address, '@')
	if at <= 0 || at == len(address)-1 {
		return Inconclusive
	}
	domain := strings.ToLower(address[at+1:])
	// The address comes from a page. A name that is not a public one
	// (nas.lan, fritz.box) is not looked up: on a home network the answer
	// would tell the page's author what exists there.
	if _, err := netguard.ParseTarget("https://" + domain + "/"); err != nil {
		return Inconclusive
	}
	hosts, state := c.mailHosts(ctx, domain)
	if state != Deliverable {
		return state
	}
	if c.Dial == nil {
		return Deliverable
	}
	return c.probe(ctx, hosts[0], address, domain)
}

// mailHosts returns the hosts that receive mail for domain, best first.
func (c *Checker) mailHosts(ctx context.Context, domain string) ([]string, Outcome) {
	mxs, err := c.DNS.LookupMX(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && !dnsErr.IsNotFound {
			return nil, Inconclusive // resolver failure, not an answer
		}
	}
	if len(mxs) > 0 {
		// RFC 7505 "null MX": the domain declares it accepts no mail.
		if len(mxs) == 1 && (mxs[0].Host == "." || mxs[0].Host == "") {
			return nil, NoMailDomain
		}
		sort.SliceStable(mxs, func(i, j int) bool { return mxs[i].Pref < mxs[j].Pref })
		var hosts []string
		for _, mx := range mxs {
			if h := strings.TrimSuffix(mx.Host, "."); h != "" {
				hosts = append(hosts, h)
			}
		}
		if len(hosts) > 0 {
			return hosts, Deliverable
		}
		return nil, NoMailDomain
	}
	// No MX: RFC 5321 falls back to the domain's own address records.
	addrs, herr := c.DNS.LookupHost(ctx, domain)
	if herr != nil {
		var dnsErr *net.DNSError
		if errors.As(herr, &dnsErr) && !dnsErr.IsNotFound {
			return nil, Inconclusive
		}
		return nil, NoMailDomain
	}
	if len(addrs) == 0 {
		return nil, NoMailDomain
	}
	return []string{domain}, Deliverable
}

// probe runs EHLO / MAIL FROM / RCPT TO / QUIT. DATA is never sent.
func (c *Checker) probe(ctx context.Context, mxHost, address, domain string) Outcome {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := c.Dial(ctx, mxHost, 25)
	if err != nil {
		return Inconclusive
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)

	client, err := smtp.NewClient(conn, mxHost)
	if err != nil {
		return Inconclusive
	}
	defer client.Close()
	if err := client.Hello(c.HelloName); err != nil {
		return Inconclusive
	}
	if err := client.Mail(c.MailFrom); err != nil {
		return Inconclusive // the server refuses us, not the recipient
	}
	target := classify(client.Rcpt(address))
	if target == Inconclusive {
		_ = client.Quit()
		return Inconclusive
	}
	// Control: a random recipient on the same domain. If it is accepted the
	// server accepts everything and the first answer means nothing.
	control := classify(client.Rcpt("vigie-" + randomHex(8) + "@" + domain))
	_ = client.Quit()
	switch {
	case target == Deliverable && control == Deliverable:
		return CatchAll
	case target == Deliverable:
		return Deliverable
	case target == Rejected:
		return Rejected
	}
	return Inconclusive
}

// classify maps the reply to RCPT TO onto an outcome.
func classify(err error) Outcome {
	if err == nil {
		return Deliverable
	}
	var te *textproto.Error
	if !errors.As(err, &te) {
		return Inconclusive
	}
	if te.Code < 500 {
		return Inconclusive // 4xx: greylisting, try later
	}
	msg := strings.ToLower(te.Msg)
	// Enhanced status 5.7.x and these phrases mean "your server is not
	// welcome", which says nothing about the mailbox.
	for _, policy := range []string{"5.7.", "blocked", "blacklist", "block list", "spamhaus", "denied", "not authorized", "not authorised", "reputation", "policy", "relay"} {
		if strings.Contains(msg, policy) {
			return Inconclusive
		}
	}
	// 550/551/553 with a mailbox status: 5.1.1, 5.1.10, 5.2.1, or the
	// classic wording used when no enhanced code is given.
	if te.Code == 550 || te.Code == 551 || te.Code == 553 {
		for _, mailbox := range []string{"5.1.1", "5.1.10", "5.2.1", "5.5.0", "does not exist", "doesn't exist", "unknown", "no such", "not found", "unavailable", "invalid recipient", "user not", "recipient rejected", "undeliverable"} {
			if strings.Contains(msg, mailbox) {
				return Rejected
			}
		}
	}
	return Inconclusive
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
