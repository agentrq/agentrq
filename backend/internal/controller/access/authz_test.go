// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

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
	if TerminalAllowed(nil, nil) != nil {
		t.Error("asked without an add-on")
	}
	var asked []addon.AuthzRequest
	answer := true
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return answer, nil
	}}, 0)
	authn := &identifier{org: 7}
	allowed := TerminalAllowed(checker, authn)
	who := auth.Identity{PersonID: monoflake.ID(3).String(), Email: "a@example.com"}
	r := httptest.NewRequest(http.MethodGet, "/x", nil)

	watch, err := allowed(r, who, 70, 11)
	if err != nil || watch == nil {
		t.Fatalf("a yes: %v", err)
	}
	want := addon.AuthzRequest{UserID: 3, AccountID: 3, OrganizationID: 7, Scope: scopeTerminal, ObjectType: addon.ObjectWorkspace, ObjectID: 70}
	if len(asked) != 2 || asked[0] != want || asked[1].ObjectType != addon.ObjectMachine || asked[1].ObjectID != 11 {
		t.Errorf("asked %+v", asked)
	}
	also := make(chan struct{})
	close(also)
	<-watch(t.Context(), also)

	// An open one is asked with the organization they are in by then.
	asked, authn.org = nil, 8
	if _, err := allowed(r, who, 70, 11); err != nil || asked[0].OrganizationID != 8 {
		t.Errorf("moved: %v %+v", err, asked)
	}
	answer = false
	if _, err := allowed(r, who, 70, 11); !errors.Is(err, authz.ErrForbidden) {
		t.Errorf("a no: %v", err)
	}
	authn.err = auth.ErrUnavailable
	if _, err := allowed(r, who, 70, 11); !errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("who the person is, unanswered: %v", err)
	}
	// One kept out is answered as such, not as a question unanswered.
	authn.err = addon.ErrNotSignedIn
	if _, err := allowed(r, who, 70, 11); !errors.Is(err, addon.ErrNotSignedIn) || errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("kept out: %v", err)
	}
}

func TestShareAllowed(t *testing.T) {
	if ShareAllowed(nil, nil, nil) != nil {
		t.Error("asked without an add-on")
	}
	var asked []addon.AuthzRequest
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return false, nil
	}}, 0)
	accounts := &accountsFake{email: "a@example.com"}
	allowed := ShareAllowed(checker, &identifier{org: 7}, accounts)
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	want := addon.AuthzRequest{UserID: 3, AccountID: 3, OrganizationID: 7, Scope: "workspace_site:share", ObjectType: addon.ObjectWorkspace, ObjectID: 70}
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
	ask := HostAuthorize(func() *authz.Checker { return checker }, func() Accounts { return accounts })
	rq := addon.AuthzRequest{UserID: monoflake.ID(3).Int64(), Scope: "a:read"}
	if ok, err := ask(t.Context(), rq); !ok || err != nil {
		t.Errorf("without an add-on: %v %v", ok, err)
	}
	checker = authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)
	if ok, err := ask(t.Context(), rq); ok || err != nil {
		t.Errorf("a no: %v %v", ok, err)
	}
	accounts.email = rootaccount.Email
	if ok, err := ask(t.Context(), rq); !ok || err != nil {
		t.Errorf("root: %v %v", ok, err)
	}
	accounts.err = entity.ErrNotFound
	if ok, err := ask(t.Context(), rq); ok || !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no account: %v %v", ok, err)
	}
}

// The account's stream names no workspace.
func TestStreamQuestion(t *testing.T) {
	if scope, objects := StreamQuestion(0); scope != scopeAccountStream || objects != nil {
		t.Errorf("the account's stream is asked as %s %v", scope, objects)
	}
	want := authz.Object{Type: addon.ObjectWorkspace, ID: 7}
	if scope, objects := StreamQuestion(7); scope != scopeWorkspaceStream || len(objects) != 1 || objects[0] != want {
		t.Errorf("a workspace's stream is asked as %s %v", scope, objects)
	}
}

// What opening a terminal is asked, of a person with no request to read.
func TestTerminalStillAllowed(t *testing.T) {
	if TerminalStillAllowed(nil, nil, nil) != nil {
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
	allowed := TerminalStillAllowed(checker, authn, accounts)

	if err := allowed(t.Context(), 3, 3, 70, 11); err != nil {
		t.Fatalf("a yes: %v", err)
	}
	want := addon.AuthzRequest{UserID: 3, AccountID: 3, OrganizationID: 7, Scope: scopeTerminal, ObjectType: addon.ObjectWorkspace, ObjectID: 70}
	if len(asked) != 2 || asked[0] != want || asked[1].ObjectType != addon.ObjectMachine || asked[1].ObjectID != 11 {
		t.Errorf("asked %+v", asked)
	}
	answer, authn.org = false, 8
	if err := allowed(t.Context(), 3, 3, 70, 11); !errors.Is(err, authz.ErrForbidden) {
		t.Errorf("a no: %v", err)
	}
	authn.err = auth.ErrUnavailable
	if err := allowed(t.Context(), 3, 3, 70, 11); !errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("who the person is, unanswered: %v", err)
	}
	authn.err = addon.ErrNotSignedIn
	if err := allowed(t.Context(), 3, 3, 70, 11); !errors.Is(err, addon.ErrNotSignedIn) || errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("kept out: %v", err)
	}
	accounts.err = errors.New("no database")
	if err := allowed(t.Context(), 3, 3, 70, 11); !errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("account unread: %v", err)
	}
	accounts.err = entity.ErrNotFound
	if err := allowed(t.Context(), 3, 3, 70, 11); !errors.Is(err, entity.ErrNotFound) || errors.Is(err, authz.ErrUnavailable) {
		t.Errorf("no account: %v", err)
	}
}
