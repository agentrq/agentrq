// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

var (
	switchPerson  = monoflake.ID(5).String()
	switchAccount = monoflake.ID(9).String()
)

type switchCrud struct{ refreshCrud }

func (switchCrud) RecordSignIn(context.Context, entity.RecordSignInRequest) {}

// switchHandler is a handler whose add-on answers may and failing when asked
// whether the person works on an account; asked counts the questions. There is
// no account 404.
func switchHandler(may *bool, failing *error, asked *int) (*handler, auth.TokenService) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})
	return &handler{
		tokenSvc: tokens,
		authn: auth.NewAddOnAuthenticator(tokens, 0, func(_ context.Context, token string) (auth.Identity, error) {
			claims, err := tokens.ValidateSessionToken(token)
			if err != nil {
				return auth.Identity{}, err
			}
			return auth.Identity{PersonID: claims.Subject}, nil
		}, func(context.Context, string, string) (bool, error) { *asked++; return *may, *failing }),
		crud: &switchCrud{refreshCrud{findUserByIDFunc: func(_ context.Context, id int64) (entity.User, error) {
			switch id {
			case 404:
				return entity.User{}, entity.ErrNotFound
			case 1:
				return entity.User{ID: id, Email: rootaccount.Email}, nil
			}
			return entity.User{ID: id, Email: "a@b.com"}, nil
		}}},
		rootToken: "r",
	}, tokens
}

// sessionsSet reads the cookies a response sets: the account of its `at`, the
// choices its device cookie keeps, and the names of all it touches.
func sessionsSet(t *testing.T, tokens auth.TokenService, res *http.Response) (account string, kept []auth.DeviceAccount, names []string) {
	t.Helper()
	for _, c := range res.Cookies() {
		names = append(names, c.Name)
		if c.Value == "" {
			continue
		}
		switch c.Name {
		case "at":
			claims, err := tokens.ValidateSessionToken(c.Value)
			if err != nil {
				t.Fatal(err)
			}
			account = claims.AccountID()
		case _deviceCookie:
			var err error
			if kept, err = tokens.ValidateDeviceToken(c.Value); err != nil {
				t.Fatal(err)
			}
			if c.Path != _routeBasePath+"/auth" || !c.HttpOnly {
				t.Errorf("the device cookie is at %q, http only %v", c.Path, c.HttpOnly)
			}
		}
	}
	return account, kept, names
}

func TestSwitchingAccounts(t *testing.T) {
	down := errors.New("down")
	other := auth.DeviceAccount{Person: monoflake.ID(6).String(), Account: switchAccount}
	mine := auth.DeviceAccount{Person: switchPerson, Account: switchAccount}
	var ten []auth.DeviceAccount
	for i := range 10 {
		ten = append(ten, auth.DeviceAccount{Person: monoflake.ID(100 + i).String(), Account: switchAccount})
	}
	for name, tc := range map[string]struct {
		person  int64
		body    string
		device  []auth.DeviceAccount
		may     bool
		failing error
		noRT    bool
		site    string
		status  int
		account string // of the new session, "" for none issued
		kept    []auth.DeviceAccount
		says    string
		asked   int
	}{
		"to an account of theirs": {body: `{"accountId":"` + switchAccount + `"}`, may: true, status: 200,
			account: switchAccount, kept: []auth.DeviceAccount{mine}, says: `{"accountId":"` + switchAccount + `","status":"ok"}`, asked: 1},
		"back to their own": {body: `{"accountId":""}`, device: []auth.DeviceAccount{mine, other}, failing: down, status: 200,
			account: switchPerson, kept: []auth.DeviceAccount{other}, says: `{"status":"ok"}`},
		"back by their own id, nothing left to keep": {body: `{"accountId":"` + switchPerson + `"}`, device: []auth.DeviceAccount{mine}, status: 200,
			account: switchPerson, says: `{"status":"ok"}`},
		"their own id written longer": {body: `{"accountId":"000` + switchPerson + `"}`, failing: down, status: 200,
			account: switchPerson, says: `{"status":"ok"}`},
		"the oldest choice makes room": {body: `{"accountId":"` + switchAccount + `"}`, device: ten, may: true, status: 200,
			account: switchAccount, kept: append(slices.Clone(ten[1:]), mine), asked: 1},
		"not theirs":          {body: `{"accountId":"` + switchAccount + `"}`, status: 403, says: "account_not_allowed", asked: 1},
		"no such account":     {body: `{"accountId":"` + monoflake.ID(404).String() + `"}`, may: true, status: 403, says: "account_not_allowed"},
		"no answer":           {body: `{"accountId":"` + switchAccount + `"}`, failing: down, status: 503, asked: 1},
		"nobody signed in":    {body: `{"accountId":""}`, noRT: true, status: 401},
		"another site":        {body: `{"accountId":""}`, site: "cross-site", status: 403},
		"root never switches": {person: 1, body: `{"accountId":"` + switchAccount + `"}`, may: true, status: 403, says: "account_not_allowed"},
		"not a request":       {body: `{`, status: 400},
	} {
		t.Run(name, func(t *testing.T) {
			trail := captureAudit(t)
			asked := 0
			h, tokens := switchHandler(&tc.may, &tc.failing, &asked)
			person := switchPerson
			if tc.person != 0 {
				person = monoflake.ID(tc.person).String()
			}
			app := fiber.New()
			app.Post("/r", h.changeAccount())
			req := httptest.NewRequest(http.MethodPost, "/r", strings.NewReader(tc.body))
			req.Header.Set(fiber.HeaderContentType, "application/json")
			if tc.site != "" {
				req.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if !tc.noRT {
				rt, err := tokens.CreateRefreshToken(person)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: "rt", Value: rt})
			}
			if tc.device != nil {
				token, err := tokens.CreateDeviceToken(tc.device)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: _deviceCookie, Value: token})
			}
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.status || !strings.Contains(string(body), tc.says) || asked != tc.asked {
				t.Errorf("%d %s, asked %d times", res.StatusCode, body, asked)
			}
			account, kept, names := sessionsSet(t, tokens, res)
			if account != tc.account || !slices.Equal(kept, tc.kept) {
				t.Errorf("a session on %q keeping %v, want %q and %v", account, kept, tc.account, tc.kept)
			}
			// The refresh cookie stays as it is.
			if tc.status == 200 && slices.Contains(names, "rt") {
				t.Errorf("cookies set: %v", names)
			}
			switch tc.status {
			case 200:
				trail.one(map[string]any{"action": "auth.account.switch", "outcome": "success", "user_id": person, "account_id": tc.account})
			case 403:
				if tc.says != "" && res.Header.Get(auth.RefusalHeader) != tc.says {
					t.Errorf("refused as %q", res.Header.Get(auth.RefusalHeader))
				}
				want := map[string]any{"action": "auth.account.switch", "outcome": "failure", "reason": "cross_site"}
				if tc.says != "" {
					var req struct{ AccountID string }
					_ = json.Unmarshal([]byte(tc.body), &req)
					want["reason"], want["user_id"], want["account_id"] = tc.says, person, req.AccountID
				}
				trail.one(want)
			}
		})
	}
}

// Sign-in takes up the account the browser keeps for the person, where the
// add-on still lets them in it.
func TestSigningInTakesUpTheKeptAccount(t *testing.T) {
	down := errors.New("down")
	for name, tc := range map[string]struct {
		kept    int64
		may     bool
		failing error
		want    error
		account string
		dropped bool
	}{
		"none kept":            {account: switchPerson},
		"theirs":               {kept: 9, may: true, account: switchAccount},
		"no longer theirs":     {kept: 9, account: switchPerson, dropped: true},
		"that account is gone": {kept: 404, may: true, account: switchPerson, dropped: true},
		"no answer":            {kept: 9, failing: down, want: auth.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			h, tokens := switchHandler(&tc.may, &tc.failing, &asked)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.kept != 0 {
				token, err := tokens.CreateDeviceToken([]auth.DeviceAccount{{Person: switchPerson, Account: monoflake.ID(tc.kept).String()}})
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: _deviceCookie, Value: token})
			}
			var got error
			res := during(t, req, func(c fiber.Ctx) error {
				got = h.SignIn().Start(c, addon.NewSession{User: addon.User{ID: 5, Email: "a@b.com"}, Method: "oidc"})
				return nil
			})
			if !errors.Is(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			account, kept, names := sessionsSet(t, tokens, res)
			// A choice that no longer holds goes, or the first renewal would ask
			// for it again and be refused.
			if account != tc.account || kept != nil || slices.Contains(names, _deviceCookie) != tc.dropped {
				t.Errorf("a session on %q, want %q; kept %v, cookies %v", account, tc.account, kept, names)
			}
		})
	}
}

// With an add-on that says where a person starts, a browser that keeps no
// choice takes its answer and keeps it, their own account too.
func TestAPersonStartsWhereTheAddOnSays(t *testing.T) {
	down := errors.New("down")
	mine := func(account string) []auth.DeviceAccount {
		return []auth.DeviceAccount{{Person: switchPerson, Account: account}}
	}
	gone := monoflake.ID(404).String()
	root := monoflake.ID(1).String()
	// A route is what reads the choice: a sign-in, a renewal or a switch.
	type route struct{ signIn, renewal, switching bool }
	signingIn, renewing, switching := route{signIn: true}, route{renewal: true}, route{switching: true}
	for name, tc := range map[string]struct {
		route   route
		person  string
		keeps   string // "" for no choice kept
		starts  string
		failing error
		may     bool
		want    error
		status  int
		account string // of the new session, "" for none issued
		kept    []auth.DeviceAccount
		asked   int
	}{
		"signing in elsewhere":         {route: signingIn, starts: switchAccount, may: true, account: switchAccount, kept: mine(switchAccount), asked: 1},
		"signing in on their own":      {route: signingIn, starts: switchPerson, account: switchPerson, kept: mine(switchPerson), asked: 1},
		"signing in where one is kept": {route: signingIn, keeps: switchPerson, starts: switchAccount, account: switchPerson},
		"signing in, the choice gone":  {route: signingIn, keeps: gone, starts: switchPerson, account: switchPerson, kept: mine(switchPerson), asked: 1},
		"signing in with no answer":    {route: signingIn, failing: down, want: down, asked: 1},
		"signing in to one refused":    {route: signingIn, starts: switchAccount, want: auth.ErrAccountNotAllowed, asked: 1},
		"signing in to one not there":  {route: signingIn, starts: gone, may: true, want: entity.ErrNotFound, asked: 1},
		"renewing elsewhere":           {route: renewing, starts: switchAccount, may: true, status: 200, account: switchAccount, kept: mine(switchAccount), asked: 1},
		"renewing on their own":        {route: renewing, starts: switchPerson, status: 200, account: switchPerson, kept: mine(switchPerson), asked: 1},
		"renewing where one is kept":   {route: renewing, keeps: switchPerson, starts: switchAccount, status: 200, account: switchPerson},
		"renewing with no answer":      {route: renewing, failing: fmt.Errorf("%w: down", auth.ErrUnavailable), status: 503, asked: 1},
		"renewing to one refused":      {route: renewing, starts: switchAccount, status: 403, asked: 1},
		"root renews on its own":       {route: renewing, person: root, starts: switchAccount, status: 200, account: root},
		"switching back to their own":  {route: switching, keeps: switchAccount, starts: switchAccount, status: 200, account: switchPerson, kept: mine(switchPerson)},
	} {
		t.Run(name, func(t *testing.T) {
			person := cmp.Or(tc.person, switchPerson)
			asked, checked := 0, 0
			var failing error
			h, tokens := switchHandler(&tc.may, &failing, &checked)
			h.startsIn = func(context.Context, string) (string, error) {
				asked++
				return tc.starts, tc.failing
			}
			req := httptest.NewRequest(http.MethodPost, "/r", strings.NewReader(`{"accountId":""}`))
			req.Header.Set(fiber.HeaderContentType, "application/json")
			rt, err := tokens.CreateRefreshToken(person)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(&http.Cookie{Name: "rt", Value: rt})
			if tc.keeps != "" {
				token, err := tokens.CreateDeviceToken(mine(tc.keeps))
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(&http.Cookie{Name: _deviceCookie, Value: token})
			}
			var res *http.Response
			switch {
			case tc.route.signIn:
				var got error
				res = during(t, req, func(c fiber.Ctx) error {
					got = h.SignIn().Start(c, addon.NewSession{User: addon.User{ID: 5, Email: "a@b.com"}, Method: "oidc"})
					return nil
				})
				if !errors.Is(got, tc.want) {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			default:
				app := fiber.New()
				if tc.route.switching {
					app.Post("/r", h.changeAccount())
				} else {
					app.Post("/r", h.refreshSession())
				}
				if res, err = app.Test(req); err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != tc.status {
					t.Errorf("%d, want %d", res.StatusCode, tc.status)
				}
			}
			account, kept, _ := sessionsSet(t, tokens, res)
			if account != tc.account || !slices.Equal(kept, tc.kept) || asked != tc.asked {
				t.Errorf("a session on %q keeping %v, asked %d times; want %q, %v, %d", account, kept, asked, tc.account, tc.kept, tc.asked)
			}
		})
	}
}
