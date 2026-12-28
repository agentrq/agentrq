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

// A grant names an account alone, so the supervisor's is not given while
// working on another: no page, no code, nothing recorded.
func TestNoSupervisorConsentWhileWorkingOnAnotherAccount(t *testing.T) {
	account := monoflake.ID(9).String()
	for name, authn := range map[string]func(auth.TokenService) auth.Authenticator{
		"on another account": func(s auth.TokenService) auth.Authenticator { return onAccount{auth.NewAuthenticator(s), account} },
		"not allowed there":  func(s auth.TokenService) auth.Authenticator { return refusedAccount{auth.NewAuthenticator(s)} },
	} {
		h, recorder := consentHandler()
		h.authn = authn(h.tokenSvc)
		w := httptest.NewRecorder()
		h.oauthAuthorizeHandler().ServeHTTP(w, supervisorAuthorizeRequest())
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), auth.ErrOwnAccountOnly.Error()) {
			t.Errorf("%s: answered %d %s", name, w.Code, w.Body.String())
		}
		if len(recorder.consents) != 0 {
			t.Errorf("%s: recorded %+v", name, recorder.consents)
		}
	}
}

// refusedAccount is a session on an account its person may not work on.
type refusedAccount struct{ auth.Authenticator }

func (refusedAccount) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrAccountNotAllowed
}
