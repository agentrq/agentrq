// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// forgedAdmin is a superadmin's session as anybody who knows the root token
// can sign it.
func forgedAdmin(t *testing.T, rootToken string) string {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(rootToken))
	mac.Write([]byte("agentrq-admin"))
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "00000000001", "aud": "agentrq-admin", "exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString(mac.Sum(nil))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// The whole server on each kind of root token: what it opens is closed unless
// the token is the operator's own, and people's side answers either way.
func TestTheRootTokenOpensNothingUntilItIsTheOperatorsOwn(t *testing.T) {
	for token, own := range map[string]bool{"": false, "  ": false, "agentrq": false, "CHANGE-ME-ROOT-TOKEN": false, testRootToken: true} {
		t.Run(token, func(t *testing.T) {
			a := newTestApp(t, func(cfg *Config) { cfg.Auth.RootAccessToken, cfg.Auth.RootLoginEnabled = token, true })
			send := func(method, path, body, bearer string) (int, string) {
				req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				if bearer != "" {
					req.Header.Set("Authorization", "Bearer "+bearer)
				}
				rec := httptest.NewRecorder()
				a.server.(http.Handler).ServeHTTP(rec, req)
				return rec.Code, rec.Body.String()
			}
			opened := map[bool]int{true: http.StatusOK, false: http.StatusUnauthorized}[own]
			signIn, _ := json.Marshal(map[string]string{"rootToken": token})
			for name, got := range map[string]func() (int, string){
				"the admin sign-in":  func() (int, string) { return send("POST", "/auth/admin/login", string(signIn), "") },
				"the root sign-in":   func() (int, string) { return send("POST", "/api/v1/auth/root/login", string(signIn), "") },
				"an admin's session": func() (int, string) { return send("GET", "/admin/v1/session", "", forgedAdmin(t, token)) },
			} {
				if code, body := got(); code != opened {
					t.Errorf("%s answered %d %s, want %d", name, code, body, opened)
				}
			}

			_, body := send("GET", "/api/v1/auth/config", "", "")
			var config map[string]any
			if err := json.Unmarshal([]byte(body), &config); err != nil {
				t.Fatal(err)
			}
			closed, said := config["rootLoginClosed"]
			if config["rootLoginEnabled"] != own || said == own || !own && closed != true {
				t.Errorf("own %v: the sign-in config is %s", own, body)
			}
			want := map[bool]string{true: `{"oidc":null}`, false: `{"oidc":null,"closed":true}`}[own]
			if _, body := send("GET", "/auth/admin/config", "", ""); body != want {
				t.Errorf("the admin sign-in config is %s, want %s", body, want)
			}
			if code, body := send("GET", "/healthz", "", ""); code != http.StatusOK {
				t.Errorf("/healthz answered %d %s", code, body)
			}
		})
	}
}

// signInState is the server with a sign-in add-on in one of its states, and
// what turns it on.
type signInState struct {
	name string
	// running is the add-on signing people in: rootLoginEnabled counts then.
	running bool
	addOns  []addon.AddOn
	on      bool
}

func signInStates() []signInState {
	sso := func(build func(addon.Host) (addon.Parts, error)) []addon.AddOn {
		return []addon.AddOn{{Name: "sso", Block: "sso", SignsIn: true, Build: build}}
	}
	running := sso(func(addon.Host) (addon.Parts, error) { return addon.Parts{Authn: wholeAuthn()}, nil })
	return []signInState{
		{name: "no add-on"},
		{name: "the add-on off", addOns: running},
		{name: "the add-on on but not running", on: true, addOns: sso(func(addon.Host) (addon.Parts, error) {
			return addon.Parts{}, addon.ErrDependencyOff
		})},
		{name: "the add-on running", on: true, running: true, addOns: running},
	}
}

func (s signInState) configure(t *testing.T) func(*Config) {
	return func(cfg *Config) {
		if !s.on {
			return
		}
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"sso": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

// Root sign-in is on whatever rootLoginEnabled says, unless an add-on is
// signing people in; and no token but the operator's own ever opens it.
func TestRootSignInIsOnUnlessAnAddOnSignsPeopleIn(t *testing.T) {
	for _, state := range signInStates() {
		for _, enabled := range []bool{true, false} {
			for _, token := range []string{testRootToken, "", "agentrq", "CHANGE-ME-ROOT-TOKEN"} {
				t.Run(fmt.Sprintf("%s, enabled %v, token %q", state.name, enabled, token), func(t *testing.T) {
					withAddOns(t, state.addOns...)
					a := newTestApp(t, state.configure(t), func(cfg *Config) {
						cfg.Auth.RootAccessToken, cfg.Auth.RootLoginEnabled = token, enabled
					})
					send := func(req *http.Request) *httptest.ResponseRecorder {
						rec := httptest.NewRecorder()
						a.server.(http.Handler).ServeHTTP(rec, req)
						return rec
					}
					on, own := !state.running || enabled, token == testRootToken

					var config map[string]any
					body := send(httptest.NewRequest("GET", "http://localhost/api/v1/auth/config", nil)).Body.Bytes()
					if err := json.Unmarshal(body, &config); err != nil {
						t.Fatal(err)
					}
					_, closed := config["rootLoginClosed"]
					if config["rootLoginEnabled"] != (on && own) || closed != (on && !own) {
						t.Errorf("the sign-in config is %s", body)
					}

					sent, _ := json.Marshal(map[string]string{"rootToken": token})
					req := httptest.NewRequest("POST", "http://localhost/api/v1/auth/root/login", strings.NewReader(string(sent)))
					req.Header.Set("Content-Type", "application/json")
					res := send(req)
					want := http.StatusForbidden
					if on {
						want = map[bool]int{true: http.StatusOK, false: http.StatusUnauthorized}[own]
					}
					if res.Code != want {
						t.Fatalf("root sign-in: %d %s, want %d", res.Code, res.Body, want)
					}
					if want != http.StatusOK {
						if cookies := res.Result().Cookies(); len(cookies) != 0 {
							t.Errorf("a refused sign-in set %v", cookies)
						}
						return
					}
					user := httptest.NewRequest("GET", "http://localhost/api/v1/auth/user", nil)
					for _, c := range res.Result().Cookies() {
						if c.Value != "" {
							user.AddCookie(c)
						}
					}
					if got := send(user); got.Code != http.StatusOK {
						t.Errorf("root's session: %d %s", got.Code, got.Body)
					}
				})
			}
		}
	}
}

const (
	nobodyLine = "Nobody can sign in: AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is not set, or is a public example. Set it to a secret (openssl rand -hex 24) and restart."
	closedLine = "The admin pages and root sign-in are closed until AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is set to a value of your own. Make one with: openssl rand -hex 24"
)

// The start log says it once, never which token, and that nobody can sign in
// only when nobody can. The start stops right after, as in
// TestTheAppWarnsThatSignInMoves.
func TestTheAppSaysWhatAnUnusableRootTokenCloses(t *testing.T) {
	for _, state := range signInStates() {
		for _, provider := range []string{"", "a-client-id"} {
			for _, token := range []string{"", "agentrq", testRootToken} {
				t.Run(fmt.Sprintf("%s, google %q, token %q", state.name, provider, token), func(t *testing.T) {
					withAddOns(t, state.addOns...)
					cfg := testConfig(t, state.configure(t), func(cfg *Config) {
						cfg.InTest = true // keeps the logger the test set
						cfg.Auth.RootAccessToken = token
						cfg.Auth.Google.ClientID = provider
					})
					if err := os.WriteFile(filepath.Join(cfg.Storage.StorageDir, addOnFilesDir), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					log := captureLog(t)
					if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "add-on teams files") {
						t.Fatalf("New = %v, want it stopped at the add-on files", err)
					}
					want := ""
					// The server's own provider is not served once an add-on
					// is on to sign people in.
					switch {
					case token == testRootToken:
					case state.running || provider != "" && !state.on:
						want = closedLine
					default:
						want = nobodyLine
					}
					for _, line := range []string{nobodyLine, closedLine} {
						n := 0
						if line == want {
							n = 1
						}
						if got := strings.Count(log.String(), `{"level":"error","message":"`+line+`"}`+"\n"); got != n {
							t.Errorf("%q logged %d times, want %d: %s", line, got, n, log)
						}
					}
				})
			}
		}
	}
}

func TestTheRootTokenHasNoDefault(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "") // restored after the test
	os.Unsetenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN")
	cfg, err := LoadConfig(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.RootAccessToken != "" {
		t.Errorf("without its env var the root token is %q", cfg.Auth.RootAccessToken)
	}
}

// A provider's client id draws its button on the login page, so a made-up one
// in an env file is a button that fails at the provider.
func TestNoGuideSetsAProviderClient(t *testing.T) {
	value := regexp.MustCompile(`(?m)^\s*AGENTRQ_ACCOUNTS_OAUTH2_CLI_(?:GOOGLE|GITHUB)_CLIENT_(?:ID|SECRET)=[ \t]*your\S*`)
	for _, file := range []string{
		".env.example", "backend/cmd/server/_config/.env.example", "README.md", "README.zh-CN.md", "DOCKER.md", "SETUP.md",
		"docs/SETUP_PRODUCTION.md", "docs/SETUP_QUICK_START.md",
	} {
		b, err := os.ReadFile("../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range value.FindAllString(string(b), -1) {
			t.Errorf("%s sets a placeholder client: %q", file, m)
		}
	}
}

// An example value in a guide or an env file ends up in somebody's server.
func TestNoGuideShowsARootToken(t *testing.T) {
	value := regexp.MustCompile(`(?m)^\s*(?:-\s+|-e\s+)?AGENTRQ_AUTH_ROOT_ACCESS_TOKEN\s*[=:][ \t]*(\S+)`)
	for _, file := range []string{
		".env.example", "backend/cmd/server/_config/.env.example", "docker-compose.yml", "README.md", "README.zh-CN.md", "DOCKER.md", "SETUP.md",
		"docs/SETUP_PRODUCTION.md", "docs/SETUP_QUICK_START.md", "docs/SETUP_TROUBLESHOOTING.md", "scripts/setup.sh",
	} {
		b, err := os.ReadFile("../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range value.FindAllStringSubmatch(string(b), -1) {
			// A value read from the operator's own env is no example.
			if !strings.HasPrefix(m[1], "$") || strings.Contains(m[1], ":-") && !strings.HasSuffix(m[1], ":-}") {
				t.Errorf("%s shows the root token %q", file, m[1])
			}
		}
	}
}
