// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// fakeCatalog records what reaches the catalog, and answers with err.
type fakeCatalog struct {
	called, name string
	user         int64
	err          error
}

func (f *fakeCatalog) catalog() entity.HookCatalog {
	return entity.HookCatalog{Enabled: true, Reachable: true, Entries: []entity.HookCatalogEntry{{
		Name: "pagerduty", Version: "1.0.0", Icon: "data:image/svg+xml;base64,AA==",
		Inputs:     []entity.HookInput{{Name: "secret", Type: "string", Secret: true, Required: true}},
		Events:     []entity.HookEvent{{Name: "incident.triggered"}},
		Setup:      &entity.HookSetup{Vendor: "PagerDuty", Steps: []entity.HookSetupStep{{Text: "Paste the URL.", Copy: "{{url}}"}}},
		ReleaseTag: "pagerduty-v1.0.0", ReleaseURL: "https://dl/pagerduty.wasm",
		Installed: &entity.HookInstalled{HookID: 7, Version: "0.9.0", BuiltIn: true},
	}, {Name: "plain"}}}
}

func (f *fakeCatalog) List(_ context.Context, user int64) (entity.HookCatalog, error) {
	f.called, f.user = "List", user
	return f.catalog(), f.err
}

func (f *fakeCatalog) ListBuiltIns(context.Context) (entity.HookCatalog, error) {
	f.called = "ListBuiltIns"
	return f.catalog(), f.err
}

func (f *fakeCatalog) Install(_ context.Context, user int64, name string) (entity.Hook, error) {
	f.called, f.user, f.name = "Install", user, name
	return entity.Hook{ID: 8, Name: name, Version: "1.0.0", CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC()}, f.err
}

func (f *fakeCatalog) InstallBuiltIn(_ context.Context, name string) (entity.Hook, error) {
	f.called, f.name = "InstallBuiltIn", name
	return entity.Hook{ID: 9, Name: name, BuiltIn: true}, f.err
}

func catalogApp(cat *fakeCatalog) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", hooks: &fakeHooks{}, hookCatalog: cat, basePath: "/base"}
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", userText)
		return c.Next()
	})
	h.router = app.Group("/api/v1")
	h.registerHookCatalogRoutes()
	h.registerAdminRoutes(app)
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(time.Now().Add(time.Minute))}
}

func TestTheHookCatalogRoutes(t *testing.T) {
	cat := &fakeCatalog{}
	app, admin := catalogApp(cat)
	want := `{"enabled":true,"reachable":true,"hooks":[{"name":"pagerduty","version":"1.0.0","description":"","group":"","category":"",` +
		`"icon":"data:image/svg+xml;base64,AA==","inputs":[{"name":"secret","type":"string","secret":true,"required":true}],` +
		`"events":[{"name":"incident.triggered"}],"setup":{"vendor":"PagerDuty","docs":"","steps":[{"text":"Paste the URL.","copy":"{{url}}"}]},` +
		`"docsUrl":"","release":{"tag":"pagerduty-v1.0.0","url":"https://dl/pagerduty.wasm"},` +
		`"installed":{"hookId":"` + monoflake.ID(7).String() + `","version":"0.9.0","builtIn":true,"fromCatalog":false}},` +
		`{"name":"plain","version":"","description":"","group":"","category":"","icon":"","inputs":[],"events":[],"setup":null,"docsUrl":"",` +
		`"release":{"tag":"","url":""},"installed":null}]}`
	for _, r := range []struct {
		method, url string
		header      map[string]string
		called      string
		want        string
	}{
		{http.MethodGet, "/api/v1/hooks/catalog", nil, "List", want},
		{http.MethodGet, "/admin/v1/hooks/catalog", admin, "ListBuiltIns", want},
		{http.MethodPost, "/api/v1/hooks/catalog/pagerduty/install", nil, "Install", `"id":"` + monoflake.ID(8).String() + `","builtIn":false,"name":"pagerduty"`},
		{http.MethodPost, "/admin/v1/hooks/catalog/pagerduty/install", admin, "InstallBuiltIn", `"id":"` + monoflake.ID(9).String() + `","builtIn":true`},
	} {
		cat.called = ""
		status, body := hookRequest(t, app, r.method, r.url, nil, r.header)
		if status != http.StatusOK || cat.called != r.called || !strings.Contains(body, r.want) {
			t.Errorf("%s %s = %d %s, called %q", r.method, r.url, status, body, cat.called)
		}
	}
	if cat.user != 42 || cat.name != "pagerduty" {
		t.Errorf("user %d, name %q", cat.user, cat.name)
	}
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/hooks/catalog", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("the admin catalog without a session = %d", status)
	}
}

func TestTheHookCatalogRoutesAnswerErrors(t *testing.T) {
	cat := &fakeCatalog{err: &entity.HookError{Kind: entity.HookUnavailable, Message: "the hooks catalog could not be read; try again shortly"}}
	app, admin := catalogApp(cat)
	for _, r := range []struct {
		method, url string
		header      map[string]string
	}{
		{http.MethodGet, "/api/v1/hooks/catalog", nil},
		{http.MethodGet, "/admin/v1/hooks/catalog", admin},
		{http.MethodPost, "/api/v1/hooks/catalog/pagerduty/install", nil},
		{http.MethodPost, "/admin/v1/hooks/catalog/pagerduty/install", admin},
	} {
		if status, body := hookRequest(t, app, r.method, r.url, nil, r.header); status != http.StatusBadGateway || !strings.Contains(body, "try again shortly") {
			t.Errorf("%s %s = %d %s", r.method, r.url, status, body)
		}
	}
}

func TestNoHookCatalogRoutesWithoutACatalog(t *testing.T) {
	app := fiber.New()
	h := &handler{router: app.Group("/api/v1"), rootToken: "s3cret", hooks: &fakeHooks{}}
	h.registerHookCatalogRoutes()
	h.registerAdminRoutes(app)
	if status, _ := hookRequest(t, app, http.MethodGet, "/api/v1/hooks/catalog", nil, nil); status != http.StatusNotFound {
		t.Fatalf("GET /hooks/catalog = %d, want 404", status)
	}
	auth := map[string]string{"Authorization": "Bearer " + h.adminToken(time.Now().Add(time.Minute))}
	// 405 there: /admin/v1/hooks/:id takes other methods.
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/hooks/catalog", nil, auth); status != http.StatusMethodNotAllowed {
		t.Fatalf("GET /admin/v1/hooks/catalog = %d, want 405", status)
	}
}
