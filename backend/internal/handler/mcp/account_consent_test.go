// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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
	who.Account, who.Email = o.account, "person@example.com"
	return who, err
}

type accountCrud struct {
	*pickCrud
	checkedFor []string
}

func (c *accountCrud) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	c.checkedFor = append(c.checkedFor, userID)
	return c.pickCrud.CheckWorkspaceAccess(ctx, id, userID)
}

// The person is shown and asked; the workspaces offered, the code and its
// count are the account's.
func TestConsentGivesAccessToTheAccountAPersonWorksOn(t *testing.T) {
	account := monoflake.ID(9).String()
	crud := &accountCrud{pickCrud: newPickCrud()}
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: crud, CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com",
		CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: onAccount{auth.NewAuthenticator(staticTokens), account}})

	page := httptest.NewRecorder()
	mux.ServeHTTP(page, staticAuthorize(true))
	if !strings.Contains(page.Body.String(), "person@example.com") || crud.listedFor != account {
		t.Errorf("listed the workspaces of %q, want the account's, shown to the person", crud.listedFor)
	}

	claims, err := staticTokens.ValidateToken(pickedCode(t, mux, pickA))
	if err != nil || claims.Subject != account {
		t.Fatalf("the code is for %+v (%v), want the account", claims, err)
	}
	if len(crud.checkedFor) != 1 || crud.checkedFor[0] != account {
		t.Errorf("access checked for %v, want the account", crud.checkedFor)
	}
	if len(crud.consents) != 1 || crud.consents[0] != (entity.RecordOAuthConsentRequest{UserID: 9, WorkspaceID: pickA, Allowed: true}) {
		t.Errorf("recorded %+v", crud.consents)
	}
}

// A workspace refused is audited as the person's, not the account's.
func TestARefusedWorkspaceOnAnotherAccountIsThePersons(t *testing.T) {
	audit.ResetRefusalLimits()
	old := zlog.Logger
	var logged bytes.Buffer
	zlog.Logger = zerolog.New(&logged)
	t.Cleanup(func() { zlog.Logger = old })
	account := monoflake.ID(9).String()
	authn := onAccount{auth.NewAuthenticator(staticTokens), account}
	who, err := authn.Authenticate(t.Context(), "valid-auth-cookie")
	if err != nil || who.PersonID == account {
		t.Fatalf("signed in as %+v (%v)", who, err)
	}
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: newPickCrud(), CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com",
		CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: authn,
		Authz: authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)})

	w := oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(pickA))
	refused := ""
	for _, line := range strings.Split(logged.String(), "\n") {
		if strings.Contains(line, scopeWorkspaceToken) {
			refused = line
		}
	}
	if w.Code != http.StatusNotFound || !strings.Contains(refused, `"user_id":"`+who.PersonID+`"`) {
		t.Errorf("answered %d and logged %q, want the person", w.Code, refused)
	}
}
