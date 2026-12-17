// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/mustafaturan/monoflake"
)

const (
	errNoDomain            err = "SSL enabled but domain is not set in config"
	errCertificateNotReady err = "certificate not ready yet"
	errCertificateStale    err = "certificate in the bucket is expiring or does not cover every domain"
)

type (
	Config struct {
		Port        int
		SSLPort     int
		SSLEnabled  bool
		Domain      string
		ProxyDomain string
		// AllowedHosts are other hosts the web app is served at, like
		// the domain; *.example.com allows each subdomain.
		AllowedHosts     []string
		SSLCacheDir      string
		LetsencryptEmail string
	}

	Params struct {
		Config Config
		Router http.Handler
		// Probes are the health probe handlers, by exact path. They run
		// ahead of the host check and the request log: a probe addresses
		// the instance by its own IP, and arrives every few seconds.
		Probes map[string]http.Handler
		// CertStore, when set, is the bucket certificates are shared
		// through: a certificate missing on disk is looked for there
		// before one is obtained, and a new one is saved to it.
		CertStore CertStore
		// Listening, when set, runs once the port is bound and before any
		// request is served; its error stops the server.
		Listening func() error
	}

	// CertStore is the part of the S3 service certificates need.
	CertStore interface {
		Get(ctx context.Context, namespace, key string) ([]byte, error)
		PutPrivate(ctx context.Context, namespace, key string, data []byte, contentType string) (string, error)
		Delete(ctx context.Context, namespace, key string) error
	}

	Service interface {
		Run() error
		Shutdown(ctx context.Context) error
	}

	service struct {
		cfg     Config
		router  http.Handler
		probes  map[string]http.Handler
		hosts   hosts.Service
		acmesrv *http.Server
		// certStore is nil when no certificate bucket is configured.
		certStore CertStore
		listening func() error
		// obtainer is built on the first certificate request.
		obtainer certObtainer
		// challenges is what the port-80 server answers the CA from.
		challenges *challenges
		// streams ends every long-lived event stream when Shutdown starts.
		streams     context.Context
		stopStreams context.CancelFunc
		server      *http.Server
		certMu      sync.RWMutex
		currCert    *tls.Certificate
	}
)

func New(p Params) (Service, error) {
	h, err := hosts.New(hosts.Config{
		Deployment:   hosts.Deployment{Domain: p.Config.Domain},
		ProxyDomain:  p.Config.ProxyDomain,
		AllowedHosts: p.Config.AllowedHosts,
	})
	if err != nil {
		return nil, err
	}
	streams, stopStreams := context.WithCancel(context.Background())
	s := &service{
		hosts:       h,
		streams:     streams,
		stopStreams: stopStreams,
		cfg:         p.Config,
		router:      p.Router,
		probes:      p.Probes,
		certStore:   p.CertStore,
		listening:   p.Listening,
	}
	s.challenges = &challenges{store: s.certStore, namespace: s.certStoreNamespace() + "/" + challengeFolder}
	return s, nil
}

// deployment is the domain's names, which the certificate is for.
func (s *service) deployment() hosts.Deployment {
	return hosts.Deployment{Domain: s.cfg.Domain}
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if probe, ok := s.probes[r.URL.Path]; ok {
		probe.ServeHTTP(w, r)
		return
	}

	start := time.Now()
	sw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}

	defer func() {
		duration := time.Since(start)
		zlog.Info().
			Str("method", r.Method).
			Str("host", r.Host).
			Str("path", r.URL.Path).
			Int("status", sw.status).
			Dur("duration", duration).
			Str("remote", r.RemoteAddr).
			Msg("http request")
	}()

	switch m := s.hosts.Classify(r.Host); m.Kind {
	case hosts.NotOurs:
		sw.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(sw, "Host %s not allowed", m.Host)
		return
	case hosts.BadWorkspaceMCP:
		sw.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(sw, "Invalid workspace ID in subdomain: %s", m.Label)
		return
	case hosts.WorkspaceMCP:
		// Map it back to the base62 system for internal routing
		workspaceID := monoflake.ID(m.WorkspaceID).String()

		// acp-gateway reaches native ACP on the workspace's own MCP host;
		// its token names the workspace, so the path is left as it is.
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/acp/"):
		case r.URL.Path == "/" || r.URL.Path == "":
			r.URL.Path = "/mcp/" + workspaceID
		default:
			r.URL.Path = "/mcp/" + workspaceID + r.URL.Path
		}
	}

	if isEventStream(r) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(s.streams, cancel)()
		r = r.WithContext(ctx)
	}

	s.router.ServeHTTP(sw, r)
}

// isEventStream reports whether r opens a long-lived event stream: the web
// app's live updates, or an agent's MCP stream. Each is a GET that accepts
// text/event-stream, and the client reconnects when it ends.
func isEventStream(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/event-stream")
}

func (s *service) Run() error {
	addr := fmt.Sprintf(":%d", s.cfg.Port)

	if !s.cfg.SSLEnabled {
		zlog.Info().Str("addr", addr).Msg("starting unified HTTP server")
		s.server = &http.Server{
			Addr:    addr,
			Handler: s,
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		return s.serve(ln)
	}

	// ── SSL / HTTPS by ACME HTTP-01 ───────────────────────────────────────
	domain := strings.ToLower(s.cfg.Domain)
	if domain == "" {
		return errNoDomain
	}
	zlog.Info().Str("domain", domain).Str("email", s.acmeEmail()).Msg("SSL enabled with ACME HTTP-01")

	// 1. Setup Certificate Storage
	if err := os.MkdirAll(s.cfg.SSLCacheDir, 0700); err != nil {
		return fmt.Errorf("failed to create ssl cache dir: %w", err)
	}
	certFile := filepath.Join(s.cfg.SSLCacheDir, certFileName)
	keyFile := filepath.Join(s.cfg.SSLCacheDir, keyFileName)

	// 2. Load existing cert if available
	if err := s.loadCertificate(certFile, keyFile); err != nil {
		zlog.Warn().Err(err).Msg("could not load existing certificate, will obtain new one")
	}

	// 3. Start the port-80 server. It is set up before the goroutine starts,
	// so a Shutdown that comes first still sees it, and listens before the
	// certificate manager runs, since the CA asks it for the challenge.
	s.acmesrv = &http.Server{Addr: addr, Handler: http.HandlerFunc(s.serveHTTPPort)}
	if ln, err := net.Listen("tcp", addr); err != nil {
		logRedirectError(err)
	} else {
		zlog.Info().Str("addr", addr).Msg("starting HTTP redirect server")
		go func() { logRedirectError(s.acmesrv.Serve(ln)) }()
	}

	// 4. Start certificate manager (obtain/renew in background)
	go s.manageCertificates(certFile, keyFile)

	// 5. Start HTTPS Server with dynamic certificate
	tlsConfig := &tls.Config{
		ClientSessionCache: tls.NewLRUClientSessionCache(100),
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			s.certMu.RLock()
			defer s.certMu.RUnlock()
			if s.currCert == nil {
				return nil, errCertificateNotReady
			}

			// Ensure requested host is in our allowed list
			serverName := strings.ToLower(hello.ServerName)
			if !s.deployment().CertCovers(serverName) {
				return nil, fmt.Errorf("certificate request for unauthorized host: %s", serverName)
			}

			return s.currCert, nil
		},
		MinVersion: tls.VersionTLS12,
		// No CurvePreferences: a list replaces Go's default, which keeps the
		// NIST curves and adds X25519 and the post-quantum hybrids.
		NextProtos: []string{"h2", "http/1.1"},
	}

	sslAddr := fmt.Sprintf(":%d", s.cfg.SSLPort)
	if s.cfg.SSLPort == 0 {
		sslAddr = ":443"
	}

	ln, err := tls.Listen("tcp", sslAddr, tlsConfig)
	if err != nil {
		return fmt.Errorf("TLS listener setup failed: %w", err)
	}

	zlog.Info().Str("addr", sslAddr).Str("domain", domain).Msg("starting secure unified server")
	s.server = &http.Server{
		Handler: s,
	}
	return s.serve(ln)
}

// logRedirectError logs why the port-80 server stopped, unless it was shut
// down. HTTPS is served without it.
func logRedirectError(err error) {
	if err != http.ErrServerClosed {
		zlog.Error().Err(err).Msg("HTTP redirect server error")
	}
}

// serveHTTPPort answers the CA's HTTP-01 challenges, and redirects every other
// request for the app's own hosts to HTTPS.
func (s *service) serveHTTPPort(w http.ResponseWriter, r *http.Request) {
	host := hosts.Name(r.Host)
	if !s.deployment().CertCovers(host) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, "Host %s not allowed for redirect", host)
		return
	}
	if strings.HasPrefix(r.URL.Path, challengePath) {
		s.challenges.ServeHTTP(w, r)
		return
	}
	target := "https://" + host
	if s.cfg.SSLPort != 443 && s.cfg.SSLPort != 0 {
		target += fmt.Sprintf(":%d", s.cfg.SSLPort)
	}
	http.Redirect(w, r, target+r.RequestURI, http.StatusMovedPermanently)
}

// serve answers requests on ln, once the server has been told it listens.
func (s *service) serve(ln net.Listener) error {
	if s.listening != nil {
		if err := s.listening(); err != nil {
			ln.Close()
			return err
		}
	}
	return s.server.Serve(ln)
}

// certNamespace is where certificates are kept in the certificate bucket,
// one folder per domain, so deployments can share a bucket.
const certNamespace = "certs"

// The certificate and key file names, on disk and in the bucket.
const (
	certFileName = "combined.crt"
	keyFileName  = "combined.key"
)

// challengeFolder is where HTTP-01 answers are shared, in the domain's folder.
const challengeFolder = "acme-challenge"

// certRenewBefore is how long before expiry a certificate is replaced.
const certRenewBefore = 30 * 24 * time.Hour

func (s *service) loadCertificate(certPath, keyPath string) error {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return err
	}
	s.certMu.Lock()
	s.currCert = &cert
	s.certMu.Unlock()
	return nil
}

func (s *service) manageCertificates(certPath, keyPath string) {
	domains := certDomains(strings.ToLower(s.cfg.Domain))
	for {
		s.refreshCertificate(context.Background(), certPath, keyPath, domains)
		time.Sleep(certCheckInterval())
	}
}

// The certificate is checked daily, plus a random 1 to 5 minutes, so
// instances sharing a certificate bucket do not all check at once.
const (
	certCheckEvery     = 24 * time.Hour
	certCheckJitterMin = time.Minute
	certCheckJitterMax = 5 * time.Minute
)

func certCheckInterval() time.Duration {
	return certCheckEvery + certCheckJitterMin + mathrand.N(certCheckJitterMax-certCheckJitterMin+1)
}

// certDomains are the names the certificate covers. HTTP-01 can't issue a
// wildcard, so none is asked for.
func certDomains(domain string) []string {
	return slices.DeleteFunc(hosts.Deployment{Domain: domain}.CertNames(), func(name string) bool {
		return strings.HasPrefix(name, "*.")
	})
}

// refreshCertificate makes sure a usable certificate is served: the one on
// disk, else the one in the certificate bucket, else a new one from the CA,
// which is written to disk and to the bucket.
func (s *service) refreshCertificate(ctx context.Context, certPath, keyPath string, domains []string) {
	s.certMu.RLock()
	curr := s.currCert
	s.certMu.RUnlock()
	if s.certificateUsable(curr, domains) {
		zlog.Info().Msg("certificate still valid, skipping renewal")
		return
	}

	if s.certStore != nil {
		err := s.restoreCertificate(ctx, certPath, keyPath, domains)
		if err == nil {
			zlog.Info().Msg("certificate restored from the certificate bucket")
			return
		}
		zlog.Warn().Err(err).Msg("no usable certificate in the certificate bucket, will obtain new one")
	}

	zlog.Info().Strs("domains", domains).Msg("obtaining/renewing certificate")
	pair, err := s.obtainCertificate(ctx, domains)
	if err != nil {
		zlog.Error().Err(err).Msg("failed to obtain certificate")
		return
	}
	if err := s.installCertificate(certPath, keyPath, pair.cert, pair.key); err != nil {
		zlog.Error().Err(err).Msg("failed to install certificate")
		return
	}
	zlog.Info().Msg("certificate updated successfully")

	if s.certStore != nil {
		if err := s.storeCertificate(ctx, pair.cert, pair.key); err != nil {
			zlog.Error().Err(err).Msg("failed to save certificate to the certificate bucket")
		}
	}
}

// certificateUsable reports whether cert covers domains and is not due for
// renewal.
func (s *service) certificateUsable(cert *tls.Certificate, domains []string) bool {
	if cert == nil || len(cert.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return false
	}
	return time.Until(leaf.NotAfter) >= certRenewBefore && s.certificateCoversDomains(leaf, domains)
}

// restoreCertificate installs the bucket's certificate, if it is usable.
func (s *service) restoreCertificate(ctx context.Context, certPath, keyPath string, domains []string) error {
	ns := s.certStoreNamespace()
	certPEM, err := s.certStore.Get(ctx, ns, certFileName)
	if err != nil {
		return err
	}
	keyPEM, err := s.certStore.Get(ctx, ns, keyFileName)
	if err != nil {
		return err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	if !s.certificateUsable(&cert, domains) {
		return errCertificateStale
	}
	return s.installCertificate(certPath, keyPath, certPEM, keyPEM)
}

// storeCertificate uploads the certificate and its key to the bucket.
func (s *service) storeCertificate(ctx context.Context, certPEM, keyPEM []byte) error {
	ns := s.certStoreNamespace()
	if _, err := s.certStore.PutPrivate(ctx, ns, certFileName, certPEM, "application/x-pem-file"); err != nil {
		return err
	}
	_, err := s.certStore.PutPrivate(ctx, ns, keyFileName, keyPEM, "application/x-pem-file")
	return err
}

func (s *service) certStoreNamespace() string {
	return certNamespace + "/" + strings.ToLower(s.cfg.Domain)
}

// installCertificate writes the pair to disk and serves it. A pair that does
// not parse is refused before the files on disk are touched.
func (s *service) installCertificate(certPath, keyPath string, certPEM, keyPEM []byte) error {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	if err := os.WriteFile(certPath, certPEM, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		return err
	}
	s.certMu.Lock()
	s.currCert = &cert
	s.certMu.Unlock()
	return nil
}

// obtainCertificate asks the CA for a certificate. The account is registered
// only the first time one is needed.
func (s *service) obtainCertificate(ctx context.Context, domains []string) (certPair, error) {
	ctx, cancel := context.WithTimeout(ctx, obtainTimeout)
	defer cancel()
	if s.obtainer == nil {
		obtainer, err := newACMEObtainer(ctx, s.acmeEmail(), s.challenges)
		if err != nil {
			return certPair{}, err
		}
		s.obtainer = obtainer
	}
	return s.obtainer.Obtain(ctx, domains)
}

// acmeEmail is the contact address of the account with the CA.
func (s *service) acmeEmail() string {
	if s.cfg.LetsencryptEmail != "" {
		return s.cfg.LetsencryptEmail
	}
	return "admin@" + strings.ToLower(s.cfg.Domain)
}

// Shutdown ends the event streams first, since they would otherwise hold
// the drain open until ctx's deadline, then drains the other requests.
func (s *service) Shutdown(ctx context.Context) error {
	if s.stopStreams != nil {
		s.stopStreams()
	}
	if s.acmesrv != nil {
		_ = s.acmesrv.Shutdown(ctx)
	}
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}

func (s *service) certificateCoversDomains(cert *x509.Certificate, domains []string) bool {
	for _, d := range domains {
		found := false
		for _, name := range cert.DNSNames {
			if name == d {
				found = true
				break
			}
		}
		if !found {
			zlog.Info().Str("missing_domain", d).Msg("certificate does not cover required domain, triggering renewal")
			return false
		}
	}
	return true
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack hands the raw connection to a caller that needs it.
//
// Wrapping a ResponseWriter hides every optional interface the original
// implemented, and net/http decides what a handler may do by type-asserting
// for exactly those. Flush above is the same story: without it, every
// streaming response buffers. Without this one, a WebSocket upgrade fails with
// "response does not implement http.Hijacker" and the client sees a bare 500 —
// which is how the daemon socket first behaved, with nothing in the log to say
// why.
//
// The status is left as-is deliberately. Once the connection is hijacked this
// wrapper is no longer in the path, and a hijacked request has no meaningful
// status to record: the upgrade has already been written by whoever took the
// connection.
func (w *statusResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("server: the underlying ResponseWriter cannot be hijacked")
	}
	return h.Hijack()
}
