// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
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
	"github.com/agentrq/agentrq/backend/internal/data/model"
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

// A server with the people of an earlier release and nothing to sign them in:
// only root signs in, a session of theirs is refused, the start and the
// admin's config page say how many there are, and their rows and work stay for
// the add-ons to take.
func TestOnlyRootSignsInWithoutTheAddOn(t *testing.T) {
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", testRootToken)
	t.Setenv(newKeyEnv, testTokenKey)
	p := &provider{}
	cfg := testConfig(t)
	cfg.InTest = true // or a start replaces the logger the test reads
	log := captureLog(t)
	during := func(linked []addon.AddOn, configure func(*Config), fn func(a *App)) {
		t.Helper()
		withAddOns(t, linked...)
		cfg := cfg
		configure(&cfg)
		// The admin's config page is there only with the config stored.
		stored, err := Load(cfg.ConfigSvc)
		if err != nil {
			t.Fatal(err)
		}
		defer stored.DB.Close(context.Background())
		cfg.AppConfig = stored.AppConfig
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
		if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"`+testRootToken+`"}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
	}
	// The count the admin's config page is sent, on the auth block.
	onAdminPage := func(a *App) int64 {
		t.Helper()
		code, body := adminGet(t, a, "/admin/v1/configurations")
		var list struct {
			Configurations []struct {
				Key            string
				UnusedAccounts int64
			}
		}
		if err := json.Unmarshal([]byte(body), &list); code != http.StatusOK || err != nil {
			t.Fatalf("the admin's config: %d %s", code, body)
		}
		var n int64
		for _, c := range list.Configurations {
			if c.Key != "auth" && c.UnusedAccounts != 0 {
				t.Errorf("block %s carries the count", c.Key)
			}
			n += c.UnusedAccounts
		}
		return n
	}
	const unused = "accounts other than root are kept and not used"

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
		if strings.Contains(log.String(), unused) || onAdminPage(a) != 0 {
			t.Errorf("a new server:\n%s", log)
		}
		if a.db.Conn(context.Background()).Migrator().HasTable(addon.AccountsTable) {
			t.Fatal("a new server has a users table")
		}
	})

	var ada int64
	during(nil, plain, func(a *App) {
		ada = oldUsers(t, a.db.Conn(context.Background()), "ada@example.com")[0]
	})

	log.Reset()
	during(nil, plain, func(a *App) {
		got := log.String()
		if !strings.Contains(got, `"accounts":1`) || !strings.Contains(got, unused) || !strings.Contains(got, "AGENTRQ_AUTHN_ENABLED=true") ||
			strings.Contains(got, "first make one start") || strings.Contains(got, "ada@") {
			t.Errorf("the start:\n%s", got)
		}
		if n := onAdminPage(a); n != 1 {
			t.Errorf("the admin's page counts %d", n)
		}
		if code, body := signedIn(t, a, ada, http.MethodGet, "/api/v1/auth/user", nil); code != http.StatusUnauthorized {
			t.Errorf("a session that is not root's: %d %s", code, body)
		}
		rootIn(a)
		page(a, true)
		// The log says what stops meanwhile, and the compose file hands the
		// variable it names to the container.
		if !strings.Contains(got, "no email or push notifications") {
			t.Errorf("the start says:\n%s", got)
		}
		compose, err := os.ReadFile("../../../docker-compose.yml")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(compose), "\n      AGENTRQ_AUTHN_ENABLED: ${AGENTRQ_AUTHN_ENABLED:-}\n") {
			t.Error("docker-compose.yml does not pass AGENTRQ_AUTHN_ENABLED on, so setting it does nothing")
		}
		var n int64
		if err := a.db.Conn(context.Background()).Model(&model.User{}).Where("id = ?", ada).Count(&n).Error; err != nil || n != 1 {
			t.Errorf("the account is gone: %d, %v", n, err)
		}
	})

	withBoth := []addon.AddOn{p.addOn(), addontest.AccountsAddOn()}
	configure := func(cfg *Config) {
		p.configure(cfg)
		overlaid(t, map[string]string{"addontest": "enabled: true\n"})(cfg)
	}
	log.Reset()
	during(withBoth, configure, func(a *App) {
		if strings.Contains(log.String(), unused) || onAdminPage(a) != 0 {
			t.Errorf("with the accounts kept:\n%s", log)
		}
		if res := p.signIn(t, a, "ada@example.com"); !signedInTo(res) {
			t.Errorf("Ada with the add-ons: %d %s", res.Code, res.Body)
		}
		if u, err := (addontest.Accounts{}).ByEmail(a.db.Conn(context.Background()), "ada@example.com"); err != nil || u.ID != ada {
			t.Errorf("Ada's account: %+v, %v, want id %d", u, err, ada)
		}
	})
}

// A count that fails is said, and stops nothing; an add-on's store is not
// counted.
func TestUnusedAccountsSaysAFailedCount(t *testing.T) {
	db := newTestApp(t).db
	if err := db.Conn(context.Background()).Migrator().DropTable(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	log := captureLog(t)
	if got := unusedAccounts(context.Background(), db, accounts.WithRoot(addontest.Accounts{})); got != (accounts.Kept{}) || log.Len() != 0 {
		t.Errorf("with an add-on keeping them: %+v, %q", got, log)
	}
	if got := unusedAccounts(context.Background(), db, accounts.RootOnly()); got != (accounts.Kept{}) || !strings.Contains(log.String(), "could not count the accounts") {
		t.Errorf("%+v, logged %q", got, log)
	}
	accountsUnused(nil, 1) // a server with no stored config has no page
}

// With the add-on on but not running, the log says a fault, and that push still
// goes out where email does not; without one, neither does.
func TestWarnUnusedSaysWhatStops(t *testing.T) {
	for off, want := range map[bool][]string{
		true:  {`"level":"error"`, "a fault to repair", "sent no email (push notifications still reach them)"},
		false: {`"level":"warn"`, "sent no email or push notifications"},
	} {
		log := captureLog(t)
		warnUnused(accounts.Kept{Accounts: 1}, off)
		for _, w := range want {
			if !strings.Contains(log.String(), w) {
				t.Errorf("off %v: no %q in %s", off, w, log)
			}
		}
	}
}
