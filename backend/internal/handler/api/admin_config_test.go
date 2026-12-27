// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/gofiber/fiber/v3"
)

// fakeAppConfig records the update that reaches it and answers with err.
type fakeAppConfig struct {
	appconfig.Controller
	err     error
	rq      entity.UpdateAppConfigurationRequest
	back    entity.RollbackAppConfigurationRequest
	changes json.RawMessage
}

func (f *fakeAppConfig) Histories(context.Context) (*entity.AppConfigurationHistories, error) {
	return &entity.AppConfigurationHistories{CurrentVersion: 2, Histories: []entity.AppConfigurationHistory{
		{Version: 1, OverriddenAt: time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC), OverriddenBy: 1, OverrideReason: "why"},
	}}, f.err
}

func (f *fakeAppConfig) Rollback(_ context.Context, rq entity.RollbackAppConfigurationRequest) (*entity.RollbackAppConfigurationResponse, error) {
	f.back = rq
	return &entity.RollbackAppConfigurationResponse{Changes: f.changes}, f.err
}

func (f *fakeAppConfig) List(context.Context) ([]entity.AppConfiguration, error) {
	return []entity.AppConfiguration{{Key: "smtp", Value: json.RawMessage(`{"enabled":true,"port":587}`)}}, f.err
}

func (f *fakeAppConfig) Update(_ context.Context, rq entity.UpdateAppConfigurationRequest) (*entity.AppConfiguration, error) {
	f.rq = rq
	if f.err != nil {
		return nil, f.err
	}
	return &entity.AppConfiguration{Key: rq.Key, Value: rq.Value, Changes: f.changes}, nil
}

func adminConfigApp(cfg appconfig.Controller) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", appConfig: cfg}
	h.registerAdminRoutes(app)
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))}
}

func TestAdminConfigNeedsTheAdminSession(t *testing.T) {
	app, _ := adminConfigApp(&fakeAppConfig{})
	for _, r := range []struct{ method, url string }{
		{http.MethodGet, "/admin/v1/configurations"},
		{http.MethodPut, "/admin/v1/configurations/smtp"},
		{http.MethodGet, "/admin/v1/configuration-histories"},
		{http.MethodPost, "/admin/v1/configuration-histories/1/rollback"},
	} {
		if status, _ := hookRequest(t, app, r.method, r.url, []byte(`{"value":{}}`), nil); status != http.StatusUnauthorized {
			t.Errorf("%s %s = %d", r.method, r.url, status)
		}
	}
}

func TestAdminConfigListsTheBlocks(t *testing.T) {
	app, auth := adminConfigApp(&fakeAppConfig{})
	status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/configurations", nil, auth)
	if want := `{"configurations":[{"key":"smtp","value":{"enabled":true,"port":587}}]}`; status != http.StatusOK || body != want {
		t.Fatalf("list = %d %s, want %s", status, body, want)
	}

	app, auth = adminConfigApp(&fakeAppConfig{err: errors.New("database unavailable")})
	if status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/configurations", nil, auth); status != http.StatusInternalServerError {
		t.Fatalf("list on a failing store = %d %s", status, body)
	}
}

func TestAdminConfigUpdatesABlock(t *testing.T) {
	cfg := &fakeAppConfig{}
	app, auth := adminConfigApp(cfg)
	status, body := hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/smtp", []byte(`{"value":{"port":2525},"reason":"new relay"}`), auth)
	if want := `{"key":"smtp","value":{"port":2525}}`; status != http.StatusOK || body != want {
		t.Fatalf("update = %d %s, want %s", status, body, want)
	}
	if cfg.rq.Key != "smtp" || string(cfg.rq.Value) != `{"port":2525}` || cfg.rq.Reason != "new relay" || cfg.rq.AdminID != entity.SuperAdminID {
		t.Fatalf("the controller got %+v", cfg.rq)
	}

	for body, given := range map[string]bool{`{"value":{}}`: false, `{"value":{},"reason":" "}`: false, `{"value":{},"reason":"new relay"}`: true} {
		trail := captureAudit(t)
		if status, _ := hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/smtp", []byte(body), auth); status != http.StatusOK {
			t.Errorf("update with %s = %d", body, status)
		}
		trail.one(map[string]any{"action": "admin.config.update", "reason_given": given})
		trail.never("new relay")
	}

	hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/smtp", []byte(`{"value":{},"reason":"why","revision":"r1"}`), auth)
	if cfg.rq.Revision != "r1" {
		t.Errorf("the controller got the revision %q", cfg.rq.Revision)
	}
	if got := string(mapper.FromAppConfigurationEntityToHTTPResponse(&entity.AppConfiguration{Key: "smtp", Value: []byte(`{}`), Revision: "r2"})); got != `{"key":"smtp","value":{},"revision":"r2"}` {
		t.Errorf("the page is sent %s", got)
	}

	for _, payload := range []string{`not json`, `{}`, `{"value":null}`} {
		if status, _ := hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/smtp", []byte(payload), auth); status != http.StatusBadRequest {
			t.Errorf("update with %s = %d, want 400", payload, status)
		}
	}
}

func TestAdminConfigListsItsHistory(t *testing.T) {
	app, auth := adminConfigApp(&fakeAppConfig{})
	status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/configuration-histories", nil, auth)
	if want := `{"currentVersion":2,"histories":[{"version":1,"overriddenAt":"2026-12-24T06:00:00Z","overriddenBy":"00000000001","overrideReason":"why"}]}`; status != http.StatusOK || body != want {
		t.Fatalf("histories = %d %s, want %s", status, body, want)
	}
	app, auth = adminConfigApp(&fakeAppConfig{err: errors.New("database unavailable")})
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/configuration-histories", nil, auth); status != http.StatusInternalServerError {
		t.Fatalf("histories on a failing store = %d", status)
	}
}

func TestAdminConfigRollsBack(t *testing.T) {
	const url = "/admin/v1/configuration-histories/3/rollback"
	trail := captureAudit(t)
	cfg := &fakeAppConfig{changes: json.RawMessage(`{"smtp":[]}`)}
	app, auth := adminConfigApp(cfg)
	if status, body := hookRequest(t, app, http.MethodPost, url, []byte(`{"reason":"mail is down"}`), auth); status != http.StatusNoContent || body != "" {
		t.Fatalf("rollback = %d %s", status, body)
	}
	if want := (entity.RollbackAppConfigurationRequest{Version: 3, Reason: "mail is down", AdminID: entity.SuperAdminID}); cfg.back != want {
		t.Fatalf("the controller got %+v, want %+v", cfg.back, want)
	}
	line := trail.one(map[string]any{"action": "admin.config.rollback", "actor": "sys_superadmin", "user_id": "00000000001", "version": float64(3)})
	if got, _ := json.Marshal(line["changes"]); string(got) != `{"smtp":[]}` {
		t.Errorf("audited the changes %s", got)
	}
	if line["reason_given"] != true {
		t.Errorf("reason_given = %v for a rollback with one", line["reason_given"])
	}
	trail.never("mail is down")
	for _, body := range []string{`{}`, `{"reason":" "}`} {
		trail = captureAudit(t)
		if status, _ := hookRequest(t, app, http.MethodPost, url, []byte(body), auth); status != http.StatusNoContent {
			t.Errorf("a rollback with %s = %d", body, status)
		}
		trail.one(map[string]any{"action": "admin.config.rollback", "reason_given": false})
	}

	if status, _ := hookRequest(t, app, http.MethodPost, url, []byte(`not json`), auth); status != http.StatusBadRequest {
		t.Errorf("a body that is not JSON = %d", status)
	}
	if status, _ := hookRequest(t, app, http.MethodPost, "/admin/v1/configuration-histories/last/rollback", []byte(`{"reason":"x"}`), auth); status != http.StatusBadRequest {
		t.Errorf("a version that is no number = %d", status)
	}
	app, auth = adminConfigApp(&fakeAppConfig{err: base.ErrNotFound})
	if status, _ := hookRequest(t, app, http.MethodPost, url, []byte(`{"reason":"x"}`), auth); status != http.StatusNotFound {
		t.Errorf("a version not kept = %d", status)
	}
}

func TestAdminConfigUpdateErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		body   string
	}{
		{&entity.AppConfigurationError{Message: "memory.maxFileSize: -1 bytes is not between 0 and 131072"}, http.StatusUnprocessableEntity,
			`{"error":{"message":"memory.maxFileSize: -1 bytes is not between 0 and 131072","code":422}}`},
		{base.ErrNotFound, http.StatusNotFound, `{"error":{"message":"not found","code":404}}`},
		{errors.New("database unavailable"), http.StatusInternalServerError, `{"error":{"message":"internal server error","code":500}}`},
	} {
		app, auth := adminConfigApp(&fakeAppConfig{err: tc.err})
		status, body := hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/memory", []byte(`{"value":{"maxFileSize":-1}}`), auth)
		if status != tc.status || body != tc.body {
			t.Errorf("%v: %d %s, want %d %s", tc.err, status, body, tc.status, tc.body)
		}
	}
}

// Without a stored config, as in a test server, there is no config page.
func TestAdminConfigRoutesNeedTheStoredConfig(t *testing.T) {
	app, auth := adminConfigApp(nil)
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/configurations", nil, auth); status != http.StatusNotFound {
		t.Fatalf("list without a stored config = %d, want 404", status)
	}
}

// fakeLoginIcons records the image that reaches it and answers with err.
type fakeLoginIcons struct {
	err  error
	data []byte
}

func (f *fakeLoginIcons) Upload(_ context.Context, rq entity.UploadLoginIconRequest) (*entity.UploadLoginIconResponse, error) {
	f.data = rq.Data
	if f.err != nil {
		return nil, f.err
	}
	return &entity.UploadLoginIconResponse{URL: "https://cdn.example/login-icons/0123456789abcdef"}, nil
}

func loginIconApp(icons *fakeLoginIcons) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", appConfig: &fakeAppConfig{}}
	if icons != nil {
		h.loginIcons = icons
	}
	h.registerAdminRoutes(app)
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute)), "Content-Type": "image/png"}
}

func TestAdminUploadsALoginIcon(t *testing.T) {
	icons := &fakeLoginIcons{}
	app, auth := loginIconApp(icons)
	if status, _ := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", []byte("png"), nil); status != http.StatusUnauthorized {
		t.Errorf("without the admin session = %d, want 401", status)
	}
	status, body := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", []byte("png"), auth)
	if want := `{"url":"https://cdn.example/login-icons/0123456789abcdef"}`; status != http.StatusCreated || body != want {
		t.Fatalf("upload = %d %s, want 201 %s", status, body, want)
	}
	if string(icons.data) != "png" {
		t.Errorf("the controller got %q, want the body", icons.data)
	}
	if status, _ := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", nil, auth); status != http.StatusBadRequest {
		t.Errorf("an empty upload = %d, want 400", status)
	}

	refused := &fakeLoginIcons{err: &entity.AppConfigurationError{Message: "the icon must be a PNG"}}
	app, auth = loginIconApp(refused)
	if status, body := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", []byte("x"), auth); status != http.StatusUnprocessableEntity || !json.Valid([]byte(body)) {
		t.Errorf("a refused icon = %d %s, want 422", status, body)
	}

	app, auth = loginIconApp(&fakeLoginIcons{err: errors.New("bucket unavailable")})
	if status, _ := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", []byte("x"), auth); status != http.StatusInternalServerError {
		t.Errorf("a failing store = %d, want 500", status)
	}

	app, auth = loginIconApp(nil)
	if status, _ := hookRequest(t, app, http.MethodPost, "/admin/v1/login-icons", []byte("x"), auth); status != http.StatusNotFound {
		t.Errorf("with no icon store = %d, want 404", status)
	}
}
