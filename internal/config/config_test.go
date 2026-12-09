package config

import (
	"testing"
	"time"
)

func TestFromEnvDefaults(t *testing.T) {
	t.Setenv("VIGIE_LISTEN_ADDR", "")
	t.Setenv("VIGIE_CHECK_DEADLINE_SECONDS", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" || c.CheckDeadline != 15*time.Second {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestFromEnvRejectsBadValues(t *testing.T) {
	cases := map[string][2]string{
		"bad addr":      {"VIGIE_LISTEN_ADDR", "not-an-address"},
		"zero deadline": {"VIGIE_CHECK_DEADLINE_SECONDS", "0"},
		"huge deadline": {"VIGIE_CHECK_DEADLINE_SECONDS", "3600"},
		"text deadline": {"VIGIE_CHECK_DEADLINE_SECONDS", "soon"},
		"bad deny list": {"VIGIE_DENY_IPS", "1.2.3.4,nope"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(kv[0], kv[1])
			if _, err := FromEnv(); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestFromEnvDenyIPs(t *testing.T) {
	t.Setenv("VIGIE_DENY_IPS", "203.0.114.10, 2001:41d0::/32")
	c, err := FromEnv()
	if err != nil || len(c.DenyIPs) != 2 {
		t.Fatalf("DenyIPs=%v err=%v", c.DenyIPs, err)
	}
}

func TestSMTPProbeSettings(t *testing.T) {
	t.Setenv("VIGIE_SMTP_PROBE", "on")
	if _, err := FromEnv(); err == nil {
		t.Fatal("probe without identity must be refused")
	}
	t.Setenv("VIGIE_SMTP_HELO", "vigie.example.org")
	t.Setenv("VIGIE_SMTP_MAIL_FROM", "probe@example.org")
	c, err := FromEnv()
	if err != nil || !c.SMTPProbe {
		t.Fatalf("c=%+v err=%v", c, err)
	}
	// Values end up in SMTP commands: no line breaks or spaces may pass.
	for _, bad := range []string{"probe@example.org\r\nRCPT TO:<x@y.fr>", "a b@example.org", "<x@example.org>"} {
		t.Setenv("VIGIE_SMTP_MAIL_FROM", bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	t.Setenv("VIGIE_SMTP_MAIL_FROM", "probe@example.org")
	t.Setenv("VIGIE_SMTP_HELO", "host\r\nMAIL FROM:<x@y.fr>")
	if _, err := FromEnv(); err == nil {
		t.Error("hostile HELO accepted")
	}
	t.Setenv("VIGIE_SMTP_PROBE", "maybe")
	if _, err := FromEnv(); err == nil {
		t.Error("unknown probe mode accepted")
	}
}
