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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	errNoDomain            err = "SSL enabled but domain is not set in config"
	errCertificateNotReady err = "certificate not ready yet"
	errCertificateStale    err = "certificate in the bucket is expiring or does not cover every domain"
)

// How long a connection may take to send a request's headers, and sit idle
// between requests, so that a sender who says nothing holds none for good. The
// idle one is longer than the load balancers' usual 60 s, which must be the
// first to close. A test shortens them.
var (
	readHeaderTimeout = time.Minute
	idleTimeout       = 5 * time.Minute
)

type (
	Config struct {
		// The hosts the server answers for.
		hosts.Config
		Port             int
		SSLPort          int
		SSLEnabled       bool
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
		// HTTPPortGuard, when set, wraps the port-80 server, which Router and
		// its throttles don't cover: it reads the bucket for the CA.
		HTTPPortGuard func(http.Handler) http.Handler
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
		challenges    *challenges
		httpPortGuard func(http.Handler) http.Handler
		// streams ends every long-lived event stream when Shutdown starts.
		streams     context.Context
		stopStreams context.CancelFunc
		server      *http.Server
		certMu      sync.RWMutex
		currCert    *tls.Certificate
	}
)

func New(p Params) (Service, error) {
	h, err := hosts.New(p.Config.Config)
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

		httpPortGuard: p.HTTPPortGuard,
	}
	s.challenges = &challenges{store: s.certStore, namespace: s.certStoreNamespace() + "/" + challengeFolder}
	return s, nil
}

// deployment has the names the certificate is for.
func (s *service) deployment() hosts.Deployment { return s.cfg.Deployment }

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if probe, ok := s.probes[r.URL.Path]; ok {
		probe.ServeHTTP(w, r)
		return
	}

	start := time.Now()
	sw := newStatusResponseWriter(w, r)

	defer func() {
		// A 404 is counted on Prometheus only: scanners would fill the log.
		if sw.status == http.StatusNotFound {
			return
		}
		duration := time.Since(start)
		zlog.Info().
			Str("method", r.Method).
			Str("host", r.Host).
			Str("path", svclog.Path(r.URL.Path)).
			Int("status", sw.status).
			Dur("duration", duration).
			Str("remote", r.RemoteAddr).
			Msg("http request")
	}()

	// Ahead of the router, and so of every check of a path there.
	if !readsOneWay(r) {
		sw.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(sw, errPathTwoWays)
		return
	}

	m := s.hosts.Classify(r.Host)
	switch m.Kind {
	case hosts.NotOurs:
		sw.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(sw, "Host %s not allowed", m.Host)
		return
	case hosts.GoneMCP:
		sw.WriteHeader(http.StatusGone)
		fmt.Fprintf(sw, "Workspaces no longer have an MCP host of their own: use %s, with the same token", s.hosts.WorkspaceMCPURL())
		return
	case hosts.OtherRegion:
		owner := "the home region"
		if m.Region != "" {
			owner = "region " + m.Region
		}
		sw.WriteHeader(http.StatusMisdirectedRequest)
		fmt.Fprintf(sw, "Host %s belongs to %s. This server is region %s: use %s", m.Host, owner, s.cfg.Region, m.OwnHost)
		return
	}

	if target, ok := s.authorizeOnApp(m.Kind, r); ok {
		http.Redirect(sw, r, target, http.StatusFound)
		return
	}

	if m.Kind.Own() && s.deployment().Proxied(r.Host) {
		r = r.WithContext(hosts.WithOwnHost(r.Context()))
	}

	if isEventStream(r) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(s.streams, cancel)()
		r = r.WithContext(ctx)
	}

	s.router.ServeHTTP(sw, r)
}

// authorizeOnApp is where an OAuth authorization opened on an MCP host goes on
// in a region: the app's host, the only one the session cookie is sent to
// there. The web app's host serves every authorize page by its path, where
// CoreMCP's is under /mcp.
func (s *service) authorizeOnApp(kind hosts.Kind, r *http.Request) (string, bool) {
	if s.cfg.Region == "" || kind != hosts.CoreMCP || !strings.HasSuffix(r.URL.Path, authorizePath) {
		return "", false
	}
	target := url.URL{Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	if target.Path == authorizePath {
		target.Path = "/mcp" + authorizePath
	}
	return s.hosts.AppURL() + target.String(), true
}

// authorizePath ends the path of every OAuth authorize page.
const authorizePath = "/oauth2/authorize"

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
			Addr:              addr,
			Handler:           s,
			ReadHeaderTimeout: readHeaderTimeout,
			IdleTimeout:       idleTimeout,
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		return s.serve(stallListener{ln})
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
	// certificate manager runs, since the CA asks it for the challenge. Without
	// it no certificate could be renewed, so the server does not start.
	var httpPort http.Handler = http.HandlerFunc(s.serveHTTPPort)
	if s.httpPortGuard != nil {
		httpPort = s.httpPortGuard(httpPort)
	}
	s.acmesrv = &http.Server{Addr: addr, Handler: httpPort, ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout}
	httpLn, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("HTTP listener setup failed: %w", err)
	}
	if s.cfg.Port != caPort {
		zlog.Warn().Int("port", s.cfg.Port).Msg("the CA checks the domains on public port 80: forward it to this port, or no certificate can be obtained or renewed")
	}
	zlog.Info().Str("addr", addr).Msg("starting HTTP redirect server")
	go func() { logRedirectError(s.acmesrv.Serve(httpLn)) }()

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

	ln, err := net.Listen("tcp", sslAddr)
	if err != nil {
		return fmt.Errorf("TLS listener setup failed: %w", err)
	}

	zlog.Info().Str("addr", sslAddr).Str("domain", domain).Msg("starting secure unified server")
	s.server = &http.Server{Handler: s, ConnContext: withStallConn, ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout}
	return s.serve(tls.NewListener(stallListener{ln}, tlsConfig))
}

// logRedirectError logs why the port-80 server stopped, unless it was shut
// down.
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
	domains := certDomains(s.deployment())
	for {
		ok := s.refreshCertificate(context.Background(), certPath, keyPath, domains)
		time.Sleep(certCheckInterval(ok))
	}
}

// The certificate is checked daily, plus a random 1 to 5 minutes, so
// instances sharing a certificate bucket do not all check at once. After the
// CA refused, it is asked again in an hour: Let's Encrypt allows five failed
// checks of a name an hour.
const (
	certCheckEvery     = 24 * time.Hour
	certRetryEvery     = time.Hour
	certCheckJitterMin = time.Minute
	certCheckJitterMax = 5 * time.Minute
)

func certCheckInterval(ok bool) time.Duration {
	every := certCheckEvery
	if !ok {
		every = certRetryEvery
	}
	return every + certCheckJitterMin + mathrand.N(certCheckJitterMax-certCheckJitterMin+1)
}

// certDomains are the names the certificate covers.
func certDomains(d hosts.Deployment) []string { return d.CertNames() }

// refreshCertificate makes sure a usable certificate is served: the one on
// disk, else the one in the certificate bucket, else a new one from the CA,
// which is written to disk and to the bucket. It is false when the CA gave
// none. One that could not be saved is not asked for again at once, as the CA
// limits how many it issues.
func (s *service) refreshCertificate(ctx context.Context, certPath, keyPath string, domains []string) (ok bool) {
	defer recovery.Log("certificate renewal")
	s.certMu.RLock()
	curr := s.currCert
	s.certMu.RUnlock()
	if s.certificateUsable(curr, domains) {
		zlog.Info().Msg("certificate still valid, skipping renewal")
		return true
	}

	if s.certStore != nil {
		err := s.restoreCertificate(ctx, certPath, keyPath, domains)
		if err == nil {
			zlog.Info().Msg("certificate restored from the certificate bucket")
			return true
		}
		zlog.Warn().Err(err).Msg("no usable certificate in the certificate bucket, will obtain new one")
	}

	zlog.Info().Strs("domains", domains).Msg("obtaining/renewing certificate")
	pair, err := s.obtainCertificate(ctx, domains)
	if err != nil {
		zlog.Error().Err(err).Msg("failed to obtain certificate")
		return false
	}
	if err := s.installCertificate(certPath, keyPath, pair.cert, pair.key); err != nil {
		zlog.Error().Err(err).Msg("failed to install certificate")
		return true
	}
	zlog.Info().Msg("certificate updated successfully")

	if s.certStore != nil {
		if err := s.storeCertificate(ctx, pair.cert, pair.key); err != nil {
			zlog.Error().Err(err).Msg("failed to save certificate to the certificate bucket")
		}
	}
	return true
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

// certStoreNamespace is a folder of each region's own, as their certificates
// cover different names and would replace each other.
func (s *service) certStoreNamespace() string {
	folder := strings.ToLower(s.cfg.Domain)
	if s.cfg.Region != "" {
		folder = s.cfg.Region + "." + folder
	}
	return certNamespace + "/" + folder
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
	conn   *stallConn // the connection of an HTTP/2 request
}

func newStatusResponseWriter(w http.ResponseWriter, r *http.Request) *statusResponseWriter {
	sw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
	if r.ProtoMajor == 2 {
		sw.conn, _ = r.Context().Value(stallConnKey{}).(*stallConn)
	}
	return sw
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

// FlushError is Flush for a caller that has to know the bytes left.
func (w *statusResponseWriter) FlushError() error {
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// SetWriteDeadline limits the connection too when it speaks HTTP/2: what ends
// one stream there waits behind the write its socket is stuck on. A download
// sets no deadline, so a connection that carries only those has no limit.
func (w *statusResponseWriter) SetWriteDeadline(t time.Time) error {
	if w.conn != nil && !t.IsZero() {
		w.conn.limitStalls(time.Until(t))
	}
	return http.NewResponseController(w.ResponseWriter).SetWriteDeadline(t)
}

// SetReadDeadline limits how long the request's body is read for.
func (w *statusResponseWriter) SetReadDeadline(t time.Time) error {
	return http.NewResponseController(w.ResponseWriter).SetReadDeadline(t)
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
