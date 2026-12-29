// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// cimdConnectProxy is a fake CONNECT proxy that records each target and
// pipes every tunnel to upstream, whatever the target.
func cimdConnectProxy(t *testing.T, upstream string) (*url.URL, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var targets []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				mu.Lock()
				targets = append(targets, req.Method+" "+req.Host)
				mu.Unlock()
				up, err := net.Dial("tcp", upstream)
				if err != nil {
					return
				}
				defer up.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
				go func() { _, _ = io.Copy(up, br) }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	seen := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), targets...)
	}
	return &url.URL{Scheme: "http", Host: ln.Addr().String()}, seen
}

// publicLookup answers every name with one public address.
func publicLookup(context.Context, string, string) ([]net.IP, error) {
	return []net.IP{net.ParseIP("8.8.8.8")}, nil
}

// A client metadata document fetched through the proxy: the tunnel goes to
// the client_id's host, which a domain-allowlisting proxy needs, once the
// resolver has checked its addresses, and TLS is checked against that host.
func TestCIMD_FetchesThroughTheProxyByName(t *testing.T) {
	const clientID = "https://example.com/client.json"
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"client_id":"`+clientID+`","client_name":"Proxied"}`)
	}))
	defer ts.Close()
	proxyURL, seen := cimdConnectProxy(t, ts.Listener.Addr().String())

	d := &cimdDialer{
		lookup: publicLookup,
		dial:   (&net.Dialer{}).DialContext,
		proxy: func(r *http.Request) (*url.URL, error) {
			if r.URL.Host != "example.com:443" {
				t.Errorf("proxy asked for %q, want the client_id's host", r.URL.Host)
			}
			return proxyURL, nil
		},
	}
	tr := ts.Client().Transport.(*http.Transport).Clone() // trusts the test certificate for example.com
	tr.DialContext = d.DialContext
	r := &cimdResolver{client: &http.Client{Transport: tr}, cache: map[string]cimdCacheEntry{}}

	md, err := r.Resolve(context.Background(), clientID, testCaller)
	if err != nil {
		t.Fatal(err)
	}
	if md.ClientName != "Proxied" {
		t.Fatalf("metadata = %+v", md)
	}
	if got := seen(); len(got) != 1 || got[0] != "CONNECT example.com:443" {
		t.Fatalf("proxy saw %v, want CONNECT to the client_id's host", got)
	}
}

func TestCIMDDial_GoesDirectWhenNoProxyApplies(t *testing.T) {
	var dialled string
	d := &cimdDialer{
		lookup: publicLookup,
		dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialled = addr
			return nil, errors.New("stop")
		},
		proxy: func(*http.Request) (*url.URL, error) { return nil, nil },
	}
	if _, err := d.DialContext(context.Background(), "tcp", "example.com:443"); err == nil || err.Error() != "stop" {
		t.Fatalf("err = %v", err)
	}
	if dialled != "8.8.8.8:443" {
		t.Fatalf("dialled %q, want the checked address", dialled)
	}
}

func TestCIMDDial_ChecksTheAddressBeforeAskingForAProxy(t *testing.T) {
	d := &cimdDialer{
		lookup: func(context.Context, string, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("10.0.0.1")}, nil
		},
		proxy: func(*http.Request) (*url.URL, error) {
			t.Fatal("asked for a proxy for a special-use address")
			return nil, nil
		},
	}
	if _, err := d.DialContext(context.Background(), "tcp", "internal.example:443"); err == nil || !strings.Contains(err.Error(), "special-use") {
		t.Fatalf("err = %v", err)
	}
}

func TestCIMDDial_ReportsAProxySettingItCannotUse(t *testing.T) {
	d := &cimdDialer{
		lookup: publicLookup,
		proxy:  func(*http.Request) (*url.URL, error) { return nil, errors.New("unusable proxy setting") },
	}
	if _, err := d.DialContext(context.Background(), "tcp", "example.com:443"); err == nil || err.Error() != "cimd: unusable proxy setting" {
		t.Fatalf("err = %v", err)
	}
}

func TestCIMDDial_NamesAnUnreachableProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	d := &cimdDialer{
		lookup: publicLookup,
		dial:   (&net.Dialer{}).DialContext,
		proxy: func(*http.Request) (*url.URL, error) {
			return url.Parse("http://u:secret@" + gone)
		},
	}
	_, err = d.DialContext(context.Background(), "tcp", "example.com:443")
	if err == nil || !strings.HasPrefix(err.Error(), "cannot reach proxy http://"+gone+": ") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestCIMDDial_RefusesANameWithNoAddress(t *testing.T) {
	d := &cimdDialer{lookup: func(context.Context, string, string) ([]net.IP, error) { return nil, nil }}
	if _, err := d.DialContext(context.Background(), "tcp", "example.com:443"); err == nil || err.Error() != `cimd: "example.com" did not resolve` {
		t.Fatalf("err = %v", err)
	}
}
