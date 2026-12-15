// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package egress takes the server's own outbound connections through the
// proxy the environment names, where the network allows no other way out.
//
// Every client here, and the AWS SDK, lego and Sentry with them, finds the
// proxy through net/http's ProxyFromEnvironment, which reads the environment
// once per process. Setup runs before any of them, so the one thing it adds,
// ALL_PROXY, reaches all of them, and a setting that cannot work stops the
// server instead of failing every request with the password in the error.
package egress

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	zlog "github.com/rs/zerolog/log"
)

type err string

func (e err) Error() string { return string(e) }

// Settings are the proxies in effect: HTTPSProxy carries https targets,
// HTTPProxy plain http ones, and NoProxy lists the hosts reached directly.
type Settings struct {
	HTTPSProxy string
	HTTPProxy  string
	NoProxy    string
}

// ErrBadProxy is a proxy setting that cannot be used. Its message never
// repeats the setting, which may hold a password.
const ErrBadProxy err = "unusable proxy setting"

// Setup reads HTTPS_PROXY and HTTP_PROXY, upper case first as net/http has
// it, and NO_PROXY; when neither name of one is set, ALL_PROXY (which net/http
// does not read) fills it, through setenv, for every client to see. A setting
// that could never be used is refused, naming the variable, never its value.
func Setup(getenv func(string) string, setenv func(string, string) error) (Settings, error) {
	first := func(names ...string) (string, string) {
		for _, n := range names {
			if v := getenv(n); v != "" {
				return n, v
			}
		}
		return "", ""
	}
	allName, all := first("ALL_PROXY", "all_proxy")
	_, noProxy := first("NO_PROXY", "no_proxy")
	s := Settings{NoProxy: noProxy}
	for _, v := range []struct {
		upper, lower string
		into         *string
	}{
		{"HTTPS_PROXY", "https_proxy", &s.HTTPSProxy},
		{"HTTP_PROXY", "http_proxy", &s.HTTPProxy},
	} {
		name, raw := first(v.upper, v.lower)
		if raw == "" && all != "" {
			name, raw = allName, all
			if err := setenv(v.upper, all); err != nil {
				return Settings{}, fmt.Errorf("%s from %s: %w", v.upper, allName, err)
			}
		}
		if raw == "" {
			continue
		}
		if _, err := Parse(raw); err != nil {
			return Settings{}, fmt.Errorf("%s: %w", name, err)
		}
		*v.into = raw
	}
	return s, nil
}

// Start is Setup on the process environment. It must run before the first
// outbound request, and before the logger is set up, so Log comes after.
func Start() (Settings, error) {
	return Setup(os.Getenv, os.Setenv)
}

// Log names the proxies in effect, without their credentials.
func (s Settings) Log() {
	if s.HTTPSProxy == "" && s.HTTPProxy == "" {
		return
	}
	ev := zlog.Info()
	if s.HTTPSProxy != "" {
		ev = ev.Str("https", Redact(s.HTTPSProxy))
	}
	if s.HTTPProxy != "" {
		ev = ev.Str("http", Redact(s.HTTPProxy))
	}
	ev.Str("noProxy", s.NoProxy).Msg("outbound connections go through a proxy")
}

// Parse reads a proxy URL as net/http does: one with no scheme is http.
// net/http tunnels through an http or https proxy with CONNECT, and speaks
// SOCKS5 itself; no other kind can carry a request.
func Parse(raw string) (*url.URL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		// url.Parse's error quotes the whole setting, password and all.
		return nil, fmt.Errorf("%w: not a proxy URL", ErrBadProxy)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	}
	return nil, fmt.Errorf("%w: a %s proxy cannot carry requests; use http, https or socks5", ErrBadProxy, u.Scheme)
}

// Redact names a proxy without its credentials: scheme, host and port. A
// setting Parse refuses is named by nothing but that.
func Redact(raw string) string {
	u, err := Parse(raw)
	if err != nil {
		return "(unusable)"
	}
	return u.Scheme + "://" + address(u)
}

// address is the proxy's host:port, its scheme's port when none is given.
func address(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	port := "80"
	switch u.Scheme {
	case "https":
		port = "443"
	case "socks5", "socks5h":
		port = "1080"
	}
	return net.JoinHostPort(u.Hostname(), port)
}
