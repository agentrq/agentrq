// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
)

// authorizeTokenSvc is the minimum TokenService the authorize handler touches:
// a valid session cookie and (unused here) DCR client registrations.
type authorizeTokenSvc struct{}

func (authorizeTokenSvc) CreateDeviceToken([]auth.DeviceAccount) (string, error) {
	return "device", nil
}

func (authorizeTokenSvc) ValidateDeviceToken(string) ([]auth.DeviceAccount, error) { return nil, nil }

func (authorizeTokenSvc) DeviceTokenAged(string) bool { return false }

func (authorizeTokenSvc) CreateRefreshToken(userID string) (string, error) { return "refresh", nil }

func (authorizeTokenSvc) ValidateRefreshToken(tokenStr string) (*auth.Claims, error) {
	return nil, errors.New("not implemented")
}

func (authorizeTokenSvc) CreateToken(userID, accountID, email, name, picture string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) CreateMCPToken(userID string, _ auth.Member, workspaceID, tokenType string) (string, error) {
	return "mcp-token", nil
}
func (authorizeTokenSvc) CreateSupervisorToken(userID string, _ auth.Member, resource, tokenType string) (string, error) {
	return "supervisor-token", nil
}
func (authorizeTokenSvc) CreateLaunchToken(string, string, int64) (string, error) {
	return "launch-token", nil
}
func (authorizeTokenSvc) CreateSupervisorLaunchToken(userID string, _ auth.Member, workspaceID string, _ int64) (string, error) {
	return "launch-token", nil
}
func (authorizeTokenSvc) CreateOAuthCodeToken(userID string, _ auth.Member, workspaceID, codeChallenge string) (string, error) {
	return "code-token", nil
}
func (authorizeTokenSvc) CreateTerminalTicket(personID, accountID, sessionID string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) ValidateTerminalTicket(tokenStr, sessionID string) (*auth.Claims, error) {
	return nil, nil
}
func (authorizeTokenSvc) CreateBrowserTicket(personID, accountID string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) ValidateBrowserTicket(tokenStr string) (*auth.Claims, error) {
	return nil, nil
}
func (authorizeTokenSvc) CreateOAuthStateToken(redirectURL, provider string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) CreateConnectStateToken(userID, workspaceID, provider string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) ValidateConnectStateToken(tokenStr, provider string) (auth.ConnectState, error) {
	return auth.ConnectState{}, nil
}
func (authorizeTokenSvc) CreateClientRegistrationToken(redirectURIs []string, clientName string) (string, error) {
	return "", nil
}

// consentTokens signs consent tokens for real, so the tests exercise the
// binding between the page and the request it was shown for.
var consentTokens = auth.NewTokenService(auth.TokenConfig{APISecret: "consent-test-secret", MCPSecret: "consent-test-secret"})

func (authorizeTokenSvc) CreateOAuthConsentToken(userID string, consent auth.OAuthConsent) (string, error) {
	return consentTokens.CreateOAuthConsentToken(userID, consent)
}
func (authorizeTokenSvc) ValidateOAuthConsentToken(tokenStr, userID string, consent auth.OAuthConsent) error {
	return consentTokens.ValidateOAuthConsentToken(tokenStr, userID, consent)
}
func (authorizeTokenSvc) ValidateToken(tokenStr string) (*auth.Claims, error) {
	if tokenStr == "valid-auth-cookie" {
		return &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "user-1"}}, nil
	}
	return nil, jwt.ErrSignatureInvalid
}
func (a authorizeTokenSvc) ValidateAgentToken(_ context.Context, token string) (*auth.Claims, error) {
	return a.ValidateToken(token)
}

func (s authorizeTokenSvc) AgentClaimsUnasked(token string) (*auth.Claims, error) {
	return s.ValidateToken(token)
}

func (authorizeTokenSvc) MemberGone(context.Context, *auth.Claims) <-chan struct{} { return nil }
func (authorizeTokenSvc) ValidateSessionToken(tokenStr string) (*auth.Claims, error) {
	if tokenStr == "valid-auth-cookie" {
		return &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "user-1"}}, nil
	}
	return nil, jwt.ErrSignatureInvalid
}
func (authorizeTokenSvc) ValidateOAuthStateToken(tokenStr, provider string) (string, error) {
	return "", nil
}
func (authorizeTokenSvc) ValidateClientRegistrationToken(tokenStr string) (*auth.ClientRegistrationClaims, error) {
	if tokenStr == "registered-client" {
		return &auth.ClientRegistrationClaims{RedirectURIs: []string{"http://localhost/callback"}, ClientName: "Cursor"}, nil
	}
	return nil, jwt.ErrSignatureInvalid
}
func (authorizeTokenSvc) CreateMCPSessionToken(context.Context, string, string, auth.MCPSession) (string, error) {
	return "", errors.New("not implemented")
}
func (authorizeTokenSvc) MintedMCPSession(string) bool { return false }
func (authorizeTokenSvc) ValidateMCPSessionToken(context.Context, string, string, string) (*auth.MCPSession, error) {
	return nil, errors.New("not implemented")
}

// consentRecorder is the controller calls the OAuth handlers make.
type consentRecorder struct {
	crud.Controller
	consents  []entity.RecordOAuthConsentRequest
	redeemed  map[string]bool
	redeemErr error
}

// RedeemOAuthCode spends each code once, as the real one does.
func (c *consentRecorder) RedeemOAuthCode(_ context.Context, codeID string) (bool, error) {
	if c.redeemErr != nil || codeID == "" || c.redeemed[codeID] {
		return false, c.redeemErr
	}
	if c.redeemed == nil {
		c.redeemed = map[string]bool{}
	}
	c.redeemed[codeID] = true
	return true, nil
}

func (c *consentRecorder) RecordOAuthConsent(ctx context.Context, req entity.RecordOAuthConsentRequest) {
	c.consents = append(c.consents, req)
}

// stubCIMD resolves client_id metadata documents without any network access.
type stubCIMD struct {
	metadata map[string]*auth.ClientMetadata
	err      error
	caller   string
}

func (s *stubCIMD) IsClientIDURL(clientID string) bool {
	return strings.HasPrefix(clientID, "https://")
}

func (s *stubCIMD) Resolve(ctx context.Context, clientID, caller string) (*auth.ClientMetadata, error) {
	s.caller = caller
	if s.err != nil {
		return nil, s.err
	}
	if m, ok := s.metadata[clientID]; ok {
		return m, nil
	}
	return nil, fmt.Errorf("no metadata document for %q", clientID)
}

// Regression for the reported break: logging in to the supervisor MCP
// (coremcp) from Claude Code failed with
//
//	invalid redirect_uri: not registered for this client_id
//
// Claude Code publishes PORTLESS loopback redirect_uris in its Client ID
// Metadata Document and then listens on an ephemeral port the OS assigns at
// request time, so exact string matching can never match. RFC 8252 §7.3
// requires allowing any port for loopback redirect URIs.
func TestAuthorize_LoopbackRedirectURIIgnoresPort(t *testing.T) {
	h := &handler{
		crud:     &consentRecorder{},
		tokenSvc: authorizeTokenSvc{},
		baseURL:  "https://mcp.agentrq.com",
		// Verbatim from https://claude.ai/oauth/claude-code-client-metadata.
		cimd: &stubCIMD{metadata: map[string]*auth.ClientMetadata{
			claudeCodeClientID: {
				RedirectURIs: []string{"http://localhost/callback", "http://127.0.0.1/callback"},
			},
		}},
	}

	authorize := func(redirectURI string) *httptest.ResponseRecorder {
		// The query string from the original bug report.
		q := url.Values{
			"response_type":         {"code"},
			"client_id":             {claudeCodeClientID},
			"code_challenge":        {"0NaoYO97xvCieUzBNq5AbkQuWRqFS12KVo_FHqxCJ1w"},
			"code_challenge_method": {"S256"},
			"redirect_uri":          {redirectURI},
			"state":                 {"Bjq7O78iY2Uj4qLsiV-_O9Un5GvoMil6dEA3rwQa9LM"},
			"resource":              {"https://mcp.agentrq.com/mcp"},
		}
		req := httptest.NewRequest("GET", "/mcp/oauth2/authorize?"+q.Encode(), nil)
		req.Host = "mcp.agentrq.com"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})

		return oauthconsenttest.Allow(h.oauthAuthorizeHandler(), req)
	}

	t.Run("the exact redirect_uri from the bug report is accepted", func(t *testing.T) {
		w := authorize("http://localhost:3118/callback")
		if w.Code != http.StatusFound {
			t.Fatalf("expected 302, got %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
		}
		loc := w.Header().Get("Location")
		if !strings.HasPrefix(loc, "http://localhost:3118/callback?") {
			t.Errorf("expected a redirect back to the requested callback, got %q", loc)
		}
		if !strings.Contains(loc, "code=") {
			t.Errorf("expected an authorization code in %q", loc)
		}
	})

	for _, redirectURI := range []string{
		"http://localhost:54321/callback",
		"http://127.0.0.1:3118/callback",
		"http://localhost/callback", // exact match still works
	} {
		t.Run("allowed "+redirectURI, func(t *testing.T) {
			if w := authorize(redirectURI); w.Code != http.StatusFound {
				t.Errorf("expected 302 for %q, got %d: %s",
					redirectURI, w.Code, strings.TrimSpace(w.Body.String()))
			}
		})
	}

	// Relaxing the port must not relax the host — these are the cases that
	// would turn the fix into an open redirect.
	for _, redirectURI := range []string{
		"http://evil.example.com:3118/callback",
		"http://localhost.evil.com/callback",
		"http://localhost:3118/other",
		"https://localhost:3118/callback",
		"attacker://callback",
	} {
		t.Run("rejected "+redirectURI, func(t *testing.T) {
			if w := authorize(redirectURI); w.Code != http.StatusBadRequest {
				t.Errorf("expected 400 for %q, got %d", redirectURI, w.Code)
			}
		})
	}
}

// A busy resolver says nothing against the client, so the person is told to
// try again and not that it is invalid. The resolver is told who is asking.
func TestAuthorize_BusyResolverAsksToTryAgain(t *testing.T) {
	cimd := &stubCIMD{err: auth.ErrCIMDBusy}
	h := &handler{tokenSvc: authorizeTokenSvc{}, baseURL: "https://mcp.agentrq.com", cimd: cimd}
	req := httptest.NewRequest("GET", "/mcp/oauth2/authorize?client_id="+url.QueryEscape(claudeCodeClientID), nil)
	req.RemoteAddr = "198.51.100.7:4000"
	w := httptest.NewRecorder()
	h.oauthAuthorizeHandler().ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || strings.Contains(w.Body.String(), "invalid_client") {
		t.Errorf("got %d, Retry-After %q: %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	if cimd.caller != "198.51.100.7" {
		t.Errorf("caller = %q, want the peer address", cimd.caller)
	}
}
