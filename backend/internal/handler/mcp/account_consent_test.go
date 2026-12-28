// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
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

// A grant made while working on another account lists and grants that
// account's workspaces, and its code names the person.
func TestAGrantOnAnotherAccountIsThatAccounts(t *testing.T) {
	account := monoflake.ID(9).String()
	crud := newPickCrud()
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: crud, CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com",
		CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: onAccount{auth.NewAuthenticator(staticTokens), account}})
	w := oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(pickA))
	to, err := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || err != nil || to.Query().Get("code") == "" {
		t.Fatalf("answered %d %s %v", w.Code, w.Body.String(), err)
	}
	if crud.listedFor != account || len(crud.consents) != 1 || crud.consents[0].UserID != 9 {
		t.Errorf("listed for %q and recorded %+v", crud.listedFor, crud.consents)
	}
	// Not the account's own: it ends with the person's membership.
	if claims, err := staticTokens.ValidateToken(to.Query().Get("code")); err == nil {
		t.Errorf("the code reads as the account's own: %+v", claims)
	}
}

// Nothing is listed or granted on an account the person may not work on.
func TestNoConsentOnAnAccountNotAllowed(t *testing.T) {
	crud := newPickCrud()
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: crud, CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com",
		CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: refusedAccount{auth.NewAuthenticator(staticTokens)}})
	for step, w := range map[string]*httptest.ResponseRecorder{
		"the page": serve(mux, staticAuthorize(true)),
		"allowing": oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(pickA)),
	} {
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), auth.ErrAccountNotAllowed.Error()) {
			t.Errorf("%s: answered %d %s", step, w.Code, w.Body.String())
		}
	}
	if crud.listedFor != "" || len(crud.consents) != 0 {
		t.Errorf("listed for %q and recorded %+v", crud.listedFor, crud.consents)
	}
}

// refusedAccount is a session on an account its person may not work on.
type refusedAccount struct{ auth.Authenticator }

func (refusedAccount) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrAccountNotAllowed
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// The consent page names an account that is not the person's own.
func (*pickCrud) FindUserByID(context.Context, int64) (entity.User, error) {
	return entity.User{Email: "owner@example.com"}, nil
}
