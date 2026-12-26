// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const exampleSecret = "CHANGE-ME-TO-A-LONG-RANDOM-SECRET-32-CHARS-MIN"

// The bundled config on a real database: an empty one is refused, twice, and
// one with an account from before the config was stored starts as before.
func TestAnExampleSecretStopsOnlyANewServer(t *testing.T) {
	for name, useDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			useDB(t)
			for _, secret := range []string{exampleSecret, exampleSecret, "", " "} {
				t.Setenv("AGENTRQ_AUTH_JWT_SECRET", secret)
				if _, err := Load(bundledConfig(t)); err == nil || !strings.HasPrefix(err.Error(), "config: AGENTRQ_AUTH_JWT_SECRET must be set to a value of your own") {
					t.Fatalf("Load on %q = %v", secret, err)
				}
			}

			t.Setenv("AGENTRQ_AUTH_JWT_SECRET", exampleSecret)
			db, err := openMigratedDatabase(bundledConfig(t))
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Conn(context.Background()).Create(&model.User{ID: 5, Email: "a@example.com"}).Error; err != nil {
				t.Fatal(err)
			}
			db.Close(context.Background())
			for range 2 {
				cfg, err := Load(bundledConfig(t))
				if err != nil {
					t.Fatalf("a server with an account: %v", err)
				}
				if cfg.Auth.APIJWTSecret != exampleSecret || cfg.Auth.MCPJWTSecret != exampleSecret {
					t.Error("it does not run with the secrets it has")
				}
				cfg.DB.Close(context.Background())
			}
		})
	}
}

// One line, whichever secret it is about, that never shows one.
func TestTheAppSaysWhichSecretToReplace(t *testing.T) {
	for _, tc := range []struct{ api, mcp, want string }{
		{exampleSecret, exampleSecret, "auth.apiJwtSecret and auth.mcpJwtSecret"},
		{exampleSecret, "own", "auth.apiJwtSecret"},
		{"own", "  ", "auth.mcpJwtSecret"},
		{"own", "own", ""},
	} {
		t.Run(tc.want, func(t *testing.T) {
			withAddOns(t, signInAddOn())
			cfg := testConfig(t, func(cfg *Config) {
				cfg.InTest = true // keeps the logger the test set
				cfg.Auth.RootAccessToken = testRootToken
				cfg.Auth.APIJWTSecret, cfg.Auth.MCPJWTSecret = tc.api, tc.mcp
			})
			// The start stops right after, as in TestTheAppSaysTheRootTokenClosesTheAdminPages.
			if err := os.WriteFile(filepath.Join(cfg.Storage.StorageDir, addOnFilesDir), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			log := captureLog(t)
			if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "add-on teams files") {
				t.Fatalf("New = %v, want it stopped at the add-on files", err)
			}
			var lines []string
			for line := range strings.Lines(log.String()) {
				if strings.Contains(line, `"settings":`) {
					lines = append(lines, line)
				}
			}
			if tc.want == "" {
				if len(lines) != 0 {
					t.Errorf("logged %s", lines)
				}
				return
			}
			if len(lines) != 1 || !strings.Contains(lines[0], `{"level":"error","settings":`) || !strings.Contains(lines[0], `"message":"Replace `+tc.want+`: a blank secret`) || strings.Contains(log.String(), exampleSecret) {
				t.Errorf("logged %s", log)
			}
		})
	}
}

// shown are the values that text sets a session secret to.
func shown(text string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:-\s+|-e\s+)?(?:AGENTRQ_AUTH_JWT_SECRET|JWT_SECRET|apiJwtSecret|mcpJwtSecret)["']?[ \t]*[=:][ \t]*(\S[^\n]*)`).FindAllStringSubmatch(text, -1) {
		// A value read from the operator's own env, or made there, is no example.
		if v := strings.Trim(m[1], `"', `); !strings.HasPrefix(v, "$") || strings.Contains(v, ":-") && !strings.HasSuffix(v, ":-}") {
			out = append(out, v)
		}
	}
	return out
}

// An example value in a guide or a script ends up in somebody's server. One
// that comes back anyway has to be on the list the server goes by.
func TestNoGuideShowsASessionSecret(t *testing.T) {
	if got := shown("AGENTRQ_AUTH_JWT_SECRET=abc\n  -e AGENTRQ_AUTH_JWT_SECRET=def \\\n AGENTRQ_AUTH_JWT_SECRET: 'ghi',\nAGENTRQ_AUTH_JWT_SECRET=\nJWT_SECRET=$(openssl rand -hex 32)\nX: ${AGENTRQ_AUTH_JWT_SECRET:-jkl}\nAGENTRQ_AUTH_JWT_SECRET: ${AGENTRQ_AUTH_JWT_SECRET:-mno}"); !slices.Equal(got, []string{"abc", `def \`, "ghi", "${AGENTRQ_AUTH_JWT_SECRET:-mno}"}) {
		t.Fatalf("the check itself finds %q", got)
	}
	for _, file := range []string{
		".env.example", "backend/cmd/server/_config/.env.example", "backend/cmd/server/_config/base.yaml", "docker-compose.yml", "Makefile", "README.md", "README.zh-CN.md",
		"DOCKER.md", "SETUP.md", "docs/SETUP_PRODUCTION.md", "docs/SETUP_QUICK_START.md", "docs/SETUP_TROUBLESHOOTING.md", "scripts/setup.sh",
		"plugins/chrome/scripts/verify-site-tools.mjs", "qa/README.md", "qa/lib/settings.js", "qa/playwright.config.js",
	} {
		b, err := os.ReadFile("../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range shown(string(b)) {
			if strings.HasPrefix(v, "jwtSecret") || strings.HasPrefix(v, "randomBytes(") {
				continue // made for the run
			}
			t.Errorf("%s shows the secret %q", file, v)
		}
		for _, word := range strings.FieldsFunc(string(b), func(r rune) bool { return strings.ContainsRune(" \t\r\n=`'\"|<>(),;", r) }) {
			if len(word) > 12 && security.UsableRootToken(word) && !security.UsableJWTSecret(word) {
				t.Errorf("%s shows the example %q", file, word)
			}
		}
	}
}
