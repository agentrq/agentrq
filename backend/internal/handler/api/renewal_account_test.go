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

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A renewal keeps the account the browser works on, asks about it again, and
// never turns to the person's own by itself.
func TestARenewalKeepsTheAccount(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	rt, err := tokens.CreateRefreshToken(person)
	if err != nil {
		t.Fatal(err)
	}
	device, err := tokens.CreateDeviceToken([]auth.DeviceAccount{{Person: person, Account: account}})
	if err != nil {
		t.Fatal(err)
	}
	others, _ := tokens.CreateDeviceToken([]auth.DeviceAccount{{Person: account, Account: person}})
	gone := false
	for name, tc := range map[string]struct {
		device  string
		may     bool
		failing error
		deleted bool
		status  int
		account string // of the new session, "" for none issued
		says    string
	}{
		"no choice kept":      {"", true, nil, false, http.StatusOK, person, `{"status":"ok"}`},
		"somebody else's":     {others, true, nil, false, http.StatusOK, person, `{"status":"ok"}`},
		"not the server's":    {"x.y.z", true, nil, false, http.StatusOK, person, `{"status":"ok"}`},
		"the chosen one":      {device, true, nil, false, http.StatusOK, account, `{"accountId":"` + account + `","status":"ok"}`},
		"no longer theirs":    {device, false, nil, false, http.StatusForbidden, "", "account_not_allowed"},
		"no answer":           {device, false, errors.New("down"), false, http.StatusServiceUnavailable, "", ""},
		"the account is gone": {device, true, nil, true, http.StatusForbidden, "", "account_not_allowed"},
	} {
		gone = tc.deleted
		h := &handler{
			tokenSvc: tokens,
			authn: auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
				return auth.Identity{PersonID: person}, nil
			}, func(context.Context, string, string) (bool, error) { return tc.may, tc.failing }),
			crud: &refreshCrud{findUserByIDFunc: func(_ context.Context, id int64) (entity.User, error) {
				if gone && id == 9 {
					return entity.User{}, entity.ErrNotFound
				}
				return entity.User{ID: id, Email: "a@b.com"}, nil
			}},
		}
		app := fiber.New()
		app.Post("/r", h.refreshSession())
		req := httptest.NewRequest(http.MethodPost, "/r", nil)
		req.AddCookie(&http.Cookie{Name: "rt", Value: rt})
		if tc.device != "" {
			req.AddCookie(&http.Cookie{Name: _deviceCookie, Value: tc.device})
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != tc.status || !strings.Contains(string(body), tc.says) {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
		got := ""
		for _, c := range res.Cookies() {
			if c.Name == "at" && c.Value != "" {
				claims, err := tokens.ValidateSessionToken(c.Value)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				got = claims.AccountID()
			}
		}
		if got != tc.account {
			t.Errorf("%s: a session on %q, want %q", name, got, tc.account)
		}
		if tc.account == "" && len(res.Cookies()) != 0 {
			t.Errorf("%s: cookies touched: %v", name, res.Cookies())
		}
	}
}
