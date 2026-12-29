// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/egress"
)

// ClientMetadata is the subset of RFC 7591 client metadata fields this
// server needs from a Client ID Metadata Document (CIMD), as defined by
// draft-ietf-oauth-client-id-metadata-document.
type ClientMetadata struct {
	ClientID                string   `json:"client_id"`
	RedirectURIs            []string `json:"redirect_uris,omitempty"`
	ClientName              string   `json:"client_name,omitempty"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
}

const (
	cimdMaxBodyBytes = 5 * 1024 // draft-ietf-oauth-client-id-metadata-document §2: "recommended maximum size to read is 5 kilobytes"
	cimdFetchTimeout = 5 * time.Second
	cimdDefaultTTL   = 10 * time.Minute
	cimdMinTTL       = 60 * time.Second
	cimdMaxTTL       = 24 * time.Hour

	cimdCacheLimit  = 256
	cimdFetchLimit  = 16
	cimdHostLimit   = 4
	cimdCallerLimit = 2
)

// ErrCIMDBusy says the fetch places are taken: nothing is known to be wrong
// with the client, so the request is worth trying again.
const ErrCIMDBusy err = "cimd: too many concurrent metadata fetches"

// CIMDResolver fetches and validates Client ID Metadata Documents so a
// client_id can itself be the client's registration, with no server-side
// persistence required (see draft-ietf-oauth-client-id-metadata-document).
type CIMDResolver interface {
	// IsClientIDURL reports whether clientID has the shape of a Client ID
	// Metadata Document URL (an https URL with a path, no userinfo/fragment).
	// It does not fetch anything.
	IsClientIDURL(clientID string) bool
	// Resolve fetches (or returns a cached, previously-validated copy of) the
	// client metadata document at the clientID URL. Callers MUST abort the
	// authorization request on error, per the draft's guidance.
	// caller is the peer address asking: resolving happens before sign-in,
	// so no one caller may hold more than a few of the fetch places.
	Resolve(ctx context.Context, clientID, caller string) (*ClientMetadata, error)
}

type cimdCacheEntry struct {
	metadata  *ClientMetadata
	expiresAt time.Time
	lastUsed  time.Time
}

type cimdFetch struct {
	host     string
	caller   string
	done     chan struct{}
	metadata *ClientMetadata
	err      error
}

type cimdResolver struct {
	client *http.Client

	mu      sync.Mutex
	cache   map[string]cimdCacheEntry
	pending map[string]*cimdFetch
}

// NewCIMDResolver returns a CIMDResolver that fetches documents over a
// transport hardened against SSRF: it resolves DNS itself and refuses to
// connect to loopback/private/link-local/unspecified addresses, and it never
// follows HTTP redirects (both required by the draft).
func NewCIMDResolver() CIMDResolver {
	d := &cimdDialer{
		lookup: net.DefaultResolver.LookupIP,
		dial:   (&net.Dialer{Timeout: cimdFetchTimeout}).DialContext,
		proxy:  http.ProxyFromEnvironment,
	}
	// Proxy stays unset: DialContext opens the tunnel itself, after the
	// address check, which net/http would run on the proxy's own address.
	// A stream of distinct hosts must not leave an idle socket for each.
	transport := &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true}

	return &cimdResolver{
		client: &http.Client{
			Transport: transport,
			Timeout:   cimdFetchTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// The draft requires the AS to treat a redirect as a fetch
				// failure, not follow it.
				return http.ErrUseLastResponse
			},
		},
		cache: make(map[string]cimdCacheEntry),
	}
}

// cimdDialer connects to a client metadata host only at an address it has
// checked, directly or through the proxy the environment names for it.
type cimdDialer struct {
	lookup   func(ctx context.Context, network, host string) ([]net.IP, error)
	dial     egress.DialFunc
	proxy    func(*http.Request) (*url.URL, error)
	proxyTLS *tls.Config
}

func (d *cimdDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := d.lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("cimd: %q did not resolve", host)
	}
	// Reject the host outright if ANY of its addresses is special-use,
	// rather than picking a routable one. A name that resolves to both
	// a public and an internal address is the shape of a rebinding
	// attack, and a legitimate client metadata host has no reason to.
	for _, ip := range ips {
		if isSpecialUseIP(ip) {
			return nil, fmt.Errorf("cimd: %q resolves to the special-use address %s", host, ip)
		}
	}
	// The fetch is https only, and NO_PROXY is matched against the name.
	p, err := d.proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: addr}})
	if err != nil {
		return nil, fmt.Errorf("cimd: %w", err)
	}
	if p == nil {
		// Dial the address that was actually validated, never the hostname:
		// re-resolving here would reopen the DNS-rebinding window between
		// the check above and the connection.
		return d.dial(ctx, network, net.JoinHostPort(ips[0].String(), port))
	}
	// Through a proxy, the operator's and trusted, CONNECT names the host:
	// proxies that allow destinations by domain refuse a bare address.
	return egress.Tunnel(ctx, d.dial, p, d.proxyTLS, network, addr)
}

// isSpecialUseIP reports whether ip is one the draft requires an
// authorization server to refuse to fetch from: egress.IsSpecialUseIP.
func isSpecialUseIP(ip net.IP) bool { return egress.IsSpecialUseIP(ip) }

func (r *cimdResolver) IsClientIDURL(clientID string) bool {
	_, err := parseClientIDURL(clientID)
	return err == nil
}

// parseClientIDURL validates clientID against the draft's §2 requirements
// for a Client Identifier URL.
func parseClientIDURL(clientID string) (*url.URL, error) {
	if !strings.HasPrefix(clientID, "https://") {
		return nil, fmt.Errorf("not an https URL")
	}
	u, err := url.Parse(clientID)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("scheme must be https")
	}
	if u.User != nil {
		return nil, fmt.Errorf("must not contain a userinfo component")
	}
	if u.Path == "" {
		return nil, fmt.Errorf("must contain a path component")
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("must not contain a fragment component")
	}
	for seg := range strings.SplitSeq(u.Path, "/") {
		if seg == "." || seg == ".." {
			return nil, fmt.Errorf("must not contain dot path segments")
		}
	}
	return u, nil
}

// callerKey counts an IPv6 caller by its /64, which is what one machine is
// commonly given.
func callerKey(caller string) string {
	if ip, err := netip.ParseAddr(caller); err == nil && ip.Is6() && !ip.Is4In6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return caller
}

func (r *cimdResolver) Resolve(ctx context.Context, clientID, caller string) (*ClientMetadata, error) {
	u, err := parseClientIDURL(clientID)
	if err != nil {
		return nil, fmt.Errorf("cimd: invalid client_id URL: %w", err)
	}

	r.mu.Lock()
	now := time.Now()
	if entry, ok := r.cache[clientID]; ok && now.Before(entry.expiresAt) {
		entry.lastUsed = now
		r.cache[entry.metadata.ClientID] = entry
		r.mu.Unlock()
		return entry.metadata, nil
	}
	delete(r.cache, clientID)
	if f := r.pending[clientID]; f != nil {
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-f.done:
			return f.metadata, f.err
		}
	}

	// Reject excess misses before allocating any per-URL or per-host state.
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	caller = callerKey(caller)
	onHost, byCaller := 0, 0
	for _, f := range r.pending {
		if f.host == host {
			onHost++
		}
		if f.caller == caller {
			byCaller++
		}
	}
	if len(r.pending) >= cimdFetchLimit || onHost >= cimdHostLimit || byCaller >= cimdCallerLimit {
		r.mu.Unlock()
		return nil, ErrCIMDBusy
	}
	if r.pending == nil {
		r.pending = make(map[string]*cimdFetch)
	}
	f := &cimdFetch{host: host, caller: caller, done: make(chan struct{})}
	r.pending[clientID] = f
	r.mu.Unlock()

	// Others may be waiting on this fetch, so the caller who began it going
	// away must not fail it. The client's timeout still bounds it.
	metadata, ttl, err := r.fetch(context.WithoutCancel(ctx), clientID)
	r.mu.Lock()
	delete(r.pending, clientID)
	if err == nil {
		r.store(metadata, ttl)
	}
	f.metadata, f.err = metadata, err
	close(f.done)
	r.mu.Unlock()
	return metadata, err
}

// Under mu, sweep expired documents before evicting a live one. Only a
// successful fetch pays for the bounded scan, since TTLs vary by document.
func (r *cimdResolver) store(metadata *ClientMetadata, ttl time.Duration) {
	now := time.Now()
	var oldest string
	for id, entry := range r.cache {
		if !now.Before(entry.expiresAt) {
			delete(r.cache, id)
		} else if oldest == "" || entry.lastUsed.Before(r.cache[oldest].lastUsed) {
			oldest = id
		}
	}
	if len(r.cache) >= cimdCacheLimit {
		delete(r.cache, oldest)
	}
	r.cache[metadata.ClientID] = cimdCacheEntry{metadata: metadata, expiresAt: now.Add(ttl), lastUsed: now}
}

func (r *cimdResolver) fetch(ctx context.Context, clientID string) (*ClientMetadata, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")

	// CodeQL: go/request-forgery ("Uncontrolled data used in network request").
	// Dismissed as "won't fix — risk is mitigated". Rationale, so the decision
	// is reviewable rather than folklore:
	//
	// 1. The finding is accurate. clientID is caller-supplied and does reach
	//    this request's URL. It cannot be otherwise: under
	//    draft-ietf-oauth-client-id-metadata-document the client_id *is* the
	//    URL the authorization server fetches. There is no variant of this
	//    feature where the URL is not attacker-influenced, so the taint path
	//    cannot be broken — only bounded.
	//
	// 2. What bounds it is this client's transport, not this call site, which
	//    is why dataflow analysis cannot see it. NewCIMDResolver's dialer
	//    resolves DNS itself and refuses the host outright if ANY resolved
	//    address is special-use (isSpecialUseIP + blockedIPNets, covering
	//    loopback, private, link-local, CGNAT, and the NAT64/6to4 ranges that
	//    smuggle an IPv4 address inside an IPv6 one). It then dials the address
	//    it validated rather than the hostname, leaving no window to
	//    re-resolve (through the operator's proxy, which is trusted, it
	//    names the host after the same check), and never follows redirects. parseClientIDURL has already
	//    constrained the URL to https with no userinfo, fragment or
	//    dot-segments, and the response is capped at 5KB.
	//
	// 3. Residual risk accepted: the server will still make an outbound GET to
	//    an arbitrary *public* host. That is the documented behaviour of the
	//    spec, is rate-bounded by the 5s timeout and the success cache, and is
	//    equivalent to any OIDC/webhook discovery fetch.
	//
	// Do not weaken NewCIMDResolver's transport without revisiting this
	// dismissal — the justification above is the only thing standing between
	// this call and a genuine SSRF primitive.
	//
	// The directive below records the same decision in the SARIF. Note it does
	// not by itself clear the code-scanning gate: GitHub does not act on SARIF
	// suppressions unless a workflow step consumes them, so the alert is also
	// dismissed in the Security tab.
	// codeql[go/request-forgery]
	resp, err := r.client.Do(req)
	if err != nil {
		// net/http detaches dials from request cancellation. Cancel abandoned
		// dials before releasing the slot, including on a client timeout.
		r.client.CloseIdleConnections()
		return nil, 0, fmt.Errorf("cimd: fetch failed: %w", err)
	}
	defer resp.Body.Close()

	// The draft requires exactly 200 OK; redirects (blocked above) and any
	// other status MUST be treated as an error.
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("cimd: unexpected status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, cimdMaxBodyBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("cimd: reading body: %w", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, 0, fmt.Errorf("cimd: invalid JSON: %w", err)
	}

	// These fields are explicitly forbidden by the draft: a CIMD client is
	// never a confidential client authenticated by a shared secret.
	if _, has := doc["client_secret"]; has {
		return nil, 0, fmt.Errorf("cimd: client_secret is not permitted in a client metadata document")
	}
	if _, has := doc["client_secret_expires_at"]; has {
		return nil, 0, fmt.Errorf("cimd: client_secret_expires_at is not permitted in a client metadata document")
	}

	docClientID, _ := doc["client_id"].(string)
	if docClientID != clientID {
		return nil, 0, fmt.Errorf("cimd: document client_id %q does not match fetch URL %q", docClientID, clientID)
	}

	clientName, err := ValidateDisplayName(doc["client_name"])
	if err != nil {
		return nil, 0, fmt.Errorf("cimd: client_name: %w", err)
	}

	metadata := &ClientMetadata{ClientID: docClientID, ClientName: clientName}
	if authMethod, ok := doc["token_endpoint_auth_method"].(string); ok {
		switch authMethod {
		case "client_secret_post", "client_secret_basic", "client_secret_jwt":
			return nil, 0, fmt.Errorf("cimd: token_endpoint_auth_method %q is not permitted in a client metadata document", authMethod)
		}
		metadata.TokenEndpointAuthMethod = authMethod
	}
	if rawURIs, ok := doc["redirect_uris"].([]any); ok {
		for _, item := range rawURIs {
			if s, ok := item.(string); ok && s != "" {
				metadata.RedirectURIs = append(metadata.RedirectURIs, s)
			}
		}
	}

	return metadata, cacheTTLFromResponse(resp), nil
}

// cacheTTLFromResponse honors the document's Cache-Control: max-age when
// present, clamped to a sane range, and otherwise falls back to a default.
func cacheTTLFromResponse(resp *http.Response) time.Duration {
	cc := resp.Header.Get("Cache-Control")
	for directive := range strings.SplitSeq(cc, ",") {
		directive = strings.TrimSpace(directive)
		after, ok := strings.CutPrefix(directive, "max-age=")
		if !ok {
			continue
		}
		seconds, err := strconv.Atoi(after)
		if err != nil {
			continue
		}
		ttl := time.Duration(seconds) * time.Second
		if ttl < cimdMinTTL {
			return cimdMinTTL
		}
		if ttl > cimdMaxTTL {
			return cimdMaxTTL
		}
		return ttl
	}
	return cimdDefaultTTL
}
