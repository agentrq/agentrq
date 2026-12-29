// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type exportCrud struct {
	crud.Controller
	err      error
	saw      entity.ExportAccountDataRequest
	sections map[string]entity.AccountExportSection
}

func (e *exportCrud) ExportAccountData(_ context.Context, req entity.ExportAccountDataRequest) (*entity.AccountExport, error) {
	e.saw = req
	if e.err != nil {
		return nil, e.err
	}
	return &entity.AccountExport{
		Sections:   e.sections,
		Version:    entity.AccountExportVersion,
		ExportedAt: time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC),
		Profile:    entity.AccountExportProfile{Email: req.Email, Name: req.Name},
	}, nil
}

func exportRequest(t *testing.T, c crud.Controller, locals map[string]any) *http.Response {
	t.Helper()
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, "user-1", "user-1")
		for k, v := range locals {
			ctx.Locals(k, v)
		}
		return ctx.Next()
	})
	h := &handler{crud: c, router: app.Group("")}
	h.registerAccountRoutes()
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/account/export", nil))
	if err != nil {
		t.Fatalf("GET /account/export: %v", err)
	}
	return res
}

func TestExportAccountData_DownloadsTheAccountsDataAsAFile(t *testing.T) {
	c := &exportCrud{}
	res := exportRequest(t, c, map[string]any{"user_email": "ada@example.com", "user_name": "Ada"})
	if res.StatusCode != http.StatusOK || res.Header.Get(fiber.HeaderContentType) != "application/gzip" || res.Header.Get(fiber.HeaderContentEncoding) != "" {
		t.Fatalf("answered %d %v, want 200 with a gzip file, not a gzip transfer", res.StatusCode, res.Header)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatalf("the file is not gzip: %v", err)
	}
	body, _ := io.ReadAll(zr)
	if !strings.Contains(string(body), `"profile":{"id":"","email":"ada@example.com","name":"Ada"}`) {
		t.Fatalf("the file holds %s", body)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != `attachment; filename="agentrq-export-2026-11-28.json.gz"` {
		t.Errorf("Content-Disposition %q", got)
	}
	if got := res.Header.Get(fiber.HeaderCacheControl); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	if c.saw != (entity.ExportAccountDataRequest{UserID: "user-1", PersonID: "user-1", Email: "ada@example.com", Name: "Ada"}) {
		t.Errorf("the controller was asked for %+v", c.saw)
	}
}

func TestExportAccountData_ASessionWithNoEmailOrNameStillExports(t *testing.T) {
	c := &exportCrud{}
	if res := exportRequest(t, c, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("answered %d, want 200", res.StatusCode)
	}
	if c.saw != (entity.ExportAccountDataRequest{UserID: "user-1", PersonID: "user-1"}) {
		t.Errorf("the controller was asked for %+v", c.saw)
	}
}

func TestExportAccountData_AFailedReadIsNoFile(t *testing.T) {
	res := exportRequest(t, &exportCrud{err: errors.New("database unavailable")}, nil)
	if res.StatusCode != http.StatusInternalServerError || res.Header.Get(fiber.HeaderContentType) != "application/json" {
		t.Fatalf("answered %d, want 500", res.StatusCode)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != "" {
		t.Errorf("a failure was offered as a download: %q", got)
	}
}

func TestExportAccountData_PastTheCapIs429WithWhenToRetry(t *testing.T) {
	retry := time.Now().Add(90 * time.Minute)
	res := exportRequest(t, &exportCrud{err: &entity.AccountExportThrottled{Limit: 2, RetryAt: retry}}, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), `"message":"Your data can be exported 2 times a day"`) {
		t.Fatalf("answered %d %s, want 429 with the cap", res.StatusCode, body)
	}
	if got := res.Header.Get(fiber.HeaderRetryAfter); got != "5400" && got != "5399" {
		t.Errorf("Retry-After %q, want about 5400 seconds", got)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != "" {
		t.Errorf("a refusal was offered as a download: %q", got)
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	now := time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		at   time.Time
		want int
	}{
		{now.Add(90 * time.Minute), 5400},
		{now.Add(1500 * time.Millisecond), 2},
		{now, 1},
		{now.Add(-time.Minute), 1},
	} {
		if got := retryAfterSeconds(tc.at, now); got != tc.want {
			t.Errorf("retryAfterSeconds(%v) = %d, want %d", tc.at.Sub(now), got, tc.want)
		}
	}
}

// The export is of the account the session is on, which the middleware asks the
// add-on about every time: one they may not work on is refused.
func TestExportAccountData_IsOfTheAccountWorkedOn(t *testing.T) {
	person, theirs, gone := monoflake.ID(5).String(), monoflake.ID(9).String(), monoflake.ID(11).String()
	for name, tc := range map[string]struct {
		account string
		none    bool
		status  int
		asked   entity.ExportAccountDataRequest
		says    string
	}{
		"their own": {account: person, status: 200, asked: entity.ExportAccountDataRequest{UserID: person, PersonID: person}},
		"one they work on": {account: theirs, status: 200,
			asked: entity.ExportAccountDataRequest{UserID: theirs, PersonID: person, OrganizationName: "Engine Works"}, says: "Engine Works"},
		"a stranger's":             {account: monoflake.ID(10).String(), status: 403},
		"one they were taken from": {account: gone, status: 403},
		"with no account left":     {account: person, none: true, status: 200, asked: entity.ExportAccountDataRequest{UserID: person, PersonID: person}},
	} {
		t.Run(name, func(t *testing.T) {
			tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
			c := &exportCrud{}
			h := &handler{crud: c, tokenSvc: tokens, addOnAuthn: &addon.Authn{NoAccount: &addon.NoAccount{}},
				authn: auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
					who := auth.Identity{PersonID: person}
					if tc.account != person {
						who.OrganizationName = "Engine Works"
					}
					return who, nil
				}, func(_ context.Context, _, account string) (bool, error) { return account == theirs, nil },
					func(context.Context, string) (bool, error) { return tc.none, nil })}
			app := fiber.New()
			app.Use(h.authMiddleware())
			h.router = app.Group("")
			h.registerAccountRoutes()
			app.Get("/auth/user", h.getAuthenticatedUser()).Name(_routeNameAuthUser)
			token, err := tokens.CreateToken(person, tc.account, "ada@example.com", "Ada", "")
			if err != nil {
				t.Fatal(err)
			}
			get := func(path string) *http.Response {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.AddCookie(&http.Cookie{Name: "at", Value: token})
				req.Header.Set(auth.PageAccountHeader, tc.account)
				res, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			res := get("/account/export")
			if res.StatusCode != tc.status {
				t.Fatalf("answered %d, want %d", res.StatusCode, tc.status)
			}
			if tc.asked.UserID != "" {
				tc.asked.Email, tc.asked.Name = "ada@example.com", "Ada"
			}
			if c.saw != tc.asked {
				t.Errorf("the controller was asked for %+v, want %+v", c.saw, tc.asked)
			}
			if tc.status != 200 {
				return
			}
			var user struct {
				OrganizationName string `json:"organizationName"`
			}
			if err := json.NewDecoder(get("/auth/user").Body).Decode(&user); err != nil || user.OrganizationName != tc.says {
				t.Errorf("the page is told %q, want %q: %v", user.OrganizationName, tc.says, err)
			}
		})
	}
}

// What an import would not take of the file is said beside it; an ordinary one
// says nothing.
func TestExportAccountData_SaysWhatAnImportWouldNotTake(t *testing.T) {
	sections := map[string]entity.AccountExportSection{"teams": {Version: 1, Data: []byte("{}")}}
	if got := exportRequest(t, &exportCrud{sections: sections}, nil).Header.Values(_exportNotesHeader); len(got) != 0 {
		t.Errorf("an ordinary file says %q", got)
	}
	sections["projects"] = entity.AccountExportSection{Version: 1, Data: []byte(`"` + strings.Repeat("a", entity.AccountImportMaxSectionBytes) + `"`)}
	res := exportRequest(t, &exportCrud{sections: sections}, nil)
	var notes []string
	if err := json.Unmarshal([]byte(res.Header.Get(_exportNotesHeader)), &notes); err != nil || len(notes) != 1 || !strings.Contains(notes[0], "leave out the projects") {
		t.Errorf("answered %d with %q, %v", res.StatusCode, notes, err)
	}
}
