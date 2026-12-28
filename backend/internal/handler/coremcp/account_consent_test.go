// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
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

// codesFor keeps who each code was made for.
type codesFor struct {
	auth.TokenService
	made *[]string
}

func (c codesFor) CreateOAuthCodeToken(userID string, by auth.Member, _, _ string) (string, error) {
	*c.made = append(*c.made, userID+" by "+string(by))
	return "code-token", nil
}

// A grant made while working on another account is that account's, and names
// the person it was made by.
func TestASupervisorGrantOnAnotherAccountNamesThePerson(t *testing.T) {
	account := monoflake.ID(9).String()
	h, recorder := consentHandler()
	var made []string
	h.authn = onAccount{auth.NewAuthenticator(h.tokenSvc), account}
	h.tokenSvc = codesFor{h.tokenSvc, &made}
	w := oauthconsenttest.Allow(h.oauthAuthorizeHandler(), supervisorAuthorizeRequest())
	if w.Code != http.StatusFound || len(made) != 1 || made[0] != account+" by user-1" || len(recorder.consents) != 1 {
		t.Errorf("answered %d %s, codes %q, recorded %+v", w.Code, w.Body.String(), made, recorder.consents)
	}
}

// Nothing is granted on an account the person may not work on.
func TestNoSupervisorConsentOnAnAccountNotAllowed(t *testing.T) {
	h, recorder := consentHandler()
	h.authn = refusedAccount{auth.NewAuthenticator(h.tokenSvc)}
	w := httptest.NewRecorder()
	h.oauthAuthorizeHandler().ServeHTTP(w, supervisorAuthorizeRequest())
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), auth.ErrAccountNotAllowed.Error()) {
		t.Errorf("answered %d %s", w.Code, w.Body.String())
	}
	if len(recorder.consents) != 0 {
		t.Errorf("recorded %+v", recorder.consents)
	}
}

// refusedAccount is a session on an account its person may not work on.
type refusedAccount struct{ auth.Authenticator }

func (refusedAccount) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrAccountNotAllowed
}

// The consent page names an account that is not the person's own.
func (*consentRecorder) FindUserByID(context.Context, int64) (entity.User, error) {
	return entity.User{Email: "owner@example.com"}, nil
}
