// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// noKey are the ways an env gives a server no key of its own.
var noKey = map[string]func(t *testing.T){
	"unset": func(t *testing.T) {
		t.Setenv(newKeyEnv, "")
		os.Unsetenv(newKeyEnv)
	},
	// As Compose passes on a variable .env lacks.
	"empty": func(t *testing.T) {
		t.Setenv(newKeyEnv, "")
		t.Setenv(oldKeyEnv, "")
	},
	"the built-in key": func(t *testing.T) { t.Setenv(newKeyEnv, security.BuiltInKey) },
	"a guide's":        func(t *testing.T) { t.Setenv(newKeyEnv, "CHANGE-ME-EXACTLY-32-BYTES-LONG!") },
}

// freshEnv is a test's env with no key variable but what it sets after.
func freshEnv(t *testing.T) {
	t.Helper()
	setConfigEnv(t)
	for _, name := range []string{newKeyEnv, oldKeyEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

// A server with nothing yet must be given a key of its own, and is refused
// before anything is stored, so the next start is as much a first one.
func TestANewServerNeedsItsOwnKey(t *testing.T) {
	for database, use := range configDatabases(t) {
		t.Run(database, func(t *testing.T) {
			for name, set := range noKey {
				t.Run(name, func(t *testing.T) {
					freshEnv(t)
					use(t)
					set(t)
					for range 2 {
						cfg, err := Load(bundledConfig(t))
						if err == nil {
							cfg.DB.Close(context.Background())
						}
						if err == nil || !strings.Contains(err.Error(), "AGENTRQ_SECRETS_ENCRYPTION_KEY must be set to a key of your own") || !strings.Contains(err.Error(), "openssl rand -hex 16") {
							t.Fatalf("a new server started: %v", err)
						}
					}
				})
			}
		})
	}
}

// A server that has run without a key of its own starts as before, on each
// way it can have been set, warns, and says so to the admin page. Nothing it
// stored is changed.
func TestAServerThatHasRunKeepsTheBuiltInKey(t *testing.T) {
	ctx := context.Background()
	for database, use := range configDatabases(t) {
		t.Run(database, func(t *testing.T) {
			// What shows the server has run: its settings, or, from before
			// v0.16.0 stored none, a workspace alone.
			for had, unset := range map[string]bool{"its settings": false, "only a workspace": true} {
				t.Run(had, func(t *testing.T) {
					freshEnv(t)
					use(t)
					t.Setenv(newKeyEnv, ownKey(t))
					cfg, err := Load(bundledConfig(t))
					if err != nil {
						t.Fatal(err)
					}
					// The server as it was: everything under the built-in key.
					db := cfg.DB.Conn(ctx)
					if err := db.Where("1 = 1").Delete(&model.AppConfiguration{}).Error; err != nil {
						t.Fatal(err)
					}
					if err := db.Create(&model.Workspace{ID: 1, UserID: 1, Name: "w"}).Error; err != nil {
						t.Fatal(err)
					}
					cfg.DB.Close(ctx)
					if !unset {
						// Stored by a start on the built-in key, which only a
						// server that has run is let make.
						t.Setenv(newKeyEnv, security.BuiltInKey)
						cfg, err := Load(bundledConfig(t))
						if err != nil {
							t.Fatal(err)
						}
						cfg.DB.Close(ctx)
					}
					for name, set := range noKey {
						if name == "a guide's" {
							continue // not what this server stored with
						}
						// On the same database: only the key's variables change.
						for _, v := range []string{newKeyEnv, oldKeyEnv} {
							t.Setenv(v, "")
							os.Unsetenv(v)
						}
						set(t)
						var logged bytes.Buffer
						was := zlog.Logger
						zlog.Logger = zlog.Output(&logged)
						cfg, err := Load(bundledConfig(t))
						zlog.Logger = was
						if err != nil {
							t.Fatalf("%s: %v", name, err)
						}
						if cfg.Auth.SecretsEncryptionKey != security.BuiltInKey {
							t.Errorf("%s: runs with another key", name)
						}
						if !strings.Contains(logged.String(), "no encryption key of its own") {
							t.Errorf("%s: no warning", name)
						}
						for _, b := range mustList(t, cfg.AppConfig) {
							if b.PublishedEncryptionKey != (b.Key == "auth") {
								t.Errorf("%s: %s says %v", name, b.Key, b.PublishedEncryptionKey)
							}
						}
						cfg.DB.Close(ctx)
					}
				})
			}
		})
	}
}

// A server with a key of its own, under either name, is not warned about it.
func TestAKeyOfItsOwnIsNotWarnedAbout(t *testing.T) {
	for _, name := range []string{newKeyEnv, oldKeyEnv} {
		t.Run(name, func(t *testing.T) {
			freshEnv(t)
			t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
			t.Setenv(name, ownKey(t))
			var logged bytes.Buffer
			was := zlog.Logger
			zlog.Logger = zlog.Output(&logged)
			cfg, err := Load(bundledConfig(t))
			zlog.Logger = was
			if err != nil {
				t.Fatal(err)
			}
			defer cfg.DB.Close(context.Background())
			if strings.Contains(logged.String(), "no encryption key of its own") {
				t.Error("warned about a key of its own")
			}
			for _, b := range mustList(t, cfg.AppConfig) {
				if b.PublishedEncryptionKey {
					t.Errorf("the admin page is told %s's key is published", b.Key)
				}
			}
		})
	}
}

// A key shown in a guide or a script ends up in somebody's server. None shows
// one, and one that does has to be on the list the server goes by.
func TestNoGuideShowsAKeyThatIsNotListed(t *testing.T) {
	set := regexp.MustCompile(`(?m)^\s*(?:-\s+|-e\s+)?AGENTRQ_SECRETS_ENCRYPTION_(?:OTHER_)?KEY["']?[ \t]*[=:][ \t]*([^\s"'$<\\#]{8,})`)
	for _, file := range []string{
		".env.example", "backend/cmd/server/_config/.env.example", "docker-compose.yml", "README.md", "README.zh-CN.md", "DOCKER.md", "SETUP.md",
		"docs/SETUP_PRODUCTION.md", "docs/SETUP_QUICK_START.md", "docs/SETUP_TROUBLESHOOTING.md", "docs/ENCRYPTION_KEY.md", "scripts/setup.sh",
	} {
		b, err := os.ReadFile("../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range set.FindAllStringSubmatch(string(b), -1) {
			if !security.IsPublishedKey(m[1]) {
				t.Errorf("%s shows the key %q", file, m[1])
			}
		}
	}
}
