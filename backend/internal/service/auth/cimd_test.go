// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const (
	testCaller   = "192.0.2.200"
	testClientID = "https://example.com/client"
)

// Keep the public host and TLS verification. Only the connection goes to the test listener.
func newTestResolver(ts *httptest.Server) *cimdResolver {
	r := NewCIMDResolver().(*cimdResolver)
	tr := ts.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, ts.Listener.Addr().String())
	}
	r.client.Transport = tr
	return r
}

func TestIsClientIDURL(t *testing.T) {
	tests := []struct {
		name     string
		clientID string
		want     bool
	}{
		{"valid https URL with path", "https://client.example.com/app", true},
		{"valid with port", "https://client.example.com:8443/app", true},
		{"http scheme rejected", "http://client.example.com/app", false},
		{"custom scheme rejected", "cursor://callback", false},
		{"opaque DCR client id rejected", "dynamic-abc123", false},
		{"no path rejected", "https://client.example.com", false},
		{"userinfo rejected", "https://user:pass@client.example.com/app", false},
		{"fragment rejected", "https://client.example.com/app#frag", false},
		{"single-dot path segment rejected", "https://client.example.com/./app", false},
		{"double-dot path segment rejected", "https://client.example.com/../app", false},
		{"empty rejected", "", false},
	}

	r := &cimdResolver{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := r.IsClientIDURL(tt.clientID); got != tt.want {
				t.Errorf("IsClientIDURL(%q) = %v, want %v", tt.clientID, got, tt.want)
			}
		})
	}
}

// isSpecialUseIP is what keeps an attacker from pointing a client_id at
// internal infrastructure (SSRF), so its ranges are worth pinning down.
func TestIsSpecialUseIP(t *testing.T) {
	tests := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},       // loopback
		{"::1", true},             // loopback v6
		{"10.0.0.1", true},        // private
		{"192.168.1.1", true},     // private
		{"172.16.0.1", true},      // private
		{"169.254.169.254", true}, // link-local (cloud metadata endpoint)
		{"0.0.0.0", true},         // unspecified
		{"224.0.0.1", true},       // multicast
		{"255.255.255.255", true}, // broadcast
		{"fd00::1", true},         // IPv6 unique-local
		{"fe80::1", true},         // IPv6 link-local

		// An IPv4-mapped v6 literal must be rejected for the same reason its
		// bare v4 form is, or it becomes a trivial bypass.
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},

		// NAT64 and 6to4 wrap an arbitrary IPv4 address inside a v6 one.
		{"64:ff9b::7f00:1", true},    // -> 127.0.0.1
		{"64:ff9b::a9fe:a9fe", true}, // -> 169.254.169.254

		{"100.64.0.1", true}, // RFC 6598 shared address space
		{"198.18.0.1", true}, // benchmarking
		{"240.0.0.1", true},  // reserved for future use
		{"192.0.0.1", true},  // IETF protocol assignments

		{"93.184.216.34", false},
		{"8.8.8.8", false},
		{"2606:4700:4700::1111", false}, // public v6 resolver
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			if got := isSpecialUseIP(net.ParseIP(tt.ip)); got != tt.want {
				t.Errorf("isSpecialUseIP(%s) = %v, want %v", tt.ip, got, tt.want)
			}
		})
	}
}

// The production resolver must refuse to connect to internal targets even
// though the client_id URL is entirely attacker-supplied. This exercises the
// real NewCIMDResolver transport, not the loopback-permitting test one.
func TestNewCIMDResolver_RefusesInternalTargets(t *testing.T) {
	// A real local listener, so a failure here means the guard let it through
	// rather than the address simply being unreachable.
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"client_id":"pwned"}`))
	}))
	defer ts.Close()

	resolver := NewCIMDResolver()
	// The requests below are refused by their literal host before any dial, so
	// the dialer a name would reach is asked directly.
	dial := resolver.(*cimdResolver).client.Transport.(*http.Transport).DialContext
	if conn, err := dial(t.Context(), "tcp", ts.Listener.Addr().String()); err == nil {
		conn.Close()
		t.Error("the transport connected to loopback")
	} else if !strings.Contains(err.Error(), "special-use address") {
		t.Errorf("dial refused for another reason: %v", err)
	}
	for _, clientID := range []string{
		ts.URL + "/client",                  // 127.0.0.1:port — a live server
		"https://127.0.0.1/client",          // loopback
		"https://[::1]/client",              // loopback v6
		"https://169.254.169.254/latest",    // cloud metadata
		"https://10.0.0.1/client",           // private
		"https://[::ffff:127.0.0.1]/client", // v4-mapped bypass attempt
	} {
		t.Run(clientID, func(t *testing.T) {
			if _, err := resolver.Resolve(context.Background(), clientID, testCaller); err == nil {
				t.Errorf("expected %q to be refused, but the fetch succeeded", clientID)
			}
		})
	}
}

func TestResolve_RefusesNonPublicHostsBeforeTransport(t *testing.T) {
	tr := &metadataTransport{}
	r := NewCIMDResolver().(*cimdResolver)
	r.client.Transport = tr
	for _, host := range []string{
		"", ":443", "localhost", "printer", "service.internal.",
		"127.0.0.1", "[::ffff:127.0.0.1]", "169.254.169.254", "10.1.2.3:8443",
	} {
		id := "https://" + host + "/client"
		if !r.IsClientIDURL(id) {
			t.Errorf("%q would bypass metadata validation", id)
		}
		if _, err := r.Resolve(t.Context(), id, testCaller); err == nil {
			t.Errorf("accepted host %q", host)
		}
	}
	if tr.calls.Load() != 0 {
		t.Fatal("sent a request for a non-public host")
	}
}

// Without the limit this host takes seconds of CPU to encode, before sign-in
// and outside every fetch limit.
func TestResolve_RefusesAnOverlongHostBeforeEncodingIt(t *testing.T) {
	tr := &metadataTransport{}
	r := NewCIMDResolver().(*cimdResolver)
	r.client.Transport = tr
	var long strings.Builder
	for c := range rune(20000) {
		long.WriteRune('\u4e00' + c)
	}
	for _, host := range []string{long.String() + ".com", strings.Repeat("a.", 126) + "com"} {
		if _, err := r.Resolve(t.Context(), "https://"+host+"/client", testCaller); err == nil || !strings.Contains(err.Error(), "too long a host") {
			t.Errorf("a host of %d bytes: err = %v", len(host), err)
		}
	}
	if tr.calls.Load() != 0 {
		t.Fatal("sent a request for an overlong host")
	}
	longest := strings.Repeat("a.", 125) + "com."
	if _, err := r.Resolve(t.Context(), "https://"+longest+"/client", testCaller); err != nil {
		t.Errorf("the longest DNS name (%d characters) was refused: %v", len(longest), err)
	}
}

func TestResolve_PublicIPLiteral(t *testing.T) {
	r := NewCIMDResolver().(*cimdResolver)
	r.client.Transport = &metadataTransport{}
	for _, id := range []string{"https://8.8.8.8/client", "https://[2606:4700:4700::1111]/client"} {
		if _, err := r.Resolve(t.Context(), id, testCaller); err != nil {
			t.Errorf("public IP %q refused: %v", id, err)
		}
	}
}

func TestResolve_InternationalNameReachesTheDialerAsPunycode(t *testing.T) {
	var looked string
	r := NewCIMDResolver().(*cimdResolver)
	d := &cimdDialer{lookup: func(_ context.Context, _, host string) ([]net.IP, error) {
		looked = host
		return []net.IP{net.ParseIP("10.0.0.1")}, nil
	}}
	r.client.Transport.(*http.Transport).DialContext = d.DialContext
	_, err := r.Resolve(t.Context(), "https://пример.рф/client", testCaller)
	if looked != "xn--e1afmkfd.xn--p1ai" {
		t.Fatalf("looked up %q, err %v", looked, err)
	}
}

func TestResolve_EmptyPortIsNotSent(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" {
			t.Errorf("got host %q", r.Host)
		}
		fmt.Fprintf(w, `{"client_id":"https://example.com:/client"}`)
	}))
	defer ts.Close()

	if _, err := newTestResolver(ts).Resolve(t.Context(), "https://example.com:/client", testCaller); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
}

func TestResolve_ValidDocument(t *testing.T) {
	const id = "https://example.com:8443/apps%2Fclient?tag=a%2Bb"

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com:8443" || r.RequestURI != "/apps%2Fclient?tag=a%2Bb" {
			t.Errorf("got host %q, request URI %q", r.Host, r.RequestURI)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"client_id": "` + id + `",
			"client_name": "Test Client",
			"redirect_uris": ["https://client.example.com/callback", "cursor://callback"],
			"token_endpoint_auth_method": "none"
		}`))
	}))
	defer ts.Close()

	metadata, err := newTestResolver(ts).Resolve(context.Background(), id, testCaller)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if metadata.ClientID != id {
		t.Errorf("ClientID = %q, want %q", metadata.ClientID, id)
	}
	if len(metadata.RedirectURIs) != 2 {
		t.Fatalf("expected 2 redirect_uris, got %v", metadata.RedirectURIs)
	}
	// A custom-scheme redirect is legitimate here precisely because the
	// client published it in its own metadata document.
	if metadata.RedirectURIs[1] != "cursor://callback" {
		t.Errorf("unexpected redirect_uris: %v", metadata.RedirectURIs)
	}
	if metadata.TokenEndpointAuthMethod != "none" {
		t.Errorf("TokenEndpointAuthMethod = %q, want none", metadata.TokenEndpointAuthMethod)
	}
	if metadata.ClientName != "Test Client" {
		t.Errorf("ClientName = %q, want Test Client", metadata.ClientName)
	}
}

// The consent page shows a metadata document's client_name, so the document
// is held to the same rule as a registration.
func TestResolve_UnsafeClientNameRejected(t *testing.T) {
	for name, clientName := range map[string]string{
		"a right-to-left override": `"moc.elgoog\u202e"`,
		"a newline":                `"Claude Code\nAllowed by your administrator"`,
		"a number":                 `42`,
	} {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"client_id": %q, "client_name": %s}`, testClientID, clientName)
			}))
			defer ts.Close()

			if metadata, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller); err == nil {
				t.Errorf("a document whose client_name has %s resolved as %+v, want it refused", name, metadata)
			}
		})
	}
}

// The draft requires the document's client_id to match the URL it was
// fetched from; without this a client could host a document claiming to be
// someone else.
func TestResolve_ClientIDMismatchRejected(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"client_id": "https://someone-else.example.com/client"}`))
	}))
	defer ts.Close()

	_, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller)
	if err == nil {
		t.Fatal("expected a client_id mismatch to be rejected")
	}
}

func TestResolve_ForbiddenFieldsRejected(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"client_secret", `{"client_id": "%s", "client_secret": "shhh"}`},
		{"client_secret_expires_at", `{"client_id": "%s", "client_secret_expires_at": 0}`},
		{"client_secret_basic auth", `{"client_id": "%s", "token_endpoint_auth_method": "client_secret_basic"}`},
		{"client_secret_post auth", `{"client_id": "%s", "token_endpoint_auth_method": "client_secret_post"}`},
		{"client_secret_jwt auth", `{"client_id": "%s", "token_endpoint_auth_method": "client_secret_jwt"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, tt.body, testClientID)
			}))
			defer ts.Close()

			if _, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller); err == nil {
				t.Errorf("expected %s to be rejected", tt.name)
			}
		})
	}
}

func TestResolve_NonOKStatusRejected(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	if _, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller); err == nil {
		t.Fatal("expected a non-200 response to be rejected")
	}
}

// The draft forbids following redirects when fetching the document.
func TestResolve_RedirectNotFollowed(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/client" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		w.Write([]byte(`{"client_id": "` + testClientID + `"}`))
	}))
	defer ts.Close()

	if _, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller); err == nil {
		t.Fatal("expected a redirect to be treated as a fetch failure")
	}
}

func TestResolve_InvalidJSONRejected(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`not json at all`))
	}))
	defer ts.Close()

	if _, err := newTestResolver(ts).Resolve(context.Background(), testClientID, testCaller); err == nil {
		t.Fatal("expected a malformed document to be rejected")
	}
}

func TestResolve_NonURLClientIDRejectedWithoutFetch(t *testing.T) {
	fetched := false
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched = true
	}))
	defer ts.Close()

	if _, err := newTestResolver(ts).Resolve(context.Background(), "dynamic-abc123", testCaller); err == nil {
		t.Fatal("expected a non-URL client_id to be rejected")
	}
	if fetched {
		t.Error("a non-URL client_id must not trigger an outbound fetch")
	}
}

func TestResolve_CachesSuccessfulFetch(t *testing.T) {
	fetches := 0
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		w.Write([]byte(`{"client_id": "` + testClientID + `"}`))
	}))
	defer ts.Close()

	r := newTestResolver(ts)
	for range 3 {
		if _, err := r.Resolve(context.Background(), testClientID, testCaller); err != nil {
			t.Fatalf("Resolve: %v", err)
		}
	}
	if fetches != 1 {
		t.Errorf("expected the document to be fetched once and cached, got %d fetches", fetches)
	}
}

// Errors must never be cached, so a client that fixes its document isn't
// locked out for the cache lifetime.
func TestResolve_DoesNotCacheErrors(t *testing.T) {
	fetches := 0
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		if fetches == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"client_id": "` + testClientID + `"}`))
	}))
	defer ts.Close()

	r := newTestResolver(ts)
	if _, err := r.Resolve(context.Background(), testClientID, testCaller); err == nil {
		t.Fatal("expected the first fetch to fail")
	}
	if _, err := r.Resolve(context.Background(), testClientID, testCaller); err != nil {
		t.Fatalf("expected a retry after an error to re-fetch and succeed, got %v", err)
	}
}

type metadataTransport struct {
	calls atomic.Int32
	gate  chan struct{}
}

func (m *metadataTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	m.calls.Add(1)
	if m.gate != nil {
		<-m.gate
	}
	body := fmt.Sprintf(`{"client_id":%q}`, req.URL.String())
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestResolveEvictsLeastRecentlyUsedAndSweepsExpired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewCIMDResolver().(*cimdResolver)
		r.client.Transport = &metadataTransport{}
		resolve := func(i int) *ClientMetadata {
			t.Helper()
			time.Sleep(time.Millisecond)
			doc, err := r.Resolve(t.Context(), fmt.Sprintf("https://client.example/%d", i), testCaller)
			if err != nil {
				t.Fatal(err)
			}
			return doc
		}
		first, second := resolve(0), resolve(1)
		for i := 2; i < cimdCacheLimit; i++ {
			resolve(i)
		}
		if resolve(0) != first {
			t.Fatal("first entry evicted before capacity")
		}
		resolve(cimdCacheLimit)
		if len(r.cache) != cimdCacheLimit || r.cache[second.ClientID].metadata != nil || resolve(0) != first {
			t.Fatal("expected only the least recently used entry to be evicted")
		}
		time.Sleep(cimdDefaultTTL)
		if resolve(0) == first || len(r.cache) != 1 {
			t.Fatal("cache hit extended the TTL or expired documents were retained")
		}
	})
}

func TestResolveBoundsConcurrentFetches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewCIMDResolver().(*cimdResolver)
		tr := &metadataTransport{}
		r.client.Transport = tr
		const cached = "https://client.example/cached"
		doc, err := r.Resolve(t.Context(), cached, testCaller)
		if err != nil {
			t.Fatal(err)
		}

		tr.gate = make(chan struct{})
		results := make(chan error, cimdFetchLimit+1)
		// Each lookup comes from its own address unless it shares a fetch.
		callers := 0
		next := func() string {
			callers++
			return fmt.Sprintf("192.0.2.%d", callers)
		}
		start := func(id string) {
			caller := next()
			go func() {
				got, err := r.Resolve(t.Context(), id, caller)
				if err == nil && got.ClientID != id {
					t.Errorf("wrong document for %s", id)
				}
				results <- err
			}()
		}
		busy := func(id string) {
			t.Helper()
			if _, err := r.Resolve(t.Context(), id, next()); err != ErrCIMDBusy {
				t.Errorf("resolve %s = %v, want busy", id, err)
			}
		}
		for i := range cimdHostLimit {
			start(fmt.Sprintf("https://client.example/%d", i))
		}
		synctest.Wait()
		busy("https://CLIENT.example.:443/extra")
		for i := cimdHostLimit; i < cimdFetchLimit; i++ {
			start(fmt.Sprintf("https://host%d.example/client", i))
		}
		synctest.Wait()
		busy("https://other.example/client")
		if hit, err := r.Resolve(t.Context(), cached, testCaller); err != nil || hit != doc {
			t.Errorf("cached document unavailable at capacity: %v", err)
		}

		const duplicate = "https://client.example/0"
		start(duplicate)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := r.Resolve(ctx, duplicate, testCaller); err != context.Canceled {
			t.Errorf("canceled waiter got %v", err)
		}
		close(tr.gate)
		for range cimdFetchLimit + 1 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		if tr.calls.Load() != cimdFetchLimit+1 || len(r.pending) != 0 {
			t.Errorf("fetches = %d including warmup, pending = %d", tr.calls.Load(), len(r.pending))
		}
	})
}

func TestResolveTimeoutStopsTheDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewCIMDResolver().(*cimdResolver)
		tr := r.client.Transport.(*http.Transport)
		if !tr.DisableKeepAlives {
			t.Fatal("metadata connections must not accumulate for distinct hosts")
		}
		stopped := make(chan struct{})
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		}
		if _, err := r.Resolve(t.Context(), "https://client.example/slow", testCaller); err == nil {
			t.Fatal("expected a timeout")
		}
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("dial outlived the timed out request")
		}
	})
}

// Resolving happens before sign-in, so one address must not be able to take
// the places everybody else's clients are looked up in.
func TestResolveOneCallerCannotTakeEveryPlace(t *testing.T) {
	for name, c := range map[string]struct{ first, again, other string }{
		"an IPv4 address": {"198.51.100.7", "198.51.100.7", "198.51.100.8"},
		"an IPv6 /64":     {"2001:db8:1:2::1", "2001:db8:1:2:ffff::9", "2001:db8:1:3::1"},
		"a mapped IPv4":   {"::ffff:198.51.100.7", "::ffff:198.51.100.7", "::ffff:198.51.100.8"},
		"no address":      {"pipe", "pipe", "other"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := NewCIMDResolver().(*cimdResolver)
				gate := make(chan struct{})
				r.client.Transport = &metadataTransport{gate: gate}
				done := make(chan error)
				start := func(host int, caller string) {
					go func() {
						_, err := r.Resolve(t.Context(), fmt.Sprintf("https://host%d.example/c", host), caller)
						done <- err
					}()
					synctest.Wait()
				}
				for i := range cimdCallerLimit {
					start(i, c.first)
				}
				if _, err := r.Resolve(t.Context(), "https://more.example/c", c.again); err != ErrCIMDBusy {
					t.Errorf("one caller over its share = %v, want busy", err)
				}
				start(cimdCallerLimit, c.other)
				if len(r.pending) != cimdCallerLimit+1 {
					t.Errorf("another caller got no place: %d pending", len(r.pending))
				}
				close(gate)
				for range cimdCallerLimit + 1 {
					if err := <-done; err != nil {
						t.Error(err)
					}
				}
			})
		})
	}
}

// Lookups of one client share a fetch, so the caller who began it leaving
// must not fail the others.
func TestResolveOutlivesTheCallerWhoBeganIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "https://client.example/shared"
		r := NewCIMDResolver().(*cimdResolver)
		gate := make(chan struct{})
		r.client.Transport = &ctxTransport{gate: gate}
		ctx, leave := context.WithCancel(t.Context())
		first, second := make(chan error), make(chan error)
		go func() {
			_, err := r.Resolve(ctx, id, "198.51.100.1")
			first <- err
		}()
		synctest.Wait()
		go func() {
			_, err := r.Resolve(t.Context(), id, "198.51.100.2")
			second <- err
		}()
		synctest.Wait()
		leave()
		synctest.Wait()
		close(gate)
		if err := <-second; err != nil {
			t.Errorf("the caller still waiting got %v", err)
		}
		<-first
	})
}

// ctxTransport fails a request whose context ends, as the network one does.
type ctxTransport struct{ gate chan struct{} }

func (c *ctxTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-c.gate:
	}
	return (&metadataTransport{}).RoundTrip(req)
}
