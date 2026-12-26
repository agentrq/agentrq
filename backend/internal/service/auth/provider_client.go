// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"

	"golang.org/x/oauth2"
)

// Why a call to a sign-in provider failed.
const (
	ErrPlainHTTPRedirect err = "the provider redirected from https to plain http: set it to its https address"
	errRedirects         err = "the provider redirected too many times"
	errProviderCert      err = "the provider's certificate is not trusted"
	errProviderConn      err = "the connection to the provider failed"
	errProviderAnswer    err = "the provider's answer could not be read"
)

// _refusals are the error codes a token endpoint may be quoted by: RFC 6749's
// and GitHub's.
var _refusals = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
	"unsupported_grant_type", "invalid_scope",
	"bad_verification_code", "incorrect_client_credentials", "redirect_uri_mismatch",
}

// providerClient is base, but it follows no redirect from https to plain http,
// which would show the code, the secret or the token to the network. An http
// address on the loopback interface is still followed.
func providerClient(base *http.Client) *http.Client {
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		https := func(r *http.Request) bool { return r.URL.Scheme == "https" }
		if !secureURL(req.URL.String()) && slices.ContainsFunc(via, https) {
			return ErrPlainHTTPRedirect
		}
		if base.CheckRedirect != nil {
			return base.CheckRedirect(req, via)
		}
		// net/http's own limit, which setting CheckRedirect replaces.
		if len(via) >= 10 {
			return errRedirects
		}
		return nil
	}
	return &c
}

// providerContext makes oauth2 call the provider with a providerClient.
func providerContext(ctx context.Context) context.Context {
	// With no token source, NewClient is the client ctx already has.
	return context.WithValue(ctx, oauth2.HTTPClient, providerClient(oauth2.NewClient(ctx, nil)))
}

// providerError says why a call to a provider failed in the server's own
// words. The error is logged, and a provider's words (a response body, a
// redirect's address) could repeat the code, the secret or the token.
func providerError(e error) error {
	for _, own := range []error{ErrPlainHTTPRedirect, errRedirects, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(e, own) {
			return own
		}
	}
	var refused *oauth2.RetrieveError
	if errors.As(e, &refused) {
		if slices.Contains(_refusals, refused.ErrorCode) {
			return fmt.Errorf("status %d: %s", refused.Response.StatusCode, refused.ErrorCode)
		}
		return fmt.Errorf("status %d", refused.Response.StatusCode)
	}
	var cert *tls.CertificateVerificationError
	if errors.As(e, &cert) {
		return errProviderCert
	}
	var conn *net.OpError
	// A request that got no answer: a handshake that timed out, or a connection
	// closed first, is no *net.OpError.
	var sent *url.Error
	unanswered := errors.As(e, &sent) && (sent.Timeout() || errors.Is(sent, io.EOF) || errors.Is(sent, io.ErrUnexpectedEOF))
	if unanswered || errors.As(e, &conn) {
		return errProviderConn
	}
	return errProviderAnswer
}
