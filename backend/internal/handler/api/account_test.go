// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/gofiber/fiber/v3"
)

type accountCrud struct {
	presetCrud
	deleteErr         error
	sawDeleteAccount  entity.DeleteAccountRequest
	settingsErr       error
	sawGetSettings    entity.GetAccountSettingsRequest
	sawUpdateSettings entity.UpdateAccountSettingsRequest
}

func (a *accountCrud) GetAccountSettings(_ context.Context, req entity.GetAccountSettingsRequest) (*entity.AccountSettingsResponse, error) {
	a.sawGetSettings = req
	if a.settingsErr != nil {
		return nil, a.settingsErr
	}
	return &entity.AccountSettingsResponse{Settings: entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: "browser"}}}, nil
}

func (a *accountCrud) UpdateAccountSettings(_ context.Context, req entity.UpdateAccountSettingsRequest) (*entity.AccountSettingsResponse, error) {
	a.sawUpdateSettings = req
	if a.settingsErr != nil {
		return nil, a.settingsErr
	}
	return &entity.AccountSettingsResponse{Settings: req.Settings}, nil
}

func (a *accountCrud) DeleteAccount(_ context.Context, req entity.DeleteAccountRequest) (*entity.DeleteAccountResponse, error) {
	a.sawDeleteAccount = req
	if a.deleteErr != nil {
		return nil, a.deleteErr
	}
	return &entity.DeleteAccountResponse{Sessions: []entity.MachineSession{{MachineID: 9, ID: "0000000001S"}}, MachineIDs: []int64{9}}, nil
}

func accountRequest(t *testing.T, c crud.Controller, method, path, body string) (int, string) {
	t.Helper()
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		ctx.Locals("user_id", "user-1")
		return ctx.Next()
	})
	h := &handler{crud: c, router: app.Group("")}
	h.registerAccountRoutes()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestGetAccountSettings(t *testing.T) {
	c := &accountCrud{}
	status, body := accountRequest(t, c, http.MethodGet, "/account/settings", "")
	if status != http.StatusOK || body != `{"settings":{"display":{"timeFormat":"browser"}}}` {
		t.Fatalf("answered %d %s, want 200 with the browser clock", status, body)
	}
	if c.sawGetSettings.UserID != "user-1" {
		t.Errorf("the controller was asked for %+v, want the session's user", c.sawGetSettings)
	}
}

func TestUpdateAccountSettings(t *testing.T) {
	c := &accountCrud{}
	status, body := accountRequest(t, c, http.MethodPut, "/account/settings", `{"display":{"timeFormat":"12h"}}`)
	if status != http.StatusOK || body != `{"settings":{"display":{"timeFormat":"12h"}}}` {
		t.Fatalf("answered %d %s, want 200 with 12h", status, body)
	}
	if c.sawUpdateSettings.UserID != "user-1" || len(c.sawUpdateSettings.Settings) != 1 || c.sawUpdateSettings.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] != "12h" {
		t.Errorf("the controller was asked for %+v", c.sawUpdateSettings)
	}
}

func TestAccountSettings_RefusalsAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		err                error
		want               int
	}{
		{"a body that is not JSON", http.MethodPut, `{`, nil, http.StatusUnprocessableEntity},
		{"a clock the server refuses", http.MethodPut, `{"display":{"timeFormat":"13h"}}`, &entity.AccountSettingsError{Message: "refused"}, http.StatusUnprocessableEntity},
		{"a save failing in the database", http.MethodPut, `{"display":{"timeFormat":"12h"}}`, errors.New("database unavailable"), http.StatusInternalServerError},
		{"a read failing in the database", http.MethodGet, "", errors.New("database unavailable"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if status, body := accountRequest(t, &accountCrud{settingsErr: tc.err}, tc.method, "/account/settings", tc.body); status != tc.want {
				t.Errorf("status %d, want %d: %s", status, tc.want, body)
			}
		})
	}
}

func TestAccountPresets_ReachTheControllerWithNoWorkspace(t *testing.T) {
	c := &accountCrud{}
	if status, body := accountRequest(t, c, http.MethodGet, "/account/presets", ""); status != http.StatusOK {
		t.Fatalf("list answered %d %s, want 200", status, body)
	}
	if c.sawList != (entity.ListPresetsRequest{UserID: "user-1"}) {
		t.Errorf("list asked for %+v, want the session's own presets, workspace 0", c.sawList)
	}
	if status, _ := accountRequest(t, c, http.MethodPost, "/account/presets", `{"name":"standup","body":"post it"}`); status != http.StatusCreated {
		t.Errorf("create answered %d, want 201", status)
	}
	if c.sawCreate != (entity.CreatePresetRequest{UserID: "user-1", Name: "standup", Body: "post it"}) {
		t.Errorf("create asked for %+v", c.sawCreate)
	}
	if status, _ := accountRequest(t, c, http.MethodPut, "/account/presets/standup", `{"body":"post it now"}`); status != http.StatusOK {
		t.Errorf("update answered %d, want 200", status)
	}
	if c.sawUpdate != (entity.UpdatePresetRequest{UserID: "user-1", Name: "standup", Body: "post it now"}) {
		t.Errorf("update asked for %+v", c.sawUpdate)
	}
	if status, _ := accountRequest(t, c, http.MethodDelete, "/account/presets/standup", ""); status != http.StatusNoContent {
		t.Errorf("delete answered %d, want 204", status)
	}
	if c.sawDelete != (entity.DeletePresetRequest{UserID: "user-1", Name: "standup"}) {
		t.Errorf("delete asked for %+v", c.sawDelete)
	}
}

// droppedConn is a machine's connection, recording what it was told, and
// how much of it before it was closed.
type droppedConn struct {
	told   []wire.Frame
	closed bool
}

func (d *droppedConn) Send(f wire.Frame) error {
	if !d.closed {
		d.told = append(d.told, f)
	}
	return nil
}
func (d *droppedConn) Close() error { d.closed = true; return nil }

// The account's machines are told to stop its agents before their sockets
// close: agentrqd keeps them running through a lost connection.
func TestDeleteAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, conn, other, machines := &accountCrud{}, &droppedConn{}, &droppedConn{}, machinectrl.NewRegistry("one")
		machines.Add(9, conn)
		machines.Add(10, other)
		h := &handler{crud: c, machineRegistry: machines}
		app := fiber.New()
		app.Use(func(ctx fiber.Ctx) error {
			ctx.Locals("user_id", "user-1")
			return ctx.Next()
		})
		h.router = app.Group("")
		h.registerAccountRoutes()
		res, err := app.Test(httptest.NewRequest(http.MethodDelete, "/account", strings.NewReader(`{"confirmation":"DELETE ALL MY DATA"}`)))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusNoContent || c.sawDeleteAccount != (entity.DeleteAccountRequest{UserID: "user-1", Confirmation: "DELETE ALL MY DATA"}) {
			t.Errorf("answered %d, asked for %+v", res.StatusCode, c.sawDeleteAccount)
		}
		if len(conn.told) != 1 || !strings.Contains(string(conn.told[0].Payload), string(wire.OpKillSession)) || conn.closed {
			t.Errorf("told %v, closed %v; want the agent stopped first", conn.told, conn.closed)
		}
		time.Sleep(machineDropDelay)
		synctest.Wait()
		if !conn.closed || other.closed || len(other.told) != 0 {
			t.Errorf("closed %v, and another account's machine %v", conn.closed, other.closed)
		}
		expired := 0
		for _, k := range res.Cookies() {
			if k.Value == "" && k.Expires.Before(time.Now()) {
				expired++
			}
		}
		if expired != 2 {
			t.Errorf("cookies %v, want both cleared", res.Cookies())
		}
	})
	// A server holding no daemon sockets.
	if status, body := accountRequest(t, &accountCrud{}, http.MethodDelete, "/account", `{}`); status != http.StatusNoContent {
		t.Errorf("with no machines: %d %s", status, body)
	}
}

func TestDeleteAccount_Refusals(t *testing.T) {
	for _, tc := range []struct {
		body string
		err  error
		want int
		says string
	}{
		{`{`, nil, http.StatusUnprocessableEntity, ""},
		{`{"confirmation":"no"}`, &entity.AccountDeletionError{Message: "Type it"}, http.StatusUnprocessableEntity, "Type it"},
		{`{}`, entity.ErrNotFound, http.StatusNotFound, ""},
		{`{}`, errors.New("database unavailable"), http.StatusInternalServerError, ""},
	} {
		if status, body := accountRequest(t, &accountCrud{deleteErr: tc.err}, http.MethodDelete, "/account", tc.body); status != tc.want || !strings.Contains(body, tc.says) {
			t.Errorf("%s with %v: answered %d %s, want %d", tc.body, tc.err, status, body, tc.want)
		}
	}
}
