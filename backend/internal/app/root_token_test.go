// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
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

// The start log says it once, on whatever kind of token, and never which one.
// The start stops right after, as in TestTheAppWarnsThatSignInMoves.
func TestTheAppSaysTheRootTokenClosesTheAdminPages(t *testing.T) {
	for token, want := range map[string]int{"": 1, "agentrq": 1, testRootToken: 0} {
		t.Run(token, func(t *testing.T) {
			withAddOns(t, signInAddOn())
			cfg := testConfig(t, func(cfg *Config) {
				cfg.InTest = true // keeps the logger the test set
				cfg.Auth.RootAccessToken = token
			})
			if err := os.WriteFile(filepath.Join(cfg.Storage.StorageDir, addOnFilesDir), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			log := captureLog(t)
			if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "add-on teams files") {
				t.Fatalf("New = %v, want it stopped at the add-on files", err)
			}
			line := `{"level":"error","message":"The admin pages and root sign-in are closed until AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is set to a value of your own. Make one with: openssl rand -hex 24"}` + "\n"
			if got := strings.Count(log.String(), line); got != want {
				t.Errorf("logged %d times, want %d: %s", got, want, log)
			}
		})
	}
}

// Nothing is closed, and nothing said, for a root sign-in that is simply off.
func TestARootSignInThatIsOffIsNotClosed(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) { cfg.Auth.RootLoginEnabled = false })
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost/api/v1/auth/config", nil))
	if body := rec.Body.String(); !strings.Contains(body, `"rootLoginEnabled":false`) || strings.Contains(body, "rootLoginClosed") {
		t.Errorf("the sign-in config is %s", body)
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
