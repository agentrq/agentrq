// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

type mockTokenSvc struct {
	auth.TokenService
	lastRegisteredName string
	validCode          string
	validToken         string
}

func (m *mockTokenSvc) ValidateToken(tokenStr string) (*auth.Claims, error) {
	if tokenStr == "valid-auth-cookie" || tokenStr == m.validCode || tokenStr == "valid-refresh-token" {
		return &auth.Claims{
			RegisteredClaims: jwt.RegisteredClaims{
				ID:       "code-" + tokenStr,
				Subject:  monoflake.IDFromBase62("user123").String(),
				Audience: jwt.ClaimStrings{monoflake.ID(monoflake.IDFromBase62("12345").Int64()).String(), "authorization_code"},
			},
		}, nil
	}
	return nil, jwt.ErrSignatureInvalid
}

func (m *mockTokenSvc) ValidateSessionToken(tokenStr string) (*auth.Claims, error) {
	if tokenStr == "valid-auth-cookie" {
		return &auth.Claims{
			RegisteredClaims: jwt.RegisteredClaims{
				Subject:  monoflake.IDFromBase62("user123").String(),
				Audience: jwt.ClaimStrings{auth.ActorHumanAudience},
			},
		}, nil
	}
	return nil, jwt.ErrSignatureInvalid
}

func (m *mockTokenSvc) CreateOAuthCodeToken(userID, workspaceID, codeChallenge string) (string, error) {
	m.validCode = "mocked-code-" + userID + "-" + workspaceID
	return m.validCode, nil
}

func (m *mockTokenSvc) CreateTerminalTicket(userID, sessionID string) (string, error) {
	return "mocked-ticket-" + userID + "-" + sessionID, nil
}

func (m *mockTokenSvc) ValidateTerminalTicket(tokenStr, sessionID string) (*auth.Claims, error) {
	return nil, jwt.ErrSignatureInvalid
}

func (m *mockTokenSvc) CreateBrowserTicket(userID string) (string, error) {
	return "", nil
}

func (m *mockTokenSvc) ValidateBrowserTicket(tokenStr string) (*auth.Claims, error) {
	return nil, jwt.ErrSignatureInvalid
}

func (m *mockTokenSvc) CreateMCPToken(userID, workspaceID, tokenType string) (string, error) {
	m.validToken = "mocked-mcp-" + userID + "-" + workspaceID + "-" + tokenType
	return m.validToken, nil
}

func (m *mockTokenSvc) ValidateClientRegistrationToken(tokenStr string) (*auth.ClientRegistrationClaims, error) {
	return nil, jwt.ErrSignatureInvalid
}

// consentTokens signs consent tokens for real, so the tests exercise the
// binding between the page and the request it was shown for.
var consentTokens = auth.NewTokenService(auth.TokenConfig{APISecret: "consent-test-secret", MCPSecret: "consent-test-secret"})

func (m *mockTokenSvc) CreateOAuthConsentToken(userID string, consent auth.OAuthConsent) (string, error) {
	return consentTokens.CreateOAuthConsentToken(userID, consent)
}

func (m *mockTokenSvc) ValidateOAuthConsentToken(tokenStr, userID string, consent auth.OAuthConsent) error {
	return consentTokens.ValidateOAuthConsentToken(tokenStr, userID, consent)
}

func (m *mockTokenSvc) CreateClientRegistrationToken(redirectURIs []string, clientName string) (string, error) {
	m.lastRegisteredName = clientName
	return "mocked-client-id-" + strings.Join(redirectURIs, ","), nil
}

type mockRepo struct {
	base.Repository
}

func (m *mockRepo) SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error) {
	return model.Workspace{
		UserID: int64(monoflake.IDFromBase62("user123").Int64()),
	}, nil
}

type mockCrud struct {
	crud.Controller
	consents  []entity.RecordOAuthConsentRequest
	redeemed  map[string]bool
	redeemErr error
}

// RedeemOAuthCode spends each code once, as the real one does.
func (c *mockCrud) RedeemOAuthCode(_ context.Context, codeID string) (bool, error) {
	if c.redeemErr != nil || codeID == "" || c.redeemed[codeID] {
		return false, c.redeemErr
	}
	if c.redeemed == nil {
		c.redeemed = map[string]bool{}
	}
	c.redeemed[codeID] = true
	return true, nil
}

func (m *mockCrud) RecordOAuthConsent(ctx context.Context, req entity.RecordOAuthConsentRequest) {
	m.consents = append(m.consents, req)
}

func (m *mockCrud) SystemGetWorkspace(ctx context.Context, id int64) (entity.Workspace, error) {
	return entity.Workspace{
		ID:     id,
		Name:   "Release notes",
		UserID: int64(monoflake.IDFromBase62("user123").Int64()),
	}, nil
}

func (m *mockCrud) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	return true, nil
}

func setupTestRouter() (*http.ServeMux, *mockTokenSvc) {
	mux := http.NewServeMux()
	tokenSvc := &mockTokenSvc{}

	New(Params{
		TokenSvc: tokenSvc,
		Crud:     &mockCrud{},
		BaseURL:  "https://agentrq.com",
		Mux:      mux,
	})

	return mux, tokenSvc
}

func TestOAuthMetadataHandler(t *testing.T) {
	mux, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/mcp/12345/.well-known/oauth-authorization-server", nil)
	req.SetPathValue("workspaceID", "12345")
	req.Host = "12345.mcp.agentrq.com"
	req.Header.Set("X-Forwarded-Proto", "https")

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", w.Code)
	}

	var meta map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
		t.Fatalf("Failed to parse response body: %v", err)
	}

	if meta["issuer"] != "https://12345.mcp.agentrq.com" {
		t.Errorf("Unexpected issuer: %v", meta["issuer"])
	}
}

func TestWorkspaceIDFromSubdomain(t *testing.T) {
	req := httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil)
	// '1j' in base36 is 1*36 + 19 = 55
	req.Host = "1j.mcp.agentrq.com"

	id := workspaceIDFromParam(req)
	if id != 55 {
		t.Errorf("Expected workspace ID 55, got %d", id)
	}
}

func TestOAuthAuthorizeHandler_Unauthenticated(t *testing.T) {
	mux, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/mcp/12345/oauth2/authorize?client_id=test&redirect_uri=https://agentrq.com/callback&state=somestate", nil)
	req.SetPathValue("workspaceID", "12345")
	req.Host = "12345.mcp.agentrq.com"

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("Expected 302 Found, got %d", w.Code)
	}

	// The login page, not a provider's route: it offers GitHub and the root
	// token too, where Google alone left those accounts unable to sign in.
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("Location is not a URL: %v", err)
	}
	if got := loc.Scheme + "://" + loc.Host + loc.Path; got != "https://agentrq.com/login" {
		t.Errorf("Expected the login page, got %s", loc)
	}
	back := "https://12345.mcp.agentrq.com/mcp/12345/oauth2/authorize?client_id=test&redirect_uri=https://agentrq.com/callback&state=somestate"
	if got := loc.Query().Get("redirect_url"); got != back {
		t.Errorf("Expected redirect_url %q, got %q", back, got)
	}
}

func TestOAuthAuthorizeHandler_Authenticated(t *testing.T) {
	mux, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/mcp/12345/oauth2/authorize?client_id=test&redirect_uri=https://agentrq.com/callback&state=somestate", nil)
	req.SetPathValue("workspaceID", "12345")
	req.Host = "12345.mcp.agentrq.com"
	req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})

	w := oauthconsenttest.Allow(mux, req)

	if w.Code != http.StatusFound {
		t.Fatalf("Expected 302 Found, got %d", w.Code)
	}

	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://agentrq.com/callback") {
		t.Errorf("Expected redirect to client redirect_uri, got %s", loc)
	}

	u, _ := url.Parse(loc)
	if u.Query().Get("code") == "" {
		t.Errorf("Expected code in redirect query")
	}
	if u.Query().Get("state") != "somestate" {
		t.Errorf("Expected state=somestate, got %s", u.Query().Get("state"))
	}
}

// The only scope is "mcp", but any other is granted as "mcp" rather than
// refused: clients send defaults such as offline_access without asking.
func TestOAuthAuthorizeHandler_AnUnknownScopeIsStillGranted(t *testing.T) {
	mux, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/mcp/12345/oauth2/authorize?client_id=test&redirect_uri=https://agentrq.com/callback&state=somestate&scope=openid+offline_access", nil)
	req.SetPathValue("workspaceID", "12345")
	req.Host = "12345.mcp.agentrq.com"
	req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})

	w := oauthconsenttest.Allow(mux, req)

	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || loc.Query().Get("code") == "" {
		t.Fatalf("authorize with an unknown scope answered %d at %q, want a code", w.Code, loc)
	}
}

func TestOAuthAuthorizeHandler_OpenRedirect(t *testing.T) {
	mux, _ := setupTestRouter()

	tests := []struct {
		name         string
		redirectURI  string
		expectedCode int
	}{
		{
			name:         "Safe relative redirect",
			redirectURI:  "/callback",
			expectedCode: http.StatusFound,
		},
		{
			name:         "Safe absolute redirect",
			redirectURI:  "https://agentrq.com/callback",
			expectedCode: http.StatusFound,
		},
		{
			name:         "External absolute redirect (blocked)",
			redirectURI:  "https://claude.ai/callback",
			expectedCode: http.StatusBadRequest,
		},
		{
			name:         "Malicious relative redirect //",
			redirectURI:  "//evil.com",
			expectedCode: http.StatusBadRequest,
		},
		{
			name:         "Malicious relative redirect /\\",
			redirectURI:  "/\\evil.com",
			expectedCode: http.StatusBadRequest,
		},
		{
			name:         "HTTP localhost redirect (allowed)",
			redirectURI:  "http://localhost:8080/callback",
			expectedCode: http.StatusFound,
		},
		{
			name:         "HTTP external redirect (blocked)",
			redirectURI:  "http://claude.ai/callback",
			expectedCode: http.StatusBadRequest,
		},
		{
			name: "Host mismatch in absolute redirect (blocked)",

			redirectURI:  "https://other-client.com/callback",
			expectedCode: http.StatusBadRequest,
		},
		{
			name:         "Custom app redirect cursor (allowed)",
			redirectURI:  "cursor://callback",
			expectedCode: http.StatusFound,
		},
		{
			name:         "Custom app redirect vscode (allowed)",
			redirectURI:  "vscode://callback",
			expectedCode: http.StatusFound,
		},
		{
			name:         "Arbitrary custom app redirect zed (allowed)",
			redirectURI:  "zed://callback",
			expectedCode: http.StatusFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/mcp/12345/oauth2/authorize?client_id=test&redirect_uri="+url.QueryEscape(tt.redirectURI), nil)
			req.SetPathValue("workspaceID", "12345")
			req.Host = "12345.mcp.agentrq.com"
			req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})

			w := oauthconsenttest.Allow(mux, req)

			if w.Code != tt.expectedCode {
				t.Errorf("Expected status %d, got %d", tt.expectedCode, w.Code)
			}
		})
	}
}

func TestOAuthTokenHandler(t *testing.T) {
	mux, mockSvc := setupTestRouter()

	// Initial setup of the code so mock token svc recognizes it
	mockSvc.validCode = "mocked-code-user123-ws123"

	formData := url.Values{
		"grant_type": {"authorization_code"},
		"code":       {mockSvc.validCode},
	}

	req := httptest.NewRequest("POST", "/mcp/12345/oauth2/token", strings.NewReader(formData.Encode()))
	req.SetPathValue("workspaceID", "12345")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d: body=%s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response body: %v", err)
	}

	if resp["access_token"] == nil || resp["access_token"] == "" {
		t.Errorf("Expected access_token in response")
	}
	if resp["refresh_token"] == nil || resp["refresh_token"] == "" {
		t.Errorf("Expected refresh_token in response")
	}
	if resp["scope"] != "mcp" {
		t.Errorf("Expected scope mcp in response, got %v", resp["scope"])
	}
}
