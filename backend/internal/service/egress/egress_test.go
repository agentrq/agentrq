// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// env is a fake environment recording what Setup writes.
type env map[string]string

func (e env) get(k string) string { return e[k] }

func (e env) set(k, v string) error {
	e[k] = v
	return nil
}

func TestSetupWithNoProxyChangesNothing(t *testing.T) {
	e := env{}
	s, err := Setup(e.get, func(k, v string) error {
		t.Fatalf("set %s with no proxy configured", k)
		return nil
	})
	if err != nil || s != (Settings{}) {
		t.Fatalf("Setup = %+v, %v; want nothing", s, err)
	}
}

func TestSetupReadsTheUpperCaseNameFirst(t *testing.T) {
	e := env{
		"HTTPS_PROXY": "http://upper:3128", "https_proxy": "http://lower:3128",
		"http_proxy": "http://plain:3128",
		"no_proxy":   "internal.example",
	}
	s, err := Setup(e.get, e.set)
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{HTTPSProxy: "http://upper:3128", HTTPProxy: "http://plain:3128", NoProxy: "internal.example"}
	if s != want {
		t.Fatalf("Setup = %+v, want %+v", s, want)
	}
	if e["HTTP_PROXY"] != "" {
		t.Fatalf("Setup wrote HTTP_PROXY = %q; net/http reads http_proxy itself", e["HTTP_PROXY"])
	}
}

func TestSetupFillsBothFromAllProxy(t *testing.T) {
	for _, name := range []string{"ALL_PROXY", "all_proxy"} {
		t.Run(name, func(t *testing.T) {
			e := env{name: "http://egress:3128"}
			s, err := Setup(e.get, e.set)
			if err != nil {
				t.Fatal(err)
			}
			if s.HTTPSProxy != "http://egress:3128" || s.HTTPProxy != "http://egress:3128" {
				t.Fatalf("Setup = %+v, want both from %s", s, name)
			}
			if e["HTTPS_PROXY"] != "http://egress:3128" || e["HTTP_PROXY"] != "http://egress:3128" {
				t.Fatalf("environment = %v, want HTTPS_PROXY and HTTP_PROXY set for net/http", e)
			}
		})
	}
}

func TestSetupLetsAnExplicitProxyWinOverAllProxy(t *testing.T) {
	e := env{"ALL_PROXY": "http://all:3128", "https_proxy": "http://tls:3128"}
	s, err := Setup(e.get, e.set)
	if err != nil {
		t.Fatal(err)
	}
	if s.HTTPSProxy != "http://tls:3128" || s.HTTPProxy != "http://all:3128" {
		t.Fatalf("Setup = %+v", s)
	}
	if _, ok := e["HTTPS_PROXY"]; ok {
		t.Fatal("ALL_PROXY overwrote an https proxy that was set")
	}
}

func TestSetupReportsAnEnvironmentItCannotWrite(t *testing.T) {
	e := env{"ALL_PROXY": "http://u:secret@egress:3128"}
	_, err := Setup(e.get, func(string, string) error { return errors.New("read-only") })
	if err == nil || err.Error() != "HTTPS_PROXY from ALL_PROXY: read-only" {
		t.Fatalf("err = %v", err)
	}
}

func TestSetupRefusesAnUnusableProxyWithoutRepeatingIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    env
		want string
	}{
		{"no host", env{"HTTPS_PROXY": "http://u:secret@"}, "HTTPS_PROXY: unusable proxy setting: not a proxy URL"},
		{"unparseable", env{"https_proxy": "http://u:secret@egress:3128/%zz"}, "https_proxy: unusable proxy setting: not a proxy URL"},
		{"wrong scheme", env{"HTTP_PROXY": "ftp://u:secret@egress"}, "HTTP_PROXY: unusable proxy setting: a ftp proxy cannot carry requests; use http, https or socks5"},
		{"from ALL_PROXY", env{"ALL_PROXY": "gopher://u:secret@egress"}, "ALL_PROXY: unusable proxy setting: a gopher proxy cannot carry requests; use http, https or socks5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Setup(tc.e.get, tc.e.set)
			if !errors.Is(err, ErrBadProxy) || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error repeats the password: %v", err)
			}
		})
	}
}

func TestParseTakesEveryKindNetHTTPCanUse(t *testing.T) {
	for _, raw := range []string{"egress:3128", "http://egress", "https://egress", "socks5://egress", "socks5h://egress"} {
		if _, err := Parse(raw); err != nil {
			t.Errorf("Parse(%q) = %v", raw, err)
		}
	}
}

func TestRedactDropsCredentials(t *testing.T) {
	for raw, want := range map[string]string{
		"http://u:secret@egress:3128": "http://egress:3128",
		"egress":                      "http://egress:80",
		"https://u@egress":            "https://egress:443",
		"socks5://u:secret@egress":    "socks5://egress:1080",
		"socks5h://[::1]":             "socks5h://[::1]:1080",
		"ftp://u:secret@egress":       "(unusable)",
	} {
		if got := Redact(raw); got != want {
			t.Errorf("Redact(%q) = %q, want %q", raw, got, want)
		}
	}
}

// logs captures the global logger for one test.
func logs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = prev })
	return &buf
}

// clearProxyEnv unsets every proxy variable for the test, restoring them
// after, so Start's own os.Setenv is undone too.
func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
}

func TestStartLogsTheProxyWithoutItsPassword(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://u:secret@egress:3128")
	t.Setenv("HTTP_PROXY", "http://plain:8080")
	t.Setenv("NO_PROXY", "internal.example")
	buf := logs(t)
	s, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("Start logged %q before the logger is set up", buf.String())
	}
	s.Log()
	out := buf.String()
	for _, want := range []string{`"https":"http://egress:3128"`, `"http":"http://plain:8080"`, `"noProxy":"internal.example"`, "outbound connections go through a proxy"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %s lacks %s", out, want)
		}
	}
	if strings.Contains(out, "secret") {
		t.Fatalf("log repeats the password: %s", out)
	}
}

func TestStartLogsOnlyTheProxiesSet(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("http_proxy", "http://plain:8080")
	buf := logs(t)
	s, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	s.Log()
	if out := buf.String(); strings.Contains(out, `"https"`) || !strings.Contains(out, `"http":"http://plain:8080"`) {
		t.Fatalf("log = %s", out)
	}
}

func TestStartIsSilentWithNoProxy(t *testing.T) {
	clearProxyEnv(t)
	buf := logs(t)
	s, err := Start()
	s.Log()
	if err != nil || buf.Len() != 0 {
		t.Fatalf("Start = %v, logged %q", err, buf.String())
	}
}

func TestStartRefusesAnUnusableProxy(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "ftp://u:secret@egress")
	if _, err := Start(); !errors.Is(err, ErrBadProxy) {
		t.Fatalf("Start = %v, want ErrBadProxy", err)
	}
}
