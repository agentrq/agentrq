// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// No app gets in without the add-on that keeps what it was allowed, or the one
// that holds it to that.
func TestNoAppWithoutBothAddOns(t *testing.T) {
	checker := authz.New(&addon.Authz{}, 0)
	with := wholeAuthn()
	with.Apps = &addon.Apps{}
	for name, tc := range map[string]struct {
		a       *addon.Authn
		checker *authz.Checker
	}{"no add-on": {nil, checker}, "one without apps": {wholeAuthn(), checker}, "nobody decides": {with, nil}} {
		if apps, who := NewApps(tc.a, tc.checker, nil, anyUser{}); apps != nil || who != nil {
			t.Errorf("%s: an app gets in", name)
		}
	}
}

func TestAnAppIsThePersonWhoLetItIn(t *testing.T) {
	app := addon.App{ID: 9, UserID: 3, AccountID: 3, Scopes: []string{"task:read"}, WorkspaceIDs: []int64{7}}
	var appErr, personErr, readErr error
	holds := addon.NewAppToken(3, "s")
	a := wholeAuthn()
	a.Authenticate = func(context.Context, string) (addon.Identity, error) {
		return addon.Identity{UserID: 3, OrganizationID: 77}, personErr
	}
	a.WorksOn = func(_ context.Context, _, account int64) (bool, error) { return account == 4, nil }
	a.Apps = &addon.Apps{Authenticate: func(_ context.Context, token string) (addon.App, error) {
		if token != holds {
			t.Errorf("asked about %q", token)
		}
		return app, appErr
	}}
	ask := func() (auth.Identity, error) {
		apps, who := NewApps(a, authz.New(&addon.Authz{}, 0), NewAuthenticator(newTestTokenService(t), a, 0), anyUser{err: readErr})
		if apps != a.Apps {
			t.Fatal("not the add-on's")
		}
		return who(context.Background(), holds)
	}

	who, err := ask()
	if err != nil || who.PersonID != monoflake.ID(3).String() || who.AccountID() != who.PersonID || who.OrganizationID != 77 || who.App == nil || who.App.ID != 9 {
		t.Errorf("it is %+v, %v", who, err)
	}
	app.AccountID = 4
	if _, err = ask(); !errors.Is(err, addon.ErrNotSignedIn) {
		t.Errorf("with a token that names another account: %v", err)
	}
	holds = addon.NewAppToken(4, "s")
	if who, err = ask(); err != nil || who.AccountID() != monoflake.ID(4).String() {
		t.Errorf("on another account it is %+v, %v", who, err)
	}
	app.AccountID, holds = 5, addon.NewAppToken(5, "s")
	if _, err = ask(); !errors.Is(err, auth.ErrAccountNotAllowed) {
		t.Errorf("on an account they left: %v", err)
	}
	app.AccountID = 3

	for name, tc := range map[string]struct {
		app, person, read error
		user              int64
		want              error
	}{
		"a token that does not hold": {addon.ErrNotSignedIn, nil, nil, 3, addon.ErrNotSignedIn},
		"no answer":                  {errors.New("down"), nil, nil, 3, auth.ErrUnavailable},
		"a person kept out":          {nil, addon.ErrNotSignedIn, nil, 3, addon.ErrNotSignedIn},
		"a person deleted":           {nil, nil, entity.ErrNotFound, 3, addon.ErrNotSignedIn},
		"a person not read":          {nil, nil, errors.New("down"), 3, auth.ErrUnavailable},
		"root":                       {nil, nil, nil, rootaccount.ID, addon.ErrNotSignedIn},
	} {
		appErr, personErr, readErr, app.UserID, app.AccountID = tc.app, tc.person, tc.read, tc.user, tc.user
		holds = addon.NewAppToken(tc.user, "s")
		if who, err := ask(); !errors.Is(err, tc.want) {
			t.Errorf("%s: %+v, %v; want %v", name, who, err, tc.want)
		}
	}
}
