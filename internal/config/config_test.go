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
