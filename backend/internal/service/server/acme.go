// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"
	"golang.org/x/crypto/acme"
)

const (
	errACMERegistration err = "ACME registration failed"
	errACMEOrder        err = "ACME order failed"
	errACMEChallenge    err = "ACME HTTP-01 challenge failed"
	errNoHTTPChallenge  err = "the CA offers no HTTP-01 challenge"
)

// acmeDirectoryURL is the CA certificates are obtained from.
var acmeDirectoryURL = acme.LetsEncryptURL

const (
	// obtainTimeout bounds one request for a certificate: the ACME client
	// polls the CA until its context ends.
	obtainTimeout = 5 * time.Minute
	// challengeCleanupTimeout bounds removing an answered challenge.
	challengeCleanupTimeout = 10 * time.Second
)

// caPort is the public port the CA asks on.
const caPort = 80

// challengePath is where the CA asks for an HTTP-01 token.
const challengePath = "/.well-known/acme-challenge/"

// challengeToken is a token as RFC 8555 writes it. Nothing else is looked up,
// so a request can't name another object in the bucket.
var challengeToken = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type (
	// certPair is a certificate with its chain, and its key, both PEM.
	certPair struct {
		cert, key []byte
	}

	certObtainer interface {
		Obtain(ctx context.Context, domains []string) (certPair, error)
	}

	// acmeObtainer asks a CA for certificates, proving the domains by HTTP-01.
	acmeObtainer struct {
		client     *acme.Client
		challenges *challenges
	}

	// challenges are the HTTP-01 answers the CA is about to ask for. They go
	// through the certificate bucket too: the CA may reach any instance.
	challenges struct {
		mu        sync.RWMutex
		answers   map[string]string
		store     CertStore // nil when no certificate bucket is configured
		namespace string
	}
)

// newACMEObtainer registers an account with the CA.
func newACMEObtainer(ctx context.Context, email string, c *challenges) (*acmeObtainer, error) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	client := &acme.Client{Key: key, DirectoryURL: acmeDirectoryURL, UserAgent: "agentrq"}
	if _, err := client.Register(ctx, &acme.Account{Contact: []string{"mailto:" + email}}, acme.AcceptTOS); err != nil {
		return nil, fmt.Errorf("%w: %w", errACMERegistration, err)
	}
	return &acmeObtainer{client: client, challenges: c}, nil
}

func (o *acmeObtainer) Obtain(ctx context.Context, domains []string) (certPair, error) {
	order, err := o.client.AuthorizeOrder(ctx, acme.DomainIDs(domains...))
	if err != nil {
		return certPair{}, fmt.Errorf("%w: %w", errACMEOrder, err)
	}
	for _, url := range order.AuthzURLs {
		if err := o.authorize(ctx, url); err != nil {
			return certPair{}, err
		}
	}
	if order, err = o.client.WaitOrder(ctx, order.URI); err != nil {
		return certPair{}, fmt.Errorf("%w: %w", errACMEOrder, err)
	}

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: domains}, key)
	if err != nil {
		return certPair{}, fmt.Errorf("%w: %w", errACMEOrder, err)
	}
	chain, _, err := o.client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return certPair{}, fmt.Errorf("%w: %w", errACMEOrder, err)
	}
	var pair certPair
	for _, der := range chain {
		pair.cert = append(pair.cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key) // a P-256 key always encodes
	pair.key = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return pair, nil
}

// authorize proves one domain of an order to the CA.
func (o *acmeObtainer) authorize(ctx context.Context, url string) error {
	authz, err := o.client.GetAuthorization(ctx, url)
	if err != nil {
		return fmt.Errorf("%w: %w", errACMEChallenge, err)
	}
	if authz.Status == acme.StatusValid {
		return nil
	}
	domain := authz.Identifier.Value
	challenge := httpChallenge(authz)
	if challenge == nil {
		return fmt.Errorf("%w: %s", errNoHTTPChallenge, domain)
	}
	answer, _ := o.client.HTTP01ChallengeResponse(challenge.Token) // fails only for a key type we don't use
	o.challenges.put(ctx, challenge.Token, answer)
	defer o.challenges.remove(ctx, challenge.Token)

	if _, err := o.client.Accept(ctx, challenge); err != nil {
		return fmt.Errorf("%w: %s: %w", errACMEChallenge, domain, err)
	}
	if _, err := o.client.WaitAuthorization(ctx, authz.URI); err != nil {
		return fmt.Errorf("%w: %s: %w", errACMEChallenge, domain, err)
	}
	return nil
}

func httpChallenge(authz *acme.Authorization) *acme.Challenge {
	for _, c := range authz.Challenges {
		if c.Type == "http-01" {
			return c
		}
	}
	return nil
}

// put keeps an answer for the CA. A failed upload is only logged: this
// instance still answers, and may be the one the CA reaches.
func (c *challenges) put(ctx context.Context, token, answer string) {
	c.mu.Lock()
	if c.answers == nil {
		c.answers = map[string]string{}
	}
	c.answers[token] = answer
	c.mu.Unlock()
	if c.store == nil {
		return
	}
	if _, err := c.store.PutPrivate(ctx, c.namespace, token, []byte(answer), "text/plain"); err != nil {
		zlog.Error().Err(err).Msg("failed to share the ACME challenge through the certificate bucket")
	}
}

// remove forgets an answer, even when ctx has ended.
func (c *challenges) remove(ctx context.Context, token string) {
	c.mu.Lock()
	delete(c.answers, token)
	c.mu.Unlock()
	if c.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), challengeCleanupTimeout)
	defer cancel()
	if err := c.store.Delete(ctx, c.namespace, token); err != nil {
		zlog.Warn().Err(err).Msg("failed to remove the ACME challenge from the certificate bucket")
	}
}

// answer is what the CA expects for token: this instance's own, else the one
// another instance put in the bucket.
func (c *challenges) answer(ctx context.Context, token string) (string, bool) {
	if !challengeToken.MatchString(token) {
		return "", false
	}
	c.mu.RLock()
	answer, ok := c.answers[token]
	c.mu.RUnlock()
	if ok || c.store == nil {
		return answer, ok
	}
	data, err := c.store.Get(ctx, c.namespace, token)
	return string(data), err == nil
}

func (c *challenges) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer, ok := c.answer(r.Context(), strings.TrimPrefix(r.URL.Path, challengePath))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	fmt.Fprint(w, answer)
}
