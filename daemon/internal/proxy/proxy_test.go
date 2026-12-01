// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromEnv(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want Settings
	}{
		{"none", nil, Settings{}},
		{"upper case first", map[string]string{
			"HTTPS_PROXY": "http://a:1", "https_proxy": "http://b:1",
			"HTTP_PROXY": "http://c:1", "http_proxy": "http://d:1",
			"NO_PROXY": "x", "no_proxy": "y",
		}, Settings{HTTPSProxy: "http://a:1", HTTPProxy: "http://c:1", NoProxy: "x"}},
		{"lower case", map[string]string{
			"https_proxy": "http://b:1", "http_proxy": "http://d:1", "no_proxy": "y",
		}, Settings{HTTPSProxy: "http://b:1", HTTPProxy: "http://d:1", NoProxy: "y"}},
		{"ALL_PROXY fills the gaps", map[string]string{
			"ALL_PROXY": "http://all:1", "HTTPS_PROXY": "http://a:1",
		}, Settings{HTTPSProxy: "http://a:1", HTTPProxy: "http://all:1"}},
		{"all_proxy", map[string]string{"all_proxy": "http://all:1"},
			Settings{HTTPSProxy: "http://all:1", HTTPProxy: "http://all:1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FromEnv(env(c.env)); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestForPicksTheProxyAndHonoursNoProxy(t *testing.T) {
	s := Settings{
		HTTPSProxy: "http://user:secret@proxy.internal:3128",
		HTTPProxy:  "plain.internal:8080",
		NoProxy:    "skip.com, .sub.org,*.star.net,10.0.0.0/8,192.168.1.5,[::5],port.com:8443,  ,fe80::1",
	}
	cases := []struct {
		scheme, host string
		want         string // Redact of the proxy, "" for direct
	}{
		{"wss", "app.agentrq.com:443", "http://proxy.internal:3128"},
		{"https", "app.agentrq.com", "http://proxy.internal:3128"},
		{"ws", "app.agentrq.com:80", "http://plain.internal:8080"},
		{"http", "app.agentrq.com", "http://plain.internal:8080"},
		// NO_PROXY: a name covers itself and its subdomains.
		{"wss", "skip.com:443", ""},
		{"wss", "a.skip.com:443", ""},
		{"wss", "SKIP.com:443", ""},
		{"wss", "noskip.com:443", "http://proxy.internal:3128"},
		// A leading "." or "*." covers the subdomains only.
		{"wss", "a.sub.org:443", ""},
		{"wss", "sub.org:443", "http://proxy.internal:3128"},
		{"wss", "a.star.net:443", ""},
		{"wss", "star.net:443", "http://proxy.internal:3128"},
		// IPs and CIDRs.
		{"wss", "10.1.2.3:443", ""},
		{"wss", "11.1.2.3:443", "http://proxy.internal:3128"},
		{"wss", "192.168.1.5:443", ""},
		{"wss", "192.168.1.6:443", "http://proxy.internal:3128"},
		{"wss", "[::5]:443", ""},
		{"wss", "[fe80::1]:443", ""},
		{"wss", "[fe80::2]:443", "http://proxy.internal:3128"},
		// An entry with a port matches that port only.
		{"wss", "port.com:8443", ""},
		{"wss", "port.com:443", "http://proxy.internal:3128"},
		// This machine never goes through a proxy.
		{"wss", "localhost:3000", ""},
		{"wss", "127.0.0.1:3000", ""},
		{"wss", "[::1]:3000", ""},
	}
	for _, c := range cases {
		p, err := s.For(c.scheme, c.host)
		if err != nil {
			t.Fatalf("%s %s: %v", c.scheme, c.host, err)
		}
		got := ""
		if p != nil {
			got = Redact(p)
		}
		if got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.scheme, c.host, got, c.want)
		}
	}
}

func TestForStarBypassesEverything(t *testing.T) {
	s := Settings{HTTPSProxy: "http://p:1", NoProxy: "*"}
	if p, err := s.For("https", "app.agentrq.com:443"); p != nil || err != nil {
		t.Fatalf("got %v, %v", p, err)
	}
}

func TestForWithNoProxySetIsDirect(t *testing.T) {
	if p, err := (Settings{HTTPProxy: "http://p:1"}).For("https", "a:443"); p != nil || err != nil {
		t.Fatalf("got %v, %v", p, err)
	}
	if p, err := (Settings{HTTPSProxy: "http://p:1"}).For("http", "a:80"); p != nil || err != nil {
		t.Fatalf("got %v, %v", p, err)
	}
}

func TestBadProxyNeverRepeatsTheSetting(t *testing.T) {
	for _, raw := range []string{
		"http://user:hunter2@[bad",
		"http://user:hunter2@",
		"socks5://user:hunter2@proxy:1080",
	} {
		_, err := Settings{HTTPSProxy: raw}.For("https", "a:443")
		if !errors.Is(err, ErrBadProxy) {
			t.Fatalf("%q: got %v, want ErrBadProxy", raw, err)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("%q: the error leaks the password: %v", raw, err)
		}
		if err := (Settings{HTTPProxy: raw}).Validate(); !errors.Is(err, ErrBadProxy) {
			t.Fatalf("%q: Validate got %v", raw, err)
		}
	}
	if err := (Settings{HTTPSProxy: "http://p:1", HTTPProxy: "https://p"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (Settings{}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRedact(t *testing.T) {
	for raw, want := range map[string]string{
		"http://user:pw@proxy:3128": "http://proxy:3128",
		"http://proxy":              "http://proxy:80",
		"https://user@proxy":        "https://proxy:443",
	} {
		u, _ := url.Parse(raw)
		if got := Redact(u); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}
