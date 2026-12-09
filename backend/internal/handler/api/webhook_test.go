// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webhookctrl "github.com/agentrq/agentrq/backend/internal/controller/webhook"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// fakeWebhooks records what reaches the controller and answers with err.
type fakeWebhooks struct {
	webhookctrl.Controller
	err                              error
	called                           string
	user, ws, id, before, deliveryID int64
	limit                            int
	req                              entity.WebhookRequest
}

func (f *fakeWebhooks) note(called string, user, ws, id int64) {
	f.called, f.user, f.ws, f.id = called, user, ws, id
}

func (f *fakeWebhooks) hook() entity.Webhook {
	return entity.Webhook{ID: 9, WorkspaceID: 5, URL: "https://x.test/h", Events: []string{"*"}}
}

func (f *fakeWebhooks) delivery() entity.WebhookDelivery {
	return entity.WebhookDelivery{ID: 11, MessageID: "msg_1", EventType: "webhook.tested", Payload: `{}`, Status: "pending"}
}

func (f *fakeWebhooks) EventTypes() []entity.WebhookEventType {
	f.called = "EventTypes"
	return []entity.WebhookEventType{{Type: "task.created", Description: "d"}}
}

func (f *fakeWebhooks) List(_ context.Context, user, ws int64) ([]entity.Webhook, error) {
	f.note("List", user, ws, 0)
	return []entity.Webhook{f.hook()}, f.err
}

func (f *fakeWebhooks) Get(_ context.Context, user, ws, id int64) (entity.Webhook, error) {
	f.note("Get", user, ws, id)
	return f.hook(), f.err
}

func (f *fakeWebhooks) Create(_ context.Context, user, ws int64, req entity.WebhookRequest) (entity.Webhook, error) {
	f.note("Create", user, ws, 0)
	f.req = req
	w := f.hook()
	w.Secret = "whsec_new"
	return w, f.err
}

func (f *fakeWebhooks) Update(_ context.Context, user, ws, id int64, req entity.WebhookRequest) (entity.Webhook, error) {
	f.note("Update", user, ws, id)
	f.req = req
	return f.hook(), f.err
}

func (f *fakeWebhooks) Delete(_ context.Context, user, ws, id int64) error {
	f.note("Delete", user, ws, id)
	return f.err
}

func (f *fakeWebhooks) RevealSecret(_ context.Context, user, ws, id int64) (entity.Webhook, error) {
	f.note("RevealSecret", user, ws, id)
	w := f.hook()
	w.Secret = "whsec_shown"
	return w, f.err
}

func (f *fakeWebhooks) RotateSecret(_ context.Context, user, ws, id int64) (entity.Webhook, error) {
	f.note("RotateSecret", user, ws, id)
	w := f.hook()
	w.Secret = "whsec_rotated"
	return w, f.err
}

func (f *fakeWebhooks) Test(_ context.Context, user, ws, id int64) (entity.WebhookDelivery, error) {
	f.note("Test", user, ws, id)
	return f.delivery(), f.err
}

func (f *fakeWebhooks) ListDeliveries(_ context.Context, user, ws, id, before int64, limit int) ([]entity.WebhookDelivery, error) {
	f.note("ListDeliveries", user, ws, id)
	f.before, f.limit = before, limit
	return []entity.WebhookDelivery{f.delivery()}, f.err
}

func (f *fakeWebhooks) Redeliver(_ context.Context, user, ws, id, deliveryID int64) (entity.WebhookDelivery, error) {
	f.note("Redeliver", user, ws, id)
	f.deliveryID = deliveryID
	return f.delivery(), f.err
}

var (
	whWS       = monoflake.ID(5).String()
	whID       = monoflake.ID(9).String()
	whDelivery = monoflake.ID(11).String()
	whBefore   = monoflake.ID(30).String()
)

// webhookApp mounts the workspace routes, which register the webhook
// routes, on a handler New built with webhooks as its Webhooks controller,
// behind a stand-in for the auth middleware.
func webhookApp(t *testing.T, webhooks *fakeWebhooks) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", userText)
		return c.Next()
	})
	built, err := New(Params{Router: fiber.New().Group(_routeBasePath), Webhooks: webhooks})
	if err != nil {
		t.Fatal(err)
	}
	h := built.(*handler)
	if h.webhooks != webhooks {
		t.Fatal("New did not keep the webhooks controller")
	}
	h.router = app.Group(_routeBasePath)
	if err := h.registerWorkspaceRoutes(); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestWebhookRoutes(t *testing.T) {
	webhooks := &fakeWebhooks{}
	app := webhookApp(t, webhooks)
	base := "/api/v1/workspaces/" + whWS + "/webhooks"
	one := base + "/" + whID

	for _, tc := range []struct {
		method, url, body string
		status            int
		called, want      string
	}{
		{http.MethodGet, "/api/v1/webhooks/eventTypes", "", http.StatusOK, "EventTypes", `{"eventTypes":[{"type":"task.created","description":"d"}]}`},
		{http.MethodGet, base, "", http.StatusOK, "List", `{"webhooks":[{"id":"` + whID + `"`},
		{http.MethodPost, base, `{"url":"https://x.test/h","events":["*"]}`, http.StatusCreated, "Create", `"secret":"whsec_new"`},
		{http.MethodGet, one, "", http.StatusOK, "Get", `{"webhook":{"id":"` + whID + `"`},
		{http.MethodPatch, one, `{"enabled":false}`, http.StatusOK, "Update", `{"webhook":{"id":"` + whID + `"`},
		{http.MethodPost, one + "/secret/reveal", "", http.StatusOK, "RevealSecret", `"secret":"whsec_shown"`},
		{http.MethodPost, one + "/secret/rotate", "", http.StatusOK, "RotateSecret", `"secret":"whsec_rotated"`},
		{http.MethodPost, one + "/test", "", http.StatusAccepted, "Test", `{"delivery":{"id":"` + whDelivery + `"`},
		{http.MethodGet, one + "/deliveries", "", http.StatusOK, "ListDeliveries", `{"deliveries":[{"id":"` + whDelivery + `"`},
		{http.MethodPost, one + "/deliveries/" + whDelivery + "/redeliver", "", http.StatusAccepted, "Redeliver", `{"delivery":{"id":"` + whDelivery + `"`},
		{http.MethodDelete, one, "", http.StatusNoContent, "Delete", ``},
	} {
		webhooks.called, webhooks.user, webhooks.ws, webhooks.id = "", 0, 0, 0
		status, body := hookRequest(t, app, tc.method, tc.url, []byte(tc.body), jsonHeader)
		if status != tc.status || webhooks.called != tc.called || !strings.Contains(body, tc.want) {
			t.Errorf("%s %s = %d %s, called %q", tc.method, tc.url, status, body, webhooks.called)
		}
		if tc.called != "EventTypes" && (webhooks.user != 42 || webhooks.ws != 5) {
			t.Errorf("%s %s reached user %d, workspace %d", tc.method, tc.url, webhooks.user, webhooks.ws)
		}
		if strings.Contains(tc.url, whID) && webhooks.id != 9 {
			t.Errorf("%s %s reached webhook %d", tc.method, tc.url, webhooks.id)
		}
		if tc.status != http.StatusNoContent && !strings.HasPrefix(body, "{") {
			t.Errorf("%s %s answered %q", tc.method, tc.url, body)
		}
	}
	if webhooks.deliveryID != 11 {
		t.Errorf("redelivered %d", webhooks.deliveryID)
	}
	if webhooks.limit != defaultWebhookDeliveryPage || webhooks.before != 0 {
		t.Errorf("default page = before %d, limit %d", webhooks.before, webhooks.limit)
	}

	status, _ := hookRequest(t, app, http.MethodGet, one+"/deliveries?limit=100&before="+whBefore, nil, nil)
	if status != http.StatusOK || webhooks.limit != 100 || webhooks.before != 30 {
		t.Errorf("paged = %d, before %d, limit %d", status, webhooks.before, webhooks.limit)
	}
}

func TestWebhookRoutesReadTheBody(t *testing.T) {
	webhooks := &fakeWebhooks{}
	app := webhookApp(t, webhooks)
	one := "/api/v1/workspaces/" + whWS + "/webhooks/" + whID
	if status, _ := hookRequest(t, app, http.MethodPatch, one, []byte(`{"url":"https://y.test","description":"d","events":["task.created"],"enabled":true}`), jsonHeader); status != http.StatusOK {
		t.Fatalf("update = %d", status)
	}
	r := webhooks.req
	if r.URL == nil || *r.URL != "https://y.test" || r.Description == nil || *r.Description != "d" ||
		r.Events == nil || len(*r.Events) != 1 || r.Enabled == nil || !*r.Enabled {
		t.Errorf("update request = %+v", r)
	}
}

func TestWebhookRoutesRefuseABadRequest(t *testing.T) {
	webhooks := &fakeWebhooks{}
	app := webhookApp(t, webhooks)
	base := "/api/v1/workspaces/" + whWS + "/webhooks"
	one := base + "/" + whID
	bad := "/api/v1/workspaces/!/webhooks"
	for name, r := range map[string]struct {
		method, url, body string
		status            int
	}{
		"a list of no workspace":       {http.MethodGet, bad, "", http.StatusBadRequest},
		"a create of no workspace":     {http.MethodPost, bad, `{}`, http.StatusBadRequest},
		"a create not JSON":            {http.MethodPost, base, `{`, http.StatusBadRequest},
		"a get of no workspace":        {http.MethodGet, bad + "/" + whID, "", http.StatusBadRequest},
		"a get of no webhook":          {http.MethodGet, base + "/!", "", http.StatusBadRequest},
		"an update of no webhook":      {http.MethodPatch, base + "/!", `{}`, http.StatusBadRequest},
		"an update not JSON":           {http.MethodPatch, one, `{`, http.StatusUnprocessableEntity},
		"a delete of no webhook":       {http.MethodDelete, base + "/!", "", http.StatusBadRequest},
		"a delete of no workspace":     {http.MethodDelete, bad + "/" + whID, "", http.StatusBadRequest},
		"a reveal of no webhook":       {http.MethodPost, base + "/!/secret/reveal", "", http.StatusBadRequest},
		"a rotate of no webhook":       {http.MethodPost, base + "/!/secret/rotate", "", http.StatusBadRequest},
		"a test of no webhook":         {http.MethodPost, base + "/!/test", "", http.StatusBadRequest},
		"a test of no workspace":       {http.MethodPost, bad + "/" + whID + "/test", "", http.StatusBadRequest},
		"deliveries of no webhook":     {http.MethodGet, base + "/!/deliveries", "", http.StatusBadRequest},
		"deliveries of no workspace":   {http.MethodGet, bad + "/" + whID + "/deliveries", "", http.StatusBadRequest},
		"a page of none":               {http.MethodGet, one + "/deliveries?limit=0", "", http.StatusBadRequest},
		"a page too long":              {http.MethodGet, one + "/deliveries?limit=101", "", http.StatusBadRequest},
		"a page before no id":          {http.MethodGet, one + "/deliveries?before=!", "", http.StatusBadRequest},
		"a redelivery of no delivery":  {http.MethodPost, one + "/deliveries/!/redeliver", "", http.StatusBadRequest},
		"a redelivery of no webhook":   {http.MethodPost, base + "/!/deliveries/" + whDelivery + "/redeliver", "", http.StatusBadRequest},
		"a redelivery of no workspace": {http.MethodPost, bad + "/" + whID + "/deliveries/" + whDelivery + "/redeliver", "", http.StatusBadRequest},
	} {
		webhooks.called = ""
		status, body := hookRequest(t, app, r.method, r.url, []byte(r.body), jsonHeader)
		if status != r.status || webhooks.called != "" {
			t.Errorf("%s: %d %s, called %q", name, status, body, webhooks.called)
		}
		if r.status == http.StatusUnprocessableEntity && !strings.Contains(body, "the body is not a webhook") {
			t.Errorf("%s: %s", name, body)
		}
	}
}

func TestWebhookRoutesAnswerTheControllersError(t *testing.T) {
	base := "/api/v1/workspaces/" + whWS + "/webhooks"
	one := base + "/" + whID
	routes := []struct{ method, url, body string }{
		{http.MethodGet, base, ""},
		{http.MethodPost, base, `{"url":"https://x.test/h"}`},
		{http.MethodGet, one, ""},
		{http.MethodPatch, one, `{}`},
		{http.MethodDelete, one, ""},
		{http.MethodPost, one + "/secret/reveal", ""},
		{http.MethodPost, one + "/secret/rotate", ""},
		{http.MethodPost, one + "/test", ""},
		{http.MethodGet, one + "/deliveries", ""},
		{http.MethodPost, one + "/deliveries/" + whDelivery + "/redeliver", ""},
	}
	for _, e := range []struct {
		err    error
		status int
		msg    string
	}{
		{entity.ErrNotFound, http.StatusNotFound, "not found"},
		{&entity.WebhookError{Message: "a webhook's URL must be https"}, http.StatusUnprocessableEntity, "a webhook's URL must be https"},
		{errors.New("db down"), http.StatusInternalServerError, ""},
		{&entity.WebhookError{Message: "too many", Throttled: true}, http.StatusTooManyRequests, "too many"},
	} {
		webhooks := &fakeWebhooks{err: e.err}
		app := webhookApp(t, webhooks)
		for _, r := range routes {
			status, body := hookRequest(t, app, r.method, r.url, []byte(r.body), jsonHeader)
			if status != e.status || !strings.Contains(body, e.msg) || !strings.HasPrefix(body, `{"error":`) {
				t.Errorf("%s %s with %v = %d %s", r.method, r.url, e.err, status, body)
			}
		}
	}
}

func TestAThrottledCheckSaysWhenToRetry(t *testing.T) {
	app := webhookApp(t, &fakeWebhooks{err: &entity.WebhookError{Message: "too many", Throttled: true}})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+whWS+"/webhooks", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "60" {
		t.Errorf("got %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}
