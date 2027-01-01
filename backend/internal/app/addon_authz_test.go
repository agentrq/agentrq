// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql/driver"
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

// A stream of a workspace the add-on refuses does not open, and an open one is
// closed once refused.
func TestEventsHandlerAsksTheAddOn(t *testing.T) {
	tokens := newTestTokenService(t)
	var answer atomic.Bool
	checker := authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return answer.Load(), nil }}, 10*time.Millisecond)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokens), tokens, checker))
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

type noAccess struct{ crud.Controller }

func (noAccess) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) { return false, nil }

type noDatabase struct{ crud.Controller }

func (noDatabase) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return false, driver.ErrBadConn
}

// With no database to ask, a stream is not refused: the page tries again.
func TestAStreamWithNoDatabaseIsAnOutage(t *testing.T) {
	tokens := newTestTokenService(t)
	r := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.SetPathValue("id", monoflake.ID(70).String())
	r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, "user-1")})
	w := httptest.NewRecorder()
	eventsHandler(noDatabase{}, eventbus.New(), auth.NewAuthenticator(tokens), tokens).ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "could not reach its database") {
		t.Errorf("answered %d %s", w.Code, w.Body)
	}
}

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
		eventsHandler(noAccess{}, eventbus.New(), auth.NewAuthenticator(tokens), tokens, checker).ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("deciding %v: %d, want %d", checker != nil, w.Code, want)
		}
	}
}
