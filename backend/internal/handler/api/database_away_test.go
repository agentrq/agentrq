// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// checkCrud answers every check of a right with a no, or with err.
type checkCrud struct {
	*errPathCrud
	err error
}

func (c checkCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return false, c.err
}

func (c checkCrud) GetWorkspace(context.Context, entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	return nil, cmp.Or(c.err, error(entity.ErrNotFound))
}

// Every door that checks a right first: with no database to ask, nobody was
// refused anything.
func TestADoorThatCannotCheckIsNotARefusal(t *testing.T) {
	_, unreachable := pgconn.Connect(context.Background(), "host=127.0.0.1 port=1 sslmode=disable connect_timeout=1")
	ws := "/workspaces/" + errPathWorkspace
	task := ws + "/tasks/" + errPathTask
	push := `{"workspaceId":"` + errPathWorkspace + `","endpoint":"https://push.example/1","keys":{"p256dh":"k","auth":"a"}}`
	doors := []struct{ name, method, path, body string }{
		{"allow or deny", http.MethodPost, task + "/permission", `{"requestId":"r","behavior":"allow"}`},
		{"stop", http.MethodPost, task + "/stop", ""},
		{"answer a question", http.MethodPost, task + "/elicitation", `{"requestId":"r","action":"accept"}`},
		{"live stream", http.MethodGet, ws + "/events", ""},
		{"model", http.MethodPost, ws + "/agent/model", `{"modelId":"m"}`},
		{"mode", http.MethodPost, ws + "/agent/mode", `{"mode":"m"}`},
		{"effort", http.MethodPost, ws + "/agent/effort", `{"effort":"high"}`},
		{"subscribe", http.MethodPost, "/push/subscribe", push},
		{"subscription", http.MethodGet, "/push/subscription?workspaceId=" + errPathWorkspace + "&endpoint=https://push.example/1", ""},
		{"unsubscribe", http.MethodDelete, "/push/subscription", push},
	}
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"away":    {fmt.Errorf("read: %w", unreachable), http.StatusServiceUnavailable, `"reason":"databaseAway"`},
		"broken":  {errPathDBDown, http.StatusInternalServerError, "internal server error"},
		"refused": {nil, http.StatusForbidden, `"error":`},
	} {
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			signedin.Set(c, errPathUser, errPathUser)
			return c.Next()
		}, tryAgainSoon)
		h := &handler{router: app, crud: checkCrud{&errPathCrud{}, tc.err}, bus: eventbus.New(), mcpManager: &fakeMCPManager{}}
		if err := h.registerWorkspaceRoutes(); err != nil {
			t.Fatal(err)
		}
		if err := h.registerTaskRoutes(); err != nil {
			t.Fatal(err)
		}
		h.registerPushRoutes(&pushRoutesCtrl{})
		for _, d := range doors {
			t.Run(name+"/"+d.name, func(t *testing.T) {
				req := httptest.NewRequest(d.method, d.path, strings.NewReader(d.body))
				req.Header.Set("Content-Type", "application/json")
				resp, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(resp.Body)
				if resp.StatusCode != tc.status || !strings.Contains(string(b), tc.body) || !json.Valid(b) {
					t.Errorf("answered %d %s, want %d", resp.StatusCode, b, tc.status)
				}
				wait := ""
				if tc.status == http.StatusServiceUnavailable {
					wait = "5"
				}
				if got := resp.Header.Get("Retry-After"); got != wait {
					t.Errorf("Retry-After = %q, want %q", got, wait)
				}
			})
		}
	}
}

// An add-on that cannot ask its database, and a session whose renewal cannot:
// an outage too, and the session stays.
func TestSigningInWithNoDatabaseIsAnOutage(t *testing.T) {
	_, h, own, _ := parentDomainApp(t)
	h.authn = auth.NewAddOnAuthenticator(h.tokenSvc, 0, func(context.Context, string) (auth.Identity, error) {
		return auth.Identity{}, fmt.Errorf("add-on: %w", driver.ErrBadConn)
	}, nil)
	deciding := &handler{authz: authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) {
		return false, fmt.Errorf("add-on: %w", driver.ErrBadConn)
	}}, 0)}
	renewing := &handler{
		tokenSvc: &refreshTokenSvc{validateRefreshFunc: func(string) (*auth.Claims, error) {
			return &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "2"}}, nil
		}},
		crud: &refreshCrud{findUserByIDFunc: func(context.Context, int64) (entity.User, error) { return entity.User{}, driver.ErrBadConn }},
	}
	app := fiber.New()
	done := func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) }
	app.Get("/signed-in", h.authMiddleware(), done)
	app.Get("/allowed", func(c fiber.Ctx) error {
		c.Locals(_localIdentity, auth.Identity{PersonID: errPathUser})
		return c.Next()
	}, deciding.authzMiddleware(), done).Name("task:list")
	app.Post("/refresh", renewing.refreshSession())
	for path, method := range map[string]string{"/signed-in": http.MethodGet, "/allowed": http.MethodGet, "/refresh": http.MethodPost} {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: _accessCookie, Value: own[_accessCookie]})
		req.AddCookie(&http.Cookie{Name: _refreshCookie, Value: "a-valid-refresh-token"})
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), `"reason":"databaseAway"`) || len(resp.Header.Values("Set-Cookie")) != 0 {
			t.Errorf("%s: %d %s, cookies %q", path, resp.StatusCode, b, resp.Header.Values("Set-Cookie"))
		}
	}
}
