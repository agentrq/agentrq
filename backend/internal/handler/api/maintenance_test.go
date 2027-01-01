// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

type fakeMaintenance struct {
	now    entity.Maintenance
	err    error
	status error
	asked  []string
	admin  bool
}

func (f *fakeMaintenance) Now() entity.Maintenance { return f.now }

func (f *fakeMaintenance) Status(context.Context) (entity.MaintenanceStatus, error) {
	return entity.MaintenanceStatus{Maintenance: f.now, Quiet: f.now.Active(), Open: []string{"o"}, Servers: []entity.MaintenanceServer{{Name: "a", Drained: true}}}, f.status
}

func (f *fakeMaintenance) ask(ctx context.Context, what string) error {
	f.asked, f.admin = append(f.asked, what), writepass.Admin(ctx)
	return f.err
}

func (f *fakeMaintenance) Start(ctx context.Context, rq entity.MaintenanceRequest) error {
	return f.ask(ctx, "start "+rq.Message+" "+rq.EndsAt.Format(time.RFC3339))
}

func (f *fakeMaintenance) Update(ctx context.Context, rq entity.MaintenanceRequest) error {
	return f.ask(ctx, "update "+rq.Message)
}
func (f *fakeMaintenance) End(ctx context.Context) error { return f.ask(ctx, "end") }

func TestAdminMaintenanceRoutes(t *testing.T) {
	ends := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fake := &fakeMaintenance{now: entity.Maintenance{Phase: entity.MaintenanceOn, Message: "m", EndsAt: &ends}}
	app := fiber.New()
	(&handler{rootToken: "s3cret", hooks: &fakeHooks{}, maintenance: fake}).registerAdminRoutes(app)
	resp, _ := adminLogin(t, app, "s3cret", nil)
	cookie := adminCookie(resp)
	own := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	const path = "/admin/v1/maintenance"
	status := `{"phase":"on","message":"m","endsAt":"2026-01-02T03:04:05Z","quiet":true,"unguarded":[],"servers":[{"name":"a","drained":true}],"openTables":["o"]}`
	writes := []struct{ method, path, body, asked string }{
		{http.MethodPost, "/start", `{"message":"m","endsAt":"2026-01-02T03:04:05Z"}`, "start m 2026-01-02T03:04:05Z"},
		{http.MethodPut, "", `{"message":"n"}`, "update n"},
		{http.MethodPost, "/end", "", "end"},
	}
	for _, w := range writes {
		if resp, _ := adminRequest(t, app, w.method, path+w.path, w.body, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s signed out: %d", w.path, resp.StatusCode)
		}
		foreign := map[string]string{"Cookie": own["Cookie"], "Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com"}
		if resp, _ := adminRequest(t, app, w.method, path+w.path, w.body, foreign); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", w.path, resp.StatusCode)
		}
		if w.body != "" {
			if resp, _ := adminRequest(t, app, w.method, path+w.path, "{", own); resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s with a broken body: %d", w.path, resp.StatusCode)
			}
		}
		if len(fake.asked) != 0 {
			t.Fatalf("a refused request was heard: %v", fake.asked)
		}
		resp, body := adminRequest(t, app, w.method, path+w.path, w.body, own)
		if resp.StatusCode != http.StatusOK || body != status || len(fake.asked) != 1 || fake.asked[0] != w.asked || !fake.admin {
			t.Errorf("%s: %d %s %v admin=%v", w.path, resp.StatusCode, body, fake.asked, fake.admin)
		}
		fake.asked = nil
	}
	if resp, body := adminRequest(t, app, http.MethodGet, path, "", own); resp.StatusCode != http.StatusOK || body != status {
		t.Errorf("status: %d %s", resp.StatusCode, body)
	}
	fake.err = &entity.MaintenanceError{Message: "Maintenance mode is off already."}
	if resp, body := adminRequest(t, app, http.MethodPost, path+"/end", "", own); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "off already") {
		t.Errorf("refused: %d %s", resp.StatusCode, body)
	}
	fake.status = errors.New("x")
	if resp, _ := adminRequest(t, app, http.MethodGet, path, "", own); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("a status that cannot be read: %d", resp.StatusCode)
	}
}

func TestAnybodyIsToldOfMaintenance(t *testing.T) {
	ends := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fake := &fakeMaintenance{now: entity.Maintenance{Phase: entity.MaintenanceClosing, Message: "m", EndsAt: &ends}}
	app := fiber.New()
	(&handler{router: app, maintenance: fake}).registerMaintenanceRoute()
	if resp, body := adminRequest(t, app, http.MethodGet, "/maintenance", "", nil); resp.StatusCode != http.StatusOK ||
		body != `{"active":true,"message":"m","endsAt":"2026-01-02T03:04:05Z"}` || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
	fake.now.Phase = entity.MaintenanceOff
	if _, body := adminRequest(t, app, http.MethodGet, "/maintenance", "", nil); body != `{"active":false}` {
		t.Error(body)
	}
	none := fiber.New()
	h := &handler{router: none, rootToken: "s3cret", hooks: &fakeHooks{}}
	h.registerMaintenanceRoute()
	h.registerAdminMaintenanceRoutes(none)
	if resp, _ := adminRequest(t, none, http.MethodGet, "/maintenance", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a server without it: %d", resp.StatusCode)
	}
}

func TestAWriteRefusedInMaintenanceIs503(t *testing.T) {
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error { return sendError(c, entity.ErrMaintenance) })
	if resp, body := adminRequest(t, app, http.MethodGet, "/", "", nil); resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, `"reason":"maintenance"`) {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}
