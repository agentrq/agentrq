// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

var errDown = errors.New("down")

func lookupOf(ips ...string) func(context.Context, string, string) ([]net.IP, error) {
	return func(context.Context, string, string) ([]net.IP, error) {
		out := make([]net.IP, len(ips))
		for i, s := range ips {
			out[i] = net.ParseIP(s)
		}
		return out, nil
	}
}

func TestTheGuardedDialerRefusesSpecialUseAddresses(t *testing.T) {
	ctx := context.Background()
	var dialed string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) { dialed = addr; return nil, errDown }
	noProxy := func(*http.Request) (*url.URL, error) { return nil, nil }

	d := &guardedDialer{lookup: lookupOf("93.184.216.34", "10.0.0.1"), dial: dial, proxy: noProxy}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "special-use") {
		t.Errorf("a private address: err = %v", err)
	}
	d.allowPrivate = true
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || dialed != "93.184.216.34:443" {
		t.Errorf("allowed: dialed %q, err = %v", dialed, err)
	}
	// Loopback never is, nor the unspecified address that reaches it.
	for _, ip := range []string{"127.0.0.1", "::1", "0.0.0.0"} {
		dialed = ""
		d.lookup = lookupOf("93.184.216.34", ip)
		if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "loopback") || dialed != "" {
			t.Errorf("%s, private allowed: dialed %q, err = %v", ip, dialed, err)
		}
	}
	d = &guardedDialer{lookup: lookupOf(), dial: dial, proxy: noProxy}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "did not resolve") {
		t.Errorf("no address: err = %v", err)
	}
	d.lookup = func(context.Context, string, string) ([]net.IP, error) { return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) {
		t.Errorf("lookup: err = %v", err)
	}
	if _, err := d.DialContext(ctx, "tcp", "no-port"); err == nil {
		t.Error("an address without a port was dialed")
	}
	// Through a proxy chosen by the request's scheme.
	var scheme string
	d = &guardedDialer{lookup: lookupOf("93.184.216.34"), dial: dial, proxyTLS: &tls.Config{},
		proxy: func(r *http.Request) (*url.URL, error) {
			scheme = r.URL.Scheme
			return url.Parse("http://proxy.local:3128")
		}}
	if _, err := d.DialContext(context.WithValue(ctx, schemeKey{}, "http"), "tcp", "x.io:80"); err == nil || scheme != "http" || dialed != "proxy.local:3128" {
		t.Errorf("proxied: scheme %q, dialed %q, err = %v", scheme, dialed, err)
	}
	d.proxy = func(r *http.Request) (*url.URL, error) { scheme = r.URL.Scheme; return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || scheme != "https" {
		t.Errorf("proxy error: scheme %q, err = %v", scheme, err)
	}
}

func TestTheGuardedClientRefusesLoopbackEvenWithPrivateNetworksAllowed(t *testing.T) {
	rcv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://elsewhere.invalid/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(rcv.Close)
	for _, allowPrivate := range []bool{false, true} {
		_, err := GuardedClient(time.Second, allowPrivate).Post(rcv.URL, "application/json", nil)
		if err == nil || !strings.Contains(err.Error(), "loopback address 127.0.0.1") {
			t.Errorf("allowPrivate %v: err = %v", allowPrivate, err)
		}
	}
	// A private address, allowed: reached through the scheme's proxy choice,
	// and a redirect is answered, not followed. The receiver stands in for
	// 10.0.0.7.
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(rcv.URL, "http://"))
	var scheme string
	d := &guardedDialer{
		lookup: lookupOf("10.0.0.7"),
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "10.0.0.7:"+port {
				return nil, fmt.Errorf("dialed %s", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
		},
		proxy:        func(r *http.Request) (*url.URL, error) { scheme = r.URL.Scheme; return nil, nil },
		allowPrivate: true,
	}
	res, err := guardedClient(d, time.Second).Post("http://hooks.example:"+port+"/in", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusFound || scheme != "http" {
		t.Fatalf("private, allowed: scheme %q, err = %v", scheme, err)
	}
	res.Body.Close()
}

func TestIsLoopback(t *testing.T) {
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "127.8.9.10": true, "::1": true, "0.0.0.0": true, "::": true, "::ffff:127.0.0.1": true,
		"10.0.0.1": false, "93.184.216.34": false,
	} {
		if got := IsLoopback(net.ParseIP(ip)); got != want {
			t.Errorf("IsLoopback(%s) = %v, want %v", ip, got, want)
		}
	}
}
