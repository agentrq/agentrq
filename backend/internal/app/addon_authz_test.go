// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// A second add-on that decides what a person may do is refused by name.
func TestOneAddOnDecides(t *testing.T) {
	withAddOns(t,
		addon.AddOn{Name: "iam", Block: "iam", Authorizes: true, Build: probeBuild},
		addon.AddOn{Name: "roles", Block: "roles", Authorizes: true, Build: probeBuild},
		addon.AddOn{Name: "teams", Block: "teams", Build: probeBuild})
	if err := checkAddOns(addOnsOn(t, "iam", "teams")); err != nil {
		t.Error(err)
	}
	err := checkAddOns(addOnsOn(t, "iam", "roles"))
	if err == nil || !strings.Contains(err.Error(), "add-on roles: iam already decides") {
		t.Errorf("two of them: %v", err)
	}
}

func TestCheckAddOnAuthz(t *testing.T) {
	running := &addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return true, nil }}
	for name, tc := range map[string]struct {
		says  bool
		authz *addon.Authz
		want  string
	}{
		"neither":    {false, nil, ""},
		"both":       {true, running, ""},
		"not said":   {false, running, "go together"},
		"none given": {true, nil, "go together"},
		"no check":   {true, &addon.Authz{}, "needs Check"},
	} {
		err := checkAddOnAuthz(addon.AddOn{Name: "iam", Authorizes: tc.says}, tc.authz)
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if addOnAuthz([]builtAddOn{{name: "teams"}}) != nil {
		t.Error("an add-on that decides, of none")
	}
	if addOnAuthz([]builtAddOn{{name: "teams"}, {name: "iam", parts: addon.Parts{Authz: running}}}) != running {
		t.Error("the add-on's check is not taken")
	}
}

type accountsFake struct {
	email string
	err   error
}

func (a accountsFake) FindUserByID(context.Context, int64) (entity.User, error) {
	return entity.User{Email: a.email}, a.err
}

// identifier answers who the person is, in organization org.
type identifier struct {
	auth.Authenticator
	org int64
	err error
}

func (i *identifier) Identify(_ context.Context, who auth.Identity) (auth.Identity, error) {
	who.OrganizationID = i.org
	return who, i.err
}

func TestTerminalAllowed(t *testing.T) {
	if terminalAllowed(nil, nil, nil) != nil {
		t.Error("asked without an add-on")
	}
	var asked []addon.AuthzRequest
	answer := true
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return answer, nil
	}}, 0)
	accounts := &accountsFake{email: "a@example.com"}
	authn := &identifier{org: 7}
	allowed := terminalAllowed(checker, authn, accounts)
	r := httptest.NewRequest(http.MethodGet, "/x", nil)

	watch, err := allowed(r, 3, 70, 11)
	if err != nil || watch == nil {
		t.Fatalf("a yes: %v", err)
	}
	want := addon.AuthzRequest{UserID: 3, OrganizationID: 7, Scope: scopeTerminal, ObjectType: addon.ObjectWorkspace, ObjectID: 70}
	if len(asked) != 2 || asked[0] != want || asked[1].ObjectType != addon.ObjectMachine || asked[1].ObjectID != 11 {
		t.Errorf("asked %+v", asked)
	}
	also := make(chan struct{})
	close(also)
	<-watch(t.Context(), also)

	// An open one is asked with the organization they are in by then.
	asked, authn.org = nil, 8
	if _, err := allowed(r, 3, 70, 11); err != nil || asked[0].OrganizationID != 8 {
		t.Errorf("moved: %v %+v", err, asked)
	}
	answer = false
	if _, err := allowed(r, 3, 70, 11); !errors.Is(err, authz.ErrForbidden) {
		t.Errorf("a no: %v", err)
	}
	authn.err = auth.ErrUnavailable
	if _, err := allowed(r, 3, 70, 11); !errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("who the person is, unanswered: %v", err)
	}
	// One kept out is answered as such, not as a question unanswered.
	authn.err = addon.ErrNotSignedIn
	if _, err := allowed(r, 3, 70, 11); !errors.Is(err, addon.ErrNotSignedIn) || errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("kept out: %v", err)
	}
	accounts.err = entity.ErrNotFound
	if _, err := allowed(r, 3, 70, 11); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no account: %v", err)
	}
}

func TestShareAllowed(t *testing.T) {
	if shareAllowed(nil, nil, nil) != nil {
		t.Error("asked without an add-on")
	}
	var asked []addon.AuthzRequest
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return false, nil
	}}, 0)
	accounts := &accountsFake{email: "a@example.com"}
	allowed := shareAllowed(checker, &identifier{org: 7}, accounts)
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	want := addon.AuthzRequest{UserID: 3, OrganizationID: 7, Scope: "workspace_site:share", ObjectType: addon.ObjectWorkspace, ObjectID: 70}
	if err := allowed(t.Context(), r, 3, 70); !errors.Is(err, authz.ErrForbidden) || len(asked) != 1 || asked[0] != want {
		t.Errorf("a no: %v, asked %+v", err, asked)
	}
	accounts.err = entity.ErrNotFound
	if err := allowed(t.Context(), r, 3, 70); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no account: %v", err)
	}
}

func TestHostAuthorize(t *testing.T) {
	var checker *authz.Checker
	accounts := &accountsFake{}
	ask := hostAuthorize(func() *authz.Checker { return checker }, func() userFinder { return accounts })
	rq := addon.AuthzRequest{UserID: monoflake.ID(3).Int64(), Scope: "a:read"}
	if ok, err := ask(t.Context(), rq); !ok || err != nil {
		t.Errorf("without an add-on: %v %v", ok, err)
	}
	checker = authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)
	if ok, err := ask(t.Context(), rq); ok || err != nil {
		t.Errorf("a no: %v %v", ok, err)
	}
	accounts.email = auth.RootEmail
	if ok, err := ask(t.Context(), rq); !ok || err != nil {
		t.Errorf("root: %v %v", ok, err)
	}
	accounts.err = entity.ErrNotFound
	if ok, err := ask(t.Context(), rq); ok || !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no account: %v %v", ok, err)
	}
}
