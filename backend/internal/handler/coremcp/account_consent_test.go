// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"

	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// onAccount signs a person in who works on another account than their own.
type onAccount struct {
	auth.Authenticator
	account string
}

func (o onAccount) Authenticate(ctx context.Context, token string) (auth.Identity, error) {
	who, err := o.Authenticator.Authenticate(ctx, token)
	who.Account = o.account
	return who, err
}

// codeFor records whose account a code is issued for.
type codeFor struct {
	authorizeTokenSvc
	account *string
}

func (c codeFor) CreateOAuthCodeToken(userID, _, _ string) (string, error) {
	*c.account = userID
	return "code-token", nil
}

// The supervisor's grant is the account's: its code and its count.
func TestAuthorizeGivesTheAccountAPersonWorksOn(t *testing.T) {
	account := monoflake.ID(9).String()
	var issuedFor string
	recorder := &consentRecorder{}
	tokens := codeFor{account: &issuedFor}
	h := &handler{crud: recorder, tokenSvc: tokens, authn: onAccount{auth.NewAuthenticator(tokens), account},
		baseURL: "https://mcp.agentrq.com", cimd: &stubCIMD{}}
	q := url.Values{"client_id": {"registered-client"}, "redirect_uri": {"http://localhost/callback"},
		"state": {"s"}, "code_challenge": {"0NaoYO97xvCieUzBNq5AbkQuWRqFS12KVo_FHqxCJ1w"}, "code_challenge_method": {"S256"}}
	req := httptest.NewRequest(http.MethodGet, "/mcp/oauth2/authorize?"+q.Encode(), nil)
	req.Host = "mcp.agentrq.com"
	req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})

	if w := oauthconsenttest.AllowAs(h.oauthAuthorizeHandler(), req, levelReadWrite); w.Code != http.StatusFound {
		t.Fatalf("authorize answered %d: %s", w.Code, w.Body.String())
	}
	if issuedFor != account {
		t.Errorf("the code is for %q, want the account", issuedFor)
	}
	if len(recorder.consents) != 1 || recorder.consents[0].UserID != 9 {
		t.Errorf("recorded %+v, want the account's", recorder.consents)
	}
}

// A refusal is audited as the person's, not the account's.
func TestARefusedConsentOnAnotherAccountIsThePersons(t *testing.T) {
	audit.ResetRefusalLimits()
	old := zlog.Logger
	var logged bytes.Buffer
	zlog.Logger = zerolog.New(&logged)
	t.Cleanup(func() { zlog.Logger = old })
	account := monoflake.ID(9).String()
	h, _ := consentHandler()
	h.authn = onAccount{auth.NewAuthenticator(h.tokenSvc), account}
	h.authz = authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)
	who, err := h.authn.Authenticate(t.Context(), "valid-auth-cookie")
	if err != nil || who.PersonID == account {
		t.Fatalf("signed in as %+v (%v)", who, err)
	}

	w := httptest.NewRecorder()
	h.oauthAuthorizeHandler().ServeHTTP(w, supervisorAuthorizeRequest())
	if w.Code != http.StatusForbidden || !strings.Contains(logged.String(), `"user_id":"`+who.PersonID+`"`) || strings.Contains(logged.String(), account) {
		t.Errorf("answered %d and logged %s, want the person", w.Code, logged.String())
	}
}
