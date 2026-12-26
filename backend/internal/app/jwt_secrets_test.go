// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const exampleSecret = "CHANGE-ME-TO-A-LONG-RANDOM-SECRET-32-CHARS-MIN"

// The bundled config on a real database: an empty one is refused, twice, and
// one with an account from before the config was stored gets secrets of its own,
// which it keeps although the env var still holds the example.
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
			var api, mcp string
			for range 2 {
				cfg, err := Load(bundledConfig(t))
				if err != nil {
					t.Fatalf("a server with an account: %v", err)
				}
				if !security.UsableJWTSecret(cfg.Auth.APIJWTSecret) || !security.UsableJWTSecret(cfg.Auth.MCPJWTSecret) || cfg.Auth.APIJWTSecret == cfg.Auth.MCPJWTSecret {
					t.Error("it does not run with secrets of its own")
				}
				if api != "" && (cfg.Auth.APIJWTSecret != api || cfg.Auth.MCPJWTSecret != mcp) {
					t.Error("the next start runs with others")
				}
				api, mcp = cfg.Auth.APIJWTSecret, cfg.Auth.MCPJWTSecret
				cfg.DB.Close(context.Background())
			}
		})
	}
}

// Several instances that start at once on one database, each on a connection
// of its own, all run with the secrets the first of them made.
func TestInstancesAgreeOnRenewedSecrets(t *testing.T) {
	for name, useDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			useDB(t)
			t.Setenv("AGENTRQ_AUTH_JWT_SECRET", exampleSecret)
			base := bundledConfig(t)
			first, err := openMigratedDatabase(base)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close(context.Background())
			if err := first.Conn(context.Background()).Create(&model.Workspace{ID: 6, UserID: 5, Name: "w"}).Error; err != nil {
				t.Fatal(err)
			}
			type secrets struct {
				API string `yaml:"apiJwtSecret"`
				MCP string `yaml:"mcpJwtSecret"`
			}
			got := make([]secrets, 6)
			var wg sync.WaitGroup
			for i := range got {
				db, err := openMigratedDatabase(base) // SQLite's can't be migrated by several at once
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close(context.Background())
				wg.Go(func() {
					c, err := appconfig.New(appconfig.Params{DB: db, Base: base, Key: testTokenKey, Check: func(config.Service) error { return nil }})
					if err != nil {
						t.Error(err)
						return
					}
					svc, err := c.Load(context.Background())
					if err == nil {
						err = svc.Populate("auth", &got[i])
					}
					if err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			for _, auth := range got {
				if !security.UsableJWTSecret(auth.API) || !security.UsableJWTSecret(auth.MCP) || auth != got[0] {
					t.Error("the instances run with different secrets, or an example")
				}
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
