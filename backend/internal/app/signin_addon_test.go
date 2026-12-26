// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// provider is a stand-in for the add-on that signs people in: its one
// provider, acme, signs in whoever email names. Turn it on with configure.
type provider struct{ email string }

func (p *provider) addOn() addon.AddOn {
	return addon.AddOn{Name: "acme", Block: "acme", SignsIn: true, Defaults: []byte("enabled: false\n"),
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{Authn: &addon.Authn{
				Authenticate: h.SignIn.Authenticate,
				LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
				Routes:       func(r fiber.Router) { p.routes(r, h.SignIn) },
			}}, nil
		}}
}

// configure turns the add-on on.
func (p *provider) configure(cfg *Config) {
	svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"acme": []byte("enabled: true\n")})
	if err != nil {
		panic(err)
	}
	cfg.ConfigSvc = svc
}

func (p *provider) routes(r fiber.Router, in addon.SignIn) {
	refuse := func(c fiber.Ctx, reason, code, to string) error {
		return in.Refuse(c, addon.SignInRefusal{Method: "oauth2", Provider: "acme", Reason: reason, Code: code, RedirectURL: to})
	}
	r.Get("/acme/login", func(c fiber.Ctx) error {
		state, err := in.Begin(c, "acme")
		if err != nil {
			return err
		}
		return c.Redirect().Status(http.StatusFound).To(in.CallbackURL(c, "/acme/callback") + "?state=" + url.QueryEscape(state))
	})
	r.Get("/acme/callback", func(c fiber.Ctx) error {
		started, err := in.Finish(c, "acme")
		if err != nil {
			return refuse(c, "state_expired", "signInExpired", "")
		}
		user, err := in.Account(c.Context(), addon.Person{Email: p.email, Name: "New", SignUpRegion: started.SignUpRegion})
		if errors.Is(err, addon.ErrNoAccountInRegion) {
			return refuse(c, "no_account_in_region", "noAccountInRegion", started.RedirectURL)
		}
		if err != nil {
			return c.Status(http.StatusForbidden).SendString(err.Error())
		}
		if err := in.Start(c, addon.NewSession{User: user, Method: "oauth2", Provider: "acme"}); err != nil {
			return err
		}
		return c.Redirect().Status(http.StatusFound).To(started.RedirectURL)
	})
}

// signIn signs email in to a, and answers the callback's response.
func (p *provider) signIn(t *testing.T, a *App, email string) *httptest.ResponseRecorder {
	t.Helper()
	p.email = email
	login := asRequest(a, http.MethodGet, "/api/v1/auth/acme/login", "", nil)
	to, err := url.Parse(login.Header().Get("Location"))
	if err != nil || to.Query().Get("state") == "" {
		t.Fatalf("login went to %v: %d %s", to, login.Code, login.Body)
	}
	return asRequest(a, http.MethodGet, "/api/v1/auth/acme/callback?state="+url.QueryEscape(to.Query().Get("state")), "", func(r *http.Request) {
		for _, c := range login.Result().Cookies() {
			r.AddCookie(c)
		}
	})
}

func signedInTo(rec *httptest.ResponseRecorder) bool {
	return strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "at=")
}

// A server people signed in to, started with no add-on that signs them in: it
// says how many cannot, refuses their sessions, keeps their accounts and lets
// root in.
// signingIn registers addontest's sign-in add-on beside those registered, and
// turns it on: without one only root's session holds.
func signingIn(t *testing.T) func(*Config) {
	t.Helper()
	withAddOns(t, append(addon.Registered(), addontest.SignInAddOn())...)
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{addontest.SignInAddOn().Block: []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

func TestOnlyRootSignsInWithoutTheAddOn(t *testing.T) {
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in")
	p := &provider{}
	cfg := testConfig(t)
	cfg.InTest = true // or a start replaces the logger the test reads
	log := captureLog(t)
	during := func(linked []addon.AddOn, configure func(*Config), fn func(a *App)) {
		t.Helper()
		withAddOns(t, linked...)
		cfg := cfg
		configure(&cfg)
		a, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Shutdown(ctx); err != nil {
				t.Error(err)
			}
		}()
		fn(a)
	}
	plain := func(*Config) {}
	rootIn := func(a *App) {
		t.Helper()
		if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"let-root-in"}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
	}
	const unused = "accounts other than root are kept and cannot sign in"
	// The login page is told that there is no sign-in with a provider, and
	// nothing of the accounts themselves.
	page := func(a *App, unavailable bool) {
		t.Helper()
		body := asRequest(a, http.MethodGet, "/api/v1/auth/config", "", nil).Body.String()
		if want := fmt.Sprintf(`"providerSignInUnavailable":%v`, unavailable); !strings.Contains(body, want) || strings.Contains(body, "ada") {
			t.Errorf("the login page is told %s, want %s", body, want)
		}
	}

	during(nil, plain, func(a *App) {
		rootIn(a)
		page(a, false)
		if strings.Contains(log.String(), unused) {
			t.Errorf("a server with root alone:\n%s", log)
		}
	})

	var ada int64
	during([]addon.AddOn{p.addOn()}, p.configure, func(a *App) {
		if res := p.signIn(t, a, "ada@example.com"); !signedInTo(res) {
			t.Fatalf("signing up: %d %s", res.Code, res.Body)
		}
		u, err := accounts.Users().ByEmail(a.db.Conn(context.Background()), "ada@example.com")
		if err != nil {
			t.Fatal(err)
		}
		ada = u.ID
		if code, body := signedIn(t, a, ada, http.MethodGet, "/api/v1/auth/user", nil); code != http.StatusOK {
			t.Fatalf("with the add-on: %d %s", code, body)
		}
		page(a, false)
	})

	log.Reset()
	during(nil, plain, func(a *App) {
		if got := log.String(); !strings.Contains(got, `"accounts":1`) || !strings.Contains(got, unused) || strings.Contains(got, "ada@") {
			t.Errorf("the start:\n%s", got)
		}
		if code, body := signedIn(t, a, ada, http.MethodGet, "/api/v1/auth/user", nil); code != http.StatusUnauthorized {
			t.Errorf("a session that is not root's: %d %s", code, body)
		}
		rootIn(a)
		page(a, true)
		// The log names a variable to set and what stops meanwhile, and the
		// compose file hands that variable to the container.
		if got := log.String(); !strings.Contains(got, "no email or push notifications") || !strings.Contains(got, "AGENTRQ_AUTHN_ENABLED=true") {
			t.Errorf("the start says:\n%s", got)
		}
		compose, err := os.ReadFile("../../../docker-compose.yml")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(compose), "\n      AGENTRQ_AUTHN_ENABLED: ${AGENTRQ_AUTHN_ENABLED:-}\n") {
			t.Error("docker-compose.yml does not pass AGENTRQ_AUTHN_ENABLED on, so setting it does nothing")
		}
		if _, err := accounts.Users().ByEmail(a.db.Conn(context.Background()), "ada@example.com"); err != nil {
			t.Errorf("the account is gone: %v", err)
		}
	})

	during([]addon.AddOn{p.addOn()}, p.configure, func(a *App) {
		if code, body := signedIn(t, a, ada, http.MethodGet, "/api/v1/auth/user", nil); code != http.StatusOK {
			t.Errorf("with the add-on again: %d %s", code, body)
		}
	})
}

// A count that fails is said, and stops nothing.
func TestWarnAccountsUnusedSaysAFailedCount(t *testing.T) {
	db := newTestApp(t).db
	if err := db.Conn(context.Background()).Migrator().DropTable(addon.AccountsTable); err != nil {
		t.Fatal(err)
	}
	log := captureLog(t)
	warnAccountsUnused(context.Background(), db)
	if !strings.Contains(log.String(), "could not count the accounts") {
		t.Errorf("logged %q", log)
	}
}
