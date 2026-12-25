// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// call sends method path, signed by auth unless it is nil, and answers the
// status and body.
func call(t *testing.T, app *fiber.App, auth clusterauth.Service, method, path, account string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if auth != nil {
		for k, v := range auth.Sign(context.Background(), method, path, account, nil) {
			req.Header[k] = v
		}
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

// Members answers the list in force and the one waiting, with the
// database's clock, and only to a signed call.
func TestMembersAnswersCurrentAndNext(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:0"})
	now := time.Date(2026, 12, 14, 21, 0, 0, 123456789, time.FixedZone("x", 3600))
	list := func(epoch int64, at time.Time, ids ...string) *entity.ClusterMemberList {
		l := &entity.ClusterMemberList{Epoch: epoch, EffectiveAt: at}
		for _, id := range ids {
			l.Members = append(l.Members, entity.ClusterMember{ID: id, UpstreamAddr: id + ":8080", InternalAddr: id + ":9090"})
		}
		return l
	}
	answer := entity.ClusterMembers{Now: now, Current: list(4, now.Add(-time.Second), "a", "b"), Next: list(5, now.Add(4*time.Second), "a")}
	var fail error
	app := fiber.New()
	_, routes := New(Params{Router: app, Auth: auth, InstanceID: "a"})
	Members(routes, func(context.Context) (entity.ClusterMembers, error) { return answer, fail }, nil)

	code, body := call(t, app, auth, http.MethodGet, MembersPath, "")
	want := `{"now":"2026-12-14T20:00:00.123456789Z",` +
		`"current":{"epoch":4,"effectiveAt":"2026-12-14T19:59:59.123456789Z","members":[{"id":"a","upstreamAddr":"a:8080","internalAddr":"a:9090"},{"id":"b","upstreamAddr":"b:8080","internalAddr":"b:9090"}]},` +
		`"next":{"epoch":5,"effectiveAt":"2026-12-14T20:00:04.123456789Z","members":[{"id":"a","upstreamAddr":"a:8080","internalAddr":"a:9090"}]}}`
	if code != http.StatusOK || body != want {
		t.Errorf("members = %d %s", code, body)
	}

	answer = entity.ClusterMembers{Now: now, Current: &entity.ClusterMemberList{Epoch: 1, EffectiveAt: now}}
	if code, body := call(t, app, auth, http.MethodGet, MembersPath, ""); code != http.StatusOK ||
		body != `{"now":"2026-12-14T20:00:00.123456789Z","current":{"epoch":1,"effectiveAt":"2026-12-14T20:00:00.123456789Z","members":[]},"next":null}` {
		t.Errorf("no next = %d %s", code, body)
	}

	answer = entity.ClusterMembers{Now: now}
	if code, body := call(t, app, auth, http.MethodGet, MembersPath, ""); code != http.StatusOK ||
		body != `{"now":"2026-12-14T20:00:00.123456789Z","current":null,"next":null}` {
		t.Errorf("no list yet = %d %s", code, body)
	}

	fail = errors.New("database down")
	if code, body := call(t, app, auth, http.MethodGet, MembersPath, ""); code != http.StatusServiceUnavailable || body != `{"error":"cluster_members_unavailable"}` {
		t.Errorf("unreadable = %d %s", code, body)
	}

	other := clusterauth.New(clusterauth.Params{Secret: "another-secret-entirely-0123456789abcd", From: "proxy:0"})
	if code, body := call(t, app, other, http.MethodGet, MembersPath, ""); code != http.StatusUnauthorized || body != "" {
		t.Errorf("wrongly signed = %d %s", code, body)
	}
	if code, _ := call(t, app, nil, http.MethodGet, MembersPath, ""); code != http.StatusBadRequest {
		t.Errorf("unsigned = %d", code)
	}
}

// Without Members there is no route.
func TestNoMembersRouteWithoutMembers(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:0"})
	app := newInternalApp(auth, nil)
	if code, _ := call(t, app, auth, http.MethodGet, MembersPath, ""); code != http.StatusNotFound {
		t.Errorf("members = %d", code)
	}
}

// Fenced, the instance answers ping, members, the Slack lookup and release,
// and refuses every other route: any other is an owner's work.
func TestAFencedInstanceRefusesOwnerOnlyWork(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:0"})
	fenced := true
	worked := 0
	app := fiber.New()
	_, routes := New(Params{
		Router: app, Auth: auth, InstanceID: "a",
		Release: func(context.Context, int64) (int, int) { return 0, 0 },
		Fenced:  func() bool { return fenced },
	})
	// An owner's work, as a later route would be.
	routes.Post("/work", func(c fiber.Ctx) error { worked++; return c.SendStatus(http.StatusNoContent) })
	Members(routes, func(context.Context) (entity.ClusterMembers, error) { return entity.ClusterMembers{}, nil }, nil)

	for _, path := range []string{Prefix + "/ping", MembersPath} {
		if code, _ := call(t, app, auth, http.MethodGet, path, ""); code != http.StatusOK {
			t.Errorf("fenced %s = %d", path, code)
		}
	}
	if code, _ := call(t, app, auth, http.MethodPost, Prefix+"/accounts/42/release", "42"); code != http.StatusOK {
		t.Errorf("fenced release = %d", code)
	}
	// The Slack lookup any instance answers passes the fence: here no route
	// serves it, so it is not found rather than refused.
	if code, _ := call(t, app, auth, http.MethodPost, SlackAccountPath, ""); code != http.StatusNotFound {
		t.Errorf("fenced slack lookup = %d", code)
	}
	if code, body := call(t, app, auth, http.MethodPost, Prefix+"/work", "42"); code != http.StatusServiceUnavailable || body != `{"error":"cluster_fenced"}` {
		t.Errorf("fenced work = %d %s", code, body)
	}
	if worked != 0 {
		t.Errorf("fenced: worked %d", worked)
	}

	// Unfenced, the same call reaches its route.
	fenced = false
	if code, _ := call(t, app, auth, http.MethodPost, Prefix+"/work", "42"); code != http.StatusNoContent || worked != 1 {
		t.Errorf("unfenced work = %d, worked %d", code, worked)
	}
	// An unsigned call is refused before the fence is asked.
	fenced = true
	if code, _ := call(t, app, nil, http.MethodPost, Prefix+"/work", "42"); code != http.StatusBadRequest {
		t.Errorf("unsigned while fenced = %d", code)
	}
}

// The accounts that got a new id are named beside the lists, before any list
// is in force too; with none, the field is not there (above).
func TestMembersNamesTheMovedAccounts(t *testing.T) {
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-test-secret-0123456789ab", From: "proxy:0"})
	app := fiber.New()
	_, routes := New(Params{Router: app, Auth: auth, InstanceID: "a"})
	now := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC)
	Members(routes, func(context.Context) (entity.ClusterMembers, error) { return entity.ClusterMembers{Now: now}, nil },
		[]entity.FormerAccount{{Former: 482467435371298817, Account: 1}})
	want := `{"now":"2026-12-14T21:00:00Z","current":null,"next":null,"formerAccounts":[{"former":"482467435371298817","account":"1"}]}`
	if code, body := call(t, app, auth, http.MethodGet, MembersPath, ""); code != http.StatusOK || body != want {
		t.Errorf("members = %d %s", code, body)
	}
}
