// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCA is an ACME server that checks HTTP-01 for real: it asks for the
// token at httpAddr, with the domain as the host, and signs what passes.
type fakeCA struct {
	*httptest.Server
	httpAddr string
	validFor time.Duration
	// refuse answers a path starting with one of these with an error.
	refuse []string
	// challengeType is http-01 unless a test offers something else.
	challengeType string
	// authzStatus is what an authorization starts as.
	authzStatus string

	mu       sync.Mutex
	key      *ecdsa.PrivateKey
	root     *x509.Certificate
	authz    map[string]string // status by domain
	contacts []string
	orders   int
	leaf     []byte
	seen     []string
}

func newFakeCA(t *testing.T) *fakeCA {
	t.Helper()
	ca := &fakeCA{validFor: 90 * 24 * time.Hour, challengeType: "http-01", authzStatus: "pending", authz: map[string]string{}}
	ca.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour * 24 * 365),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &ca.key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	ca.root, _ = x509.ParseCertificate(der)
	ca.Server = httptest.NewServer(http.HandlerFunc(ca.serve))
	t.Cleanup(ca.Close)
	old := acmeDirectoryURL
	acmeDirectoryURL = ca.URL + "/directory"
	t.Cleanup(func() { acmeDirectoryURL = old })
	return ca
}

func (ca *fakeCA) serve(w http.ResponseWriter, r *http.Request) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	w.Header().Set("Replay-Nonce", rand.Text())
	for _, p := range ca.refuse {
		if strings.HasPrefix(r.URL.Path, p) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"type":"urn:ietf:params:acme:error:unauthorized","detail":"refused by the test"}`)
			return
		}
	}
	var jws struct{ Payload string }
	json.NewDecoder(r.Body).Decode(&jws)
	payload, _ := base64.RawURLEncoding.DecodeString(jws.Payload)

	kind, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch kind {
	case "directory":
		reply(w, http.StatusOK, map[string]any{"newNonce": ca.URL + "/nonce", "newAccount": ca.URL + "/account", "newOrder": ca.URL + "/new-order"})
	case "account":
		var req struct{ Contact []string }
		json.Unmarshal(payload, &req)
		ca.contacts = append(ca.contacts, req.Contact...)
		w.Header().Set("Location", ca.URL+"/account/1")
		reply(w, http.StatusCreated, map[string]any{"status": "valid"})
	case "new-order":
		var req struct{ Identifiers []struct{ Value string } }
		json.Unmarshal(payload, &req)
		ca.orders++
		ca.authz = map[string]string{}
		for _, id := range req.Identifiers {
			ca.authz[id.Value] = ca.authzStatus
		}
		w.Header().Set("Location", ca.URL+"/order")
		reply(w, http.StatusCreated, ca.order())
	case "order":
		reply(w, http.StatusOK, ca.order())
	case "authz":
		reply(w, http.StatusOK, map[string]any{
			"status": ca.authz[name], "identifier": map[string]string{"type": "dns", "value": name},
			"challenges": []any{ca.challenge(name)},
		})
	case "challenge":
		ca.authz[name] = ca.validate(name)
		reply(w, http.StatusOK, ca.challenge(name))
	case "finalize":
		var req struct{ CSR string }
		json.Unmarshal(payload, &req)
		der, _ := base64.RawURLEncoding.DecodeString(req.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ca.leaf, _ = x509.CreateCertificate(rand.Reader, &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: csr.DNSNames,
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(ca.validFor),
		}, ca.root, csr.PublicKey, ca.key)
		// Like Pebble: still processing, and no Location header.
		reply(w, http.StatusOK, map[string]any{"status": "processing", "finalize": ca.URL + "/finalize"})
	case "certificate":
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.leaf})
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.root.Raw})
	}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func (ca *fakeCA) order() map[string]any {
	status, urls := "ready", []string{}
	for domain, s := range ca.authz {
		urls = append(urls, ca.URL+"/authz/"+domain)
		if s != "valid" {
			status = s
		}
	}
	o := map[string]any{"authorizations": urls, "finalize": ca.URL + "/finalize"}
	if ca.leaf != nil && status == "ready" {
		status, o["certificate"] = "valid", ca.URL+"/certificate"
	}
	o["status"] = status
	return o
}

func (ca *fakeCA) challenge(domain string) map[string]any {
	return map[string]any{"type": ca.challengeType, "url": ca.URL + "/challenge/" + domain, "token": "token-" + strings.ReplaceAll(domain, ".", "_"), "status": ca.authz[domain]}
}

// validate fetches the token the way a CA does.
func (ca *fakeCA) validate(domain string) string {
	token := ca.challenge(domain)["token"].(string)
	req, _ := http.NewRequest(http.MethodGet, "http://"+ca.httpAddr+challengePath+token, nil)
	req.Host = domain
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "invalid"
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), token+".") {
		return "invalid"
	}
	ca.seen = append(ca.seen, domain)
	return "valid"
}

// port80 is another instance's port-80 server, sharing only the bucket.
func port80(t *testing.T, store CertStore) string {
	t.Helper()
	svc, err := New(Params{Config: Config{Config: onDomain("example.com"), SSLEnabled: true}, CertStore: store})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(svc.(*service).serveHTTPPort))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// Run obtains a certificate by HTTP-01 on its own port 80, then renews it
// once it is due.
func TestRunIssuesAndRenewsByHTTP01(t *testing.T) {
	ca := newFakeCA(t)
	ca.validFor = 10 * 24 * time.Hour // due for renewal at once
	httpPort, tlsPort := freePort(t), freePort(t)
	ca.httpAddr = fmt.Sprintf("127.0.0.1:%d", httpPort)
	dir := t.TempDir()
	svc, err := New(Params{
		Config: Config{Config: onDomain("Example.com"), SSLEnabled: true, Port: httpPort, SSLPort: tlsPort, SSLCacheDir: dir},
		Router: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*service)
	done := make(chan error, 1)
	go func() { done <- s.Run() }()

	serial := func(host string) *big.Int {
		var got *big.Int
		retryUntil(t, "verified TLS for "+host, func() error {
			roots := x509.NewCertPool()
			roots.AddCert(ca.root)
			conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tlsPort), &tls.Config{ServerName: host, RootCAs: roots})
			if err != nil {
				return err
			}
			got = conn.ConnectionState().PeerCertificates[0].SerialNumber
			return conn.Close()
		})
		return got
	}
	first := serial("app.example.com")
	if second := serial("mcp.example.com"); second.Cmp(first) != 0 {
		t.Error("the two hosts are served different certificates")
	}
	if len(ca.contacts) != 1 || ca.contacts[0] != "mailto:admin@example.com" {
		t.Errorf("account contacts = %v", ca.contacts)
	}

	ca.validFor = 90 * 24 * time.Hour
	s.refreshCertificate(context.Background(), dir+"/"+certFileName, dir+"/"+keyFileName, certDomains(s.deployment()))
	if serial("app.example.com").Cmp(first) == 0 {
		t.Error("the certificate was not renewed")
	}
	if ca.orders != 2 || len(ca.contacts) != 1 {
		t.Errorf("%d orders from %d accounts, want 2 from 1", ca.orders, len(ca.contacts))
	}
	if len(s.challenges.answers) != 0 {
		t.Errorf("answered challenges were kept: %v", s.challenges.answers)
	}
	shutdown(t, s, done)
}

// The CA reaches another instance than the one that asked: the bucket is how
// that one knows the answer.
func TestHTTP01ChallengesGoThroughTheBucket(t *testing.T) {
	ca := newFakeCA(t)
	store := newFakeCertStore()
	ca.httpAddr = port80(t, store)
	s := newCertService(store, nil)
	certPath, keyPath := certPaths(t)

	s.refreshCertificate(context.Background(), certPath, keyPath, testDomains)

	if servedNames(t, s) == nil || len(ca.seen) != len(testDomains) {
		t.Fatalf("not issued; the CA validated %v", ca.seen)
	}
	for k := range store.objects {
		if strings.Contains(k, challengeFolder) {
			t.Errorf("%s was left in the bucket", k)
		}
	}
	if want := "certs/example.com/acme-challenge/token-app_example_com text/plain"; !slices.Contains(store.puts, want) {
		t.Errorf("uploads %q, want %q among them", store.puts, want)
	}
}

// A region's certificate covers its own hosts, and the home region's the
// domain's too, each proven over port 80.
func TestHTTP01ProvesEveryRegionHost(t *testing.T) {
	for _, tt := range []struct {
		home bool
		want []string
	}{
		{false, []string{"eu.app.example.com", "eu.mcp.example.com"}},
		{true, []string{"app.example.com", "eu.app.example.com", "eu.mcp.example.com", "mcp.example.com"}},
	} {
		ca := newFakeCA(t)
		cfg := onDomain("example.com")
		cfg.Region, cfg.Home = "eu", tt.home
		svc, err := New(Params{Config: Config{Config: cfg, SSLEnabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		s := svc.(*service)
		srv := httptest.NewServer(http.HandlerFunc(s.serveHTTPPort))
		defer srv.Close()
		ca.httpAddr = srv.Listener.Addr().String()
		certPath, keyPath := certPaths(t)
		s.refreshCertificate(context.Background(), certPath, keyPath, certDomains(s.deployment()))

		got := slices.Clone(servedNames(t, s))
		slices.Sort(got)
		slices.Sort(ca.seen)
		if !slices.Equal(got, tt.want) || !slices.Equal(ca.seen, tt.want) {
			t.Errorf("home=%v: certificate for %v, proven %v, want %v", tt.home, got, ca.seen, tt.want)
		}
	}
}

// A bucket that fails leaves this instance answering on its own.
func TestHTTP01SurvivesABucketThatFails(t *testing.T) {
	ca := newFakeCA(t)
	store := newFakeCertStore()
	for _, d := range testDomains {
		k := "certs/example.com/acme-challenge/token-" + strings.ReplaceAll(d, ".", "_")
		store.putErr[k], store.deleteErr[k] = errors.New("no write"), errors.New("no delete")
	}
	s := newCertService(store, nil)
	srv := httptest.NewServer(http.HandlerFunc(s.serveHTTPPort))
	defer srv.Close()
	ca.httpAddr = srv.Listener.Addr().String()

	if _, err := s.obtainCertificate(context.Background(), testDomains); err != nil {
		t.Fatal(err)
	}
}

// ctxStore is a bucket that, like a real one, refuses an ended context.
type ctxStore struct{ *fakeCertStore }

func (c ctxStore) Delete(ctx context.Context, namespace, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.fakeCertStore.Delete(ctx, namespace, key)
}

// An attempt that ran out of time still takes its answer out of the bucket.
func TestChallengeIsRemovedAfterTheContextEnds(t *testing.T) {
	store := newFakeCertStore()
	s := newCertService(ctxStore{store}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	s.challenges.put(ctx, "mine", "mine.key")
	cancel()
	s.challenges.remove(ctx, "mine")
	if len(store.objects) != 0 {
		t.Errorf("left in the bucket: %d objects", len(store.objects))
	}
}

// A domain the CA still holds as proven is not proven again.
func TestObtainSkipsAValidAuthorization(t *testing.T) {
	ca := newFakeCA(t)
	ca.authzStatus = "valid"
	s := newCertService(nil, nil)
	s.cfg.LetsencryptEmail = "ops@example.com"
	if _, err := s.obtainCertificate(context.Background(), testDomains); err != nil {
		t.Fatal(err)
	}
	if len(ca.seen) != 0 {
		t.Errorf("validated again: %v", ca.seen)
	}
	if len(ca.contacts) != 1 || ca.contacts[0] != "mailto:ops@example.com" {
		t.Errorf("account contacts = %v, want the configured address", ca.contacts)
	}
}

func TestObtainFailures(t *testing.T) {
	for _, tt := range []struct {
		name    string
		setup   func(*fakeCA)
		domains []string
		want    error
		keeps   bool // the account
	}{
		{"Registration", func(ca *fakeCA) { ca.refuse = []string{"/account"} }, testDomains, errACMERegistration, false},
		{"Order", func(ca *fakeCA) { ca.refuse = []string{"/new-order"} }, testDomains, errACMEOrder, true},
		{"Authorization", func(ca *fakeCA) { ca.refuse = []string{"/authz"} }, testDomains, errACMEChallenge, true},
		{"NoHTTPChallenge", func(ca *fakeCA) { ca.challengeType = "dns-01" }, testDomains, errNoHTTPChallenge, true},
		{"Accept", func(ca *fakeCA) { ca.refuse = []string{"/challenge"} }, testDomains, errACMEChallenge, true},
		{"Unreachable", func(ca *fakeCA) { ca.httpAddr = "127.0.0.1:1" }, testDomains, errACMEChallenge, true},
		{"OrderLost", func(ca *fakeCA) { ca.refuse = []string{"/order"} }, testDomains, errACMEOrder, true},
		{"Finalize", func(ca *fakeCA) { ca.refuse = []string{"/finalize"} }, testDomains, errACMEOrder, true},
		{"NameNotASCII", func(*fakeCA) {}, []string{"ünicode.example.com"}, errACMEOrder, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ca := newFakeCA(t)
			s := newCertService(nil, nil)
			srv := httptest.NewServer(http.HandlerFunc(s.serveHTTPPort))
			defer srv.Close()
			ca.httpAddr = srv.Listener.Addr().String()
			if tt.name == "NameNotASCII" {
				ca.authzStatus = "valid"
			}
			tt.setup(ca)
			_, err := s.obtainCertificate(context.Background(), tt.domains)
			if !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
			if kept := s.obtainer != nil; kept != tt.keeps {
				t.Errorf("account kept = %v, want %v", kept, tt.keeps)
			}
			if len(s.challenges.answers) != 0 {
				t.Errorf("answers kept after a failure: %v", s.challenges.answers)
			}
		})
	}
}

// Only a token is looked up, and only on the app's own hosts.
func TestServeHTTPPortAnswersOnlyKnownChallenges(t *testing.T) {
	store := newFakeCertStore()
	store.objects["certs/example.com/acme-challenge/shared"] = []byte("shared.key")
	store.objects["certs/example.com/"+keyFileName] = []byte("PRIVATE")
	// Stores that resolve .. or keep it would both serve the key.
	long := strings.Repeat("a", 129)
	for _, name := range []string{"../" + keyFileName, "a/b", "a.b", long} {
		store.objects["certs/example.com/acme-challenge/"+name] = []byte("PRIVATE")
	}
	s := newCertService(store, nil)
	s.challenges.put(context.Background(), "mine", "mine.key")
	for _, tt := range []struct {
		host, path string
		status     int
		body       string
	}{
		{"app.example.com", challengePath + "mine", http.StatusOK, "mine.key"},
		{"mcp.example.com:80", challengePath + "shared", http.StatusOK, "shared.key"},
		{"app.example.com", challengePath + "unknown", http.StatusNotFound, ""},
		{"app.example.com", challengePath, http.StatusNotFound, ""},
		{"app.example.com", challengePath + "../" + keyFileName, http.StatusNotFound, ""},
		{"app.example.com", challengePath + "..%2f" + keyFileName, http.StatusNotFound, ""},
		{"app.example.com", challengePath + "a/b", http.StatusNotFound, ""},
		{"app.example.com", challengePath + "a.b", http.StatusNotFound, ""},
		{"app.example.com", challengePath + long, http.StatusNotFound, ""},
		{"attacker.com", challengePath + "mine", http.StatusNotFound, ""},
		{"app.example.com", "/mine", http.StatusMovedPermanently, ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://x"+tt.path, nil)
		r.Host = tt.host
		w := httptest.NewRecorder()
		s.serveHTTPPort(w, r)
		if w.Code != tt.status || tt.body != "" && w.Body.String() != tt.body || strings.Contains(w.Body.String(), "PRIVATE") {
			t.Errorf("%s%s: %d %q", tt.host, tt.path, w.Code, w.Body.String())
		}
	}
}
