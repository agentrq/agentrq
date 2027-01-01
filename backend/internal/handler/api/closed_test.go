// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/closedaccounts"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

type noMarks struct{}

func (noMarks) Read(context.Context) (int64, error) { return 0, nil }
func (noMarks) Set(context.Context, int64) error    { return nil }

// Every route behind the sign-in is refused a closed account but those named
// here: a route added tomorrow is closed without anyone saying so.
func TestEveryRouteIsClosedByDefault(t *testing.T) {
	closed := closedaccounts.New(closedaccounts.Params{
		List:    func(context.Context) ([]int64, error) { return []int64{42}, nil },
		Marks:   noMarks{},
		Pages:   []string{"/billing"},
		Message: "closed here",
		Open:    []string{"billing:read"},

		NextMark: func() int64 { return 1 },
	})
	if err := closed.Changed(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The person's own, which closedaccounts' test holds to these five.
	ownRoutes := []string{"auth_user:read", "account_settings:read", "account:export", "account:delete", "push_subscription:delete"}

	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "closed-api-secret", MCPSecret: "closed-mcp-secret"})
	session, err := tokens.CreateToken(monoflake.ID(42).String(), monoflake.ID(42).String(), "a@example.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	ok := func(c fiber.Ctx) error { return c.SendString("in") }
	app := fiber.New()
	_, err = New(Params{
		Router:   app.Group("/api/v1"),
		Root:     app,
		TokenSvc: tokens,
		PushCtrl: struct{ pushctrl.Controller }{},
		Sentry:   Sentry{DSN: "https://key@sentry.example.com/1"},
		Closed:   closed,
		AddOnRoutes: []AddOnRoutes{{AddOn: "billing", Add: func(r fiber.Router) {
			r.Get("/billing", ok).Name("billing:read")
			r.Get("/brand-new", ok).Name("brandnew:read")
		}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	do := func(method, path string) (*http.Response, string) {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: session})
		res, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}

	param := regexp.MustCompile(`:\w+|\*`)
	refused := 0
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		if !under || publicRoutes[r.Method+" "+path] || slices.Contains(ownRoutes, r.Name) || r.Name == "billing:read" {
			continue
		}
		res, body := do(r.Method, param.ReplaceAllString(r.Path, "1"))
		want := `{"error":{"code":403,"message":"closed here","page":"/billing","reason":"account_closed"}}`
		if r.Method == http.MethodHead {
			want = ""
		}
		if res.StatusCode != http.StatusForbidden || res.Header.Get(HeaderAccountState) != "closed" || body != want {
			t.Errorf("%s %s (%s): %d %s", r.Method, r.Path, r.Name, res.StatusCode, body)
		}
		refused++
	}
	if refused < 100 {
		t.Errorf("only %d routes were tried", refused)
	}
	if res, body := do("GET", "/api/v1/billing"); res.StatusCode != http.StatusOK || body != "in" {
		t.Errorf("a route the add-on names: %d %s", res.StatusCode, body)
	}
	if res, body := do("GET", "/api/v1/brand-new"); res.StatusCode != http.StatusForbidden || !strings.Contains(body, "account_closed") {
		t.Errorf("a new route: %d %s", res.StatusCode, body)
	}
}

// flaky is a sign-in that does not answer the first time it is asked.
type flaky struct {
	auth.Authenticator
	asked int
}

func (f *flaky) Authenticate(context.Context, string) (auth.Identity, error) {
	if f.asked++; f.asked == 1 {
		return auth.Identity{}, auth.ErrUnavailable
	}
	return auth.Identity{PersonID: monoflake.ID(3).String(), Account: monoflake.ID(7).String()}, nil
}

type closedSeven struct{ ClosedAccounts }

func (closedSeven) Notice(userID int64) *entity.AccountClosed {
	if userID != 7 {
		return nil
	}
	return &entity.AccountClosed{Message: "closed"}
}

// A stream is served only to somebody the closed accounts were asked about:
// one the sign-in did not answer for is not left to be asked about again by
// what serves the stream.
func TestClosedStreamsServesNobodyItCouldNotAsk(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "m"})
	for name, tc := range map[string]struct {
		authn auth.Authenticator
		want  int
	}{
		"the sign-in did not answer": {&flaky{}, http.StatusServiceUnavailable},
		"nobody is signed in":        {auth.NewAuthenticator(tokens), http.StatusUnauthorized},
	} {
		served := false
		h := ClosedStreams(closedSeven{}, tc.authn, tokens, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/events/stream", nil))
		if served || w.Code != tc.want {
			t.Errorf("%s: %d, served %v", name, w.Code, served)
		}
	}
}

// On another account the stream is refused as at its own door: for the account
// that is no longer theirs, and before a page of another account is told that
// this one is closed.
func TestClosedStreamsOnAnotherAccount(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "m"})
	person, account := monoflake.ID(5).String(), monoflake.ID(7).String()
	session, err := tokens.CreateToken(person, account, "a@example.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	refusing := auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
		return auth.Identity{PersonID: person}, nil
	}, func(context.Context, string, string) (bool, error) { return false, nil })
	for name, tc := range map[string]struct {
		authn   auth.Authenticator
		query   string
		status  int
		refusal string
		served  bool
	}{
		"not theirs":                {refusing, "?pageAccount=" + account, http.StatusForbidden, "account_not_allowed", false},
		"a page of another account": {auth.NewAuthenticator(tokens), "", http.StatusOK, "", true},
		"the account's, and closed": {auth.NewAuthenticator(tokens), "?pageAccount=" + account, http.StatusForbidden, "", false},
	} {
		served := false
		h := ClosedStreams(closedSeven{}, tc.authn, tokens, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
		r := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream"+tc.query, nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if served != tc.served || w.Code != tc.status || w.Header().Get(auth.RefusalHeader) != tc.refusal {
			t.Errorf("%s: %d %v, served %v", name, w.Code, w.Header(), served)
		}
	}
}
