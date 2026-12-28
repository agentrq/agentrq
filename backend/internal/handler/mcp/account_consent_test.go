// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// A grant names an account alone, so none is made while working on another:
// nothing is listed, issued or recorded.
func TestNoConsentWhileWorkingOnAnotherAccount(t *testing.T) {
	account := monoflake.ID(9).String()
	for name, authn := range map[string]auth.Authenticator{
		"on another account": onAccount{auth.NewAuthenticator(staticTokens), account},
		"not allowed there":  refusedAccount{auth.NewAuthenticator(staticTokens)},
	} {
		crud := newPickCrud()
		mux := http.NewServeMux()
		New(Params{TokenSvc: staticTokens, Crud: crud, CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com",
			CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: authn})
		for step, w := range map[string]*httptest.ResponseRecorder{
			"the page": serve(mux, staticAuthorize(true)),
			"allowing": oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(pickA)),
		} {
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), auth.ErrOwnAccountOnly.Error()) {
				t.Errorf("%s, %s: answered %d %s", name, step, w.Code, w.Body.String())
			}
		}
		if crud.listedFor != "" || len(crud.consents) != 0 {
			t.Errorf("%s: listed for %q and recorded %+v", name, crud.listedFor, crud.consents)
		}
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
