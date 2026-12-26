// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	if terminalAllowed(nil, nil) != nil {
		t.Error("asked without an add-on")
	}
	var asked []addon.AuthzRequest
	answer := true
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return answer, nil
	}}, 0)
	authn := &identifier{org: 7}
	allowed := terminalAllowed(checker, authn)
	who := auth.Identity{UserID: monoflake.ID(3).String(), Email: "a@example.com"}
	r := httptest.NewRequest(http.MethodGet, "/x", nil)

	watch, err := allowed(r, who, 70, 11)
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
	accounts.email = rootaccount.Email
	if ok, err := ask(t.Context(), rq); !ok || err != nil {
		t.Errorf("root: %v %v", ok, err)
	}
	accounts.err = entity.ErrNotFound
	if ok, err := ask(t.Context(), rq); ok || !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("no account: %v %v", ok, err)
	}
}

// A stream of a workspace the add-on refuses does not open, and an open one is
// closed once refused.
func TestEventsHandlerAsksTheAddOn(t *testing.T) {
	tokens := newTestTokenService(t)
	var answer atomic.Bool
	checker := authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return answer.Load(), nil }}, 10*time.Millisecond)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokens), checker))
	defer srv.Close()
	for _, allowed := range []bool{false, true} {
		answer.Store(allowed)
		resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokens, "user-1"), 3*time.Second)
		if !allowed {
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("a refused stream answered %d", resp.StatusCode)
			}
		} else {
			answer.Store(false)
			if _, err := io.ReadAll(resp.Body); err != nil {
				t.Errorf("the stream was not closed: %v", err)
			}
		}
		resp.Body.Close()
		cancel()
	}
}

func TestBuildAddOnsRefusesOneWithoutItsCheck(t *testing.T) {
	withAddOns(t, addon.AddOn{Name: "iam", Block: "iam", Authorizes: true, Build: probeBuild})
	_, _, err := buildAddOns(addOnsOn(t, "iam"), func(addon.AddOn) (addon.Host, error) { return addon.Host{}, nil })
	if err == nil || !strings.Contains(err.Error(), "go together") {
		t.Errorf("built with %v", err)
	}
}

// The account's stream names no workspace.
func TestStreamQuestion(t *testing.T) {
	if scope, objects := streamQuestion(0); scope != scopeAccountStream || objects != nil {
		t.Errorf("the account's stream is asked as %s %v", scope, objects)
	}
	want := authz.Object{Type: addon.ObjectWorkspace, ID: 7}
	if scope, objects := streamQuestion(7); scope != scopeWorkspaceStream || len(objects) != 1 || objects[0] != want {
		t.Errorf("a workspace's stream is asked as %s %v", scope, objects)
	}
}

type noAccess struct{ crud.Controller }

func (noAccess) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) { return false, nil }

// A workspace the person does not have is a 403 on its stream, and a 404, as
// one refused is, while an add-on decides.
func TestAStreamOfAWorkspaceThatIsNotThere(t *testing.T) {
	tokens := newTestTokenService(t)
	yes := authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return true, nil }}, 0)
	for checker, want := range map[*authz.Checker]int{nil: http.StatusForbidden, yes: http.StatusNotFound} {
		r := httptest.NewRequest(http.MethodGet, "/x", nil)
		r.SetPathValue("id", monoflake.ID(70).String())
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, "user-1")})
		w := httptest.NewRecorder()
		eventsHandler(noAccess{}, eventbus.New(), auth.NewAuthenticator(tokens), checker).ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("deciding %v: %d, want %d", checker != nil, w.Code, want)
		}
	}
}
