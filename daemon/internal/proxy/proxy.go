// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Package proxy takes the daemon's connections to the backend through an HTTP
// proxy, with CONNECT, where the network allows no other way out.
//
// The WebSocket dialer opens its own connections, so the proxy net/http finds
// in the environment never reached it: TLS went to the proxy, which answered
// in plain HTTP. This package dials the proxy, opens the tunnel and only then
// starts TLS, to the backend's own name.
package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Settings say which proxy to use, and for which hosts not to.
//
// Enrolment, the release feed and the backend socket all take them, so each
// goes the same way. NO_PROXY's syntax is net/http's; ALL_PROXY, which net/http
// does not read, is the fallback curl has.
type Settings struct {
	// HTTPSProxy carries https and wss targets: the backend, the release feed.
	HTTPSProxy string
	// HTTPProxy carries http and ws ones, a server enrolled with --insecure.
	HTTPProxy string
	// NoProxy lists the hosts reached directly, NO_PROXY's syntax.
	NoProxy string
}

// FromEnv reads HTTPS_PROXY and HTTP_PROXY, each falling back to ALL_PROXY,
// and NO_PROXY; the upper-case name first, then the lower-case one.
func FromEnv(getenv func(string) string) Settings {
	first := func(names ...string) string {
		for _, n := range names {
			if v := getenv(n); v != "" {
				return v
			}
		}
		return ""
	}
	all := first("ALL_PROXY", "all_proxy")
	s := Settings{
		HTTPSProxy: first("HTTPS_PROXY", "https_proxy"),
		HTTPProxy:  first("HTTP_PROXY", "http_proxy"),
		NoProxy:    first("NO_PROXY", "no_proxy"),
	}
	if s.HTTPSProxy == "" {
		s.HTTPSProxy = all
	}
	if s.HTTPProxy == "" {
		s.HTTPProxy = all
	}
	return s
}

// ErrBadProxy is a proxy setting that cannot be used. Its message never
// repeats the setting, which may hold a password.
var ErrBadProxy = errors.New("unusable proxy setting")

// For answers the proxy for a target (scheme and host[:port]), or nil to go
// direct: none is set, the host is in NO_PROXY, or it is this machine.
func (s Settings) For(scheme, hostport string) (*url.URL, error) {
	raw := s.HTTPProxy
	port := "80"
	if scheme == "https" || scheme == "wss" {
		raw, port = s.HTTPSProxy, "443"
	}
	if raw == "" {
		return nil, nil
	}
	host, p, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	} else {
		port = p
	}
	if loopback(host) || bypass(s.NoProxy, strings.ToLower(host), port) {
		return nil, nil
	}
	return parse(raw)
}

// Validate refuses a proxy setting that could never be used, so a typo stops
// the daemon at start rather than failing every connection after it.
func (s Settings) Validate() error {
	for _, raw := range []string{s.HTTPSProxy, s.HTTPProxy} {
		if raw == "" {
			continue
		}
		if _, err := parse(raw); err != nil {
			return err
		}
	}
	return nil
}

// parse reads a proxy URL; one with no scheme is http, as net/http has it.
func parse(raw string) (*url.URL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		// url.Parse's error quotes the whole setting, password and all.
		return nil, fmt.Errorf("%w: not a proxy URL", ErrBadProxy)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: a %s proxy cannot tunnel with CONNECT; use an http or https one", ErrBadProxy, u.Scheme)
	}
	return u, nil
}

// Redact names a proxy without its credentials: scheme, host and port.
func Redact(u *url.URL) string {
	return u.Scheme + "://" + address(u)
}

// address is the proxy's host:port, its scheme's port when none is given.
func address(u *url.URL) string {
	if u.Port() != "" {
		return u.Host
	}
	if u.Scheme == "https" {
		return net.JoinHostPort(u.Hostname(), "443")
	}
	return net.JoinHostPort(u.Hostname(), "80")
}

// loopback is this machine, which a proxy never carries, as net/http has it.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// bypass reports whether NO_PROXY names the host, in net/http's syntax: "*",
// an IP, a CIDR, or a domain with its subdomains (a leading "." or "*." means
// the subdomains only), each optionally with a port.
func bypass(noProxy, host, port string) bool {
	ip := net.ParseIP(host)
	for _, entry := range strings.FieldsFunc(strings.ToLower(noProxy), func(r rune) bool {
		return r == ',' || r == ' '
	}) {
		if entry == "*" {
			return true
		}
		if _, n, err := net.ParseCIDR(entry); err == nil {
			if ip != nil && n.Contains(ip) {
				return true
			}
			continue
		}
		name := entry
		if h, p, err := net.SplitHostPort(entry); err == nil {
			if p != port {
				continue
			}
			name = h
		}
		if e := net.ParseIP(strings.Trim(name, "[]")); e != nil {
			if ip != nil && e.Equal(ip) {
				return true
			}
			continue
		}
		name = strings.TrimPrefix(name, "*")
		if strings.HasPrefix(name, ".") {
			if strings.HasSuffix(host, name) {
				return true
			}
			continue
		}
		if host == name || strings.HasSuffix(host, "."+name) {
			return true
		}
	}
	return false
}
