package config

import (
	"fmt"
	"log/slog"
	"strings"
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

func setRole(t *testing.T, role string, provider, model, base, key string) {
	t.Helper()
	t.Setenv("VIGIE_"+role+"_PROVIDER", provider)
	t.Setenv("VIGIE_"+role+"_MODEL", model)
	t.Setenv("VIGIE_"+role+"_BASE_URL", base)
	t.Setenv("VIGIE_"+role+"_API_KEY", key)
}

func TestModelLayerIsOffByDefault(t *testing.T) {
	setRole(t, "DECIDE", "", "", "", "")
	setRole(t, "EXTRACT", "", "", "", "")
	c, err := FromEnv()
	if err != nil || c.Decide.Enabled() || c.Extract.Enabled() {
		t.Fatalf("got %+v, %v", c, err)
	}
	if c.DecideThreshold != 0.85 || c.LLMTimeout != 20*time.Second || c.LLMMaxCallsPerDay != 200 {
		t.Fatalf("defaults: %v %v %d", c.DecideThreshold, c.LLMTimeout, c.LLMMaxCallsPerDay)
	}
}

func TestModelRoles(t *testing.T) {
	// The same decision model, directly or through a gateway: only the
	// address, the model name and the key differ.
	for _, base := range []string{"https://api.typesafe.ai", "https://openrouter.ai/api"} {
		setRole(t, "DECIDE", "systemone", "typesafe/jev-1.14", base, "k")
		setRole(t, "EXTRACT", "anthropic", "", "", "k2")
		c, err := FromEnv()
		if err != nil {
			t.Fatal(err)
		}
		if c.Decide.BaseURL != base || c.Extract.Model != DefaultAnthropicModel || c.Extract.BaseURL != "" {
			t.Fatalf("roles: %v %v", c.Decide, c.Extract)
		}
	}
	setRole(t, "DECIDE", "openai", "llama3", "http://ollama:11434/v1", "")
	setRole(t, "EXTRACT", "openai", "~vendor/model-latest", "http://127.0.0.1:1234/v1", "")
	if _, err := FromEnv(); err != nil {
		t.Fatalf("a local server needs no key: %v", err)
	}
}

func TestModelRolesRejected(t *testing.T) {
	cases := map[string][5]string{
		"unknown provider":        {"DECIDE", "typesafe", "m", "https://h", "k"},
		"decision model extracts": {"EXTRACT", "systemone", "m", "https://h", "k"},
		"no model":                {"DECIDE", "systemone", "", "https://h", "k"},
		"model with spaces":       {"DECIDE", "openai", "a b", "https://h", "k"},
		"no base url":             {"DECIDE", "openai", "m", "", "k"},
		"clear text to internet":  {"DECIDE", "openai", "m", "http://api.example.com/v1", "k"},
		"clear text public ip":    {"DECIDE", "openai", "m", "http://8.8.8.8/v1", "k"},
		"credentials in url":      {"DECIDE", "openai", "m", "https://u:p@h/v1", "k"},
		"query in url":            {"DECIDE", "openai", "m", "https://h/v1?key=1", "k"},
		"other scheme":            {"DECIDE", "openai", "m", "file:///etc/passwd", "k"},
		"hosted without key":      {"DECIDE", "systemone", "m", "https://h", ""},
		"anthropic without key":   {"EXTRACT", "anthropic", "", "", ""},
		"key with newline":        {"DECIDE", "systemone", "m", "https://h", "a\r\nX-Injected: 1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			setRole(t, "DECIDE", "", "", "", "")
			setRole(t, "EXTRACT", "", "", "", "")
			setRole(t, c[0], c[1], c[2], c[3], c[4])
			_, err := FromEnv()
			if err == nil {
				t.Fatal("accepted")
			}
			if c[4] != "" && strings.Contains(err.Error(), c[4]) {
				t.Fatalf("the error repeats the key: %v", err)
			}
		})
	}
	setRole(t, "DECIDE", "", "", "", "")
	for _, v := range []string{"0.2", "1.5", "NaN", "high"} {
		t.Setenv("VIGIE_DECIDE_THRESHOLD", v)
		if _, err := FromEnv(); err == nil {
			t.Errorf("threshold %q accepted", v)
		}
	}
}

func TestKeysNeverAppearInFormattedOrLoggedConfig(t *testing.T) {
	setRole(t, "DECIDE", "systemone", "m", "https://h", "sk-decide-secret")
	setRole(t, "EXTRACT", "anthropic", "", "", "sk-extract-secret")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	log := slog.New(slog.NewJSONHandler(&logged, nil))
	log.Info("cfg", "config", c, "decide", c.Decide, "extract", &c.Extract)
	out := logged.String() + fmt.Sprintf("%v %+v %s %+v %#v %v", c.Decide, c.Extract, c.Decide, c, c, &c)
	if strings.Contains(out, "secret") {
		t.Fatalf("a key was printed: %s", out)
	}
}

func TestModeAndSummary(t *testing.T) {
	setRole(t, "DECIDE", "", "", "", "")
	setRole(t, "EXTRACT", "", "", "", "")
	t.Setenv("VIGIE_LLM_SUMMARY", "on")
	if _, err := FromEnv(); err == nil {
		t.Fatal("a summary needs a generative model")
	}
	setRole(t, "EXTRACT", "anthropic", "", "", "k")
	t.Setenv("VIGIE_LLM_MODE", "background")
	c, err := FromEnv()
	if err != nil || !c.LLMSummary || !c.LLMBackground {
		t.Fatalf("got %+v, %v", c, err)
	}
	t.Setenv("VIGIE_LLM_MODE", "later")
	if _, err := FromEnv(); err == nil {
		t.Fatal("unknown mode accepted")
	}
}
