// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/rekey"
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

// A server from before its config was stored, whose own key no longer reaches
// it, is not started on the built-in one: its config would be stored under
// another key than the rest. With its key back it starts.
func TestAServerThatLostItsKeyIsRefused(t *testing.T) {
	ctx := context.Background()
	for database, use := range configDatabases(t) {
		t.Run(database, func(t *testing.T) {
			freshEnv(t)
			use(t)
			own := ownKey(t)
			db, err := openMigratedDatabase(bundledConfig(t))
			if err != nil {
				t.Fatal(err)
			}
			token, nonce, err := security.Encrypt("a-slack-token", own)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range []any{
				&model.Workspace{ID: 1, UserID: 1, Name: "w"},
				&model.SlackWorkspaceLink{WorkspaceID: 1, AccessToken: token, TokenNonce: nonce},
			} {
				if err := db.Conn(ctx).Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			defer db.Close(ctx)

			noKey["empty"](t)
			if cfg, err := Load(bundledConfig(t)); !errors.Is(err, rekey.ErrKeyLost) {
				if err == nil {
					cfg.DB.Close(ctx)
				}
				t.Fatalf("started without its key: %v", err)
			}
			var stored int64
			if err := db.Conn(ctx).Model(&model.AppConfiguration{}).Count(&stored).Error; err != nil || stored != 0 {
				t.Errorf("the refused start stored %d blocks, %v", stored, err)
			}
			t.Setenv(newKeyEnv, own)
			cfg, err := Load(bundledConfig(t))
			if err != nil {
				t.Fatalf("with its key back: %v", err)
			}
			cfg.DB.Close(ctx)
		})
	}
}

// setup.sh writes a key a new server starts with, and leaves alone what a
// server that has stored data runs with.
func TestSetupScriptsKey(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	script, err := filepath.Abs("../../../scripts/setup.sh")
	if err != nil {
		t.Fatal(err)
	}
	// It gives the storage folder to the image's user, where it may.
	bin := t.TempDir()
	for _, name := range []string{"chown", "sudo"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const (
		made    = "a new key"
		example = "CHANGE-ME-EXACTLY-32-BYTES-LONG!"
		own     = "a-key-of-this-test-servers-own-x"
	)
	for name, c := range map[string]struct {
		env    string // none is no .env
		answer string // to whether a server has stored data; none when it is not asked
		want   string
	}{
		"no .env":                        {"", "\n", made},
		"no .env, data in a volume":      {"", "y", ""},
		"a key of its own":               {newKeyEnv + "=" + own, "", own},
		"the old name":                   {oldKeyEnv + "=" + own, "", own},
		"a comment after it":             {newKeyEnv + "=" + own + " # keep", "", own},
		"in quotes":                      {newKeyEnv + `="` + own + `"`, "", `"` + own + `"`},
		"exported, with spaces":          {"  export " + newKeyEnv + " = " + own + "\r", "", own},
		"empty quotes over the old name": {newKeyEnv + `=""` + "\n" + oldKeyEnv + "=" + own, "", own},
		"empty, no data":                 {newKeyEnv + "=", "n", made},
		"empty quotes, no data":          {newKeyEnv + "='' # none", "n", made},
		"only a comment, no data":        {newKeyEnv + "= # openssl rand -hex 16", "n", made},
		"empty, a server has run":        {newKeyEnv + "=", "\n", ""},
		"an example over the old name":   {newKeyEnv + "=" + example + "\n" + oldKeyEnv + "=" + own, "", own},
		"an example in lower case":       {newKeyEnv + "=please-change-me-32-bytes-long-x", "n", made},
		"an example, no data":            {newKeyEnv + "=" + example, "n", made},
		"an example, a server has run":   {newKeyEnv + "=" + example, "\n", example},
		"digits of a guide, no data":     {newKeyEnv + "=" + strings.Repeat("0123456789abcdef", 2), "n", made},
		"digits of a guide, in quotes":   {newKeyEnv + `="` + strings.Repeat("fedcba9876543210", 2) + `"`, "n", made},
		"too short, no data":             {newKeyEnv + "=your-32-byte-key-here", "n", made},
		"too short, a server has run":    {newKeyEnv + "=your-32-byte-key-here", "\n", "your-32-byte-key-here"},
		"in quotes, a comment after it":  {newKeyEnv + `="` + own + `" # keep`, "", `"` + own + `" # keep`},
		"in single quotes":               {newKeyEnv + "='" + own + "'", "", "'" + own + "'"},
		"two keys":                       {newKeyEnv + "=" + own + "," + example, "", own + "," + example},
		"two keys, an example first":     {newKeyEnv + "=" + example + "," + own, "", example + "," + own},
		"two keys, in quotes":            {newKeyEnv + `="` + own + "," + example + `"`, "", `"` + own + "," + example + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// No Slack and no Postgres.
			answers := "nn" + c.answer
			if c.env != "" {
				answers = "y" + answers // overwrite it
				if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.env+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(bash, script, "local")
			cmd.Dir, cmd.Stdin = dir, strings.NewReader(answers)
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			b, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil {
				t.Fatal(err)
			}
			secret, err := filepath.Glob(filepath.Join(dir, ".env*"))
			if err != nil || len(secret) == 0 {
				t.Fatal(secret, err)
			}
			for _, file := range secret {
				if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("%s can be read by others: %v", filepath.Base(file), err)
				}
			}
			// The server has a config for it, or it does not start.
			env := regexp.MustCompile(`(?m)^ENV=(.*)$`).FindStringSubmatch(string(b))
			if env == nil {
				t.Fatal("no ENV line")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(script), "../backend/cmd/server/_config", env[1]+".yaml")); err != nil {
				t.Error(err)
			}
			got := regexp.MustCompile(`(?m)^` + newKeyEnv + `=(.*)$`).FindStringSubmatch(string(b))
			if got == nil {
				t.Fatal("no key line")
			}
			if c.want == made {
				if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got[1]) {
					t.Errorf("no new key, %d characters", len(got[1]))
				}
			} else if got[1] != c.want {
				t.Errorf("wrote %q, want %q", got[1], c.want)
			}
			if got[1] != "" && strings.Contains(string(out), got[1]) {
				t.Error("it printed the key")
			}
		})
	}
}

// A key shown in a guide or a script ends up in somebody's server. None shows
// one, and one that does has to be on the list the server goes by.
func TestNoGuideShowsAKeyThatIsNotListed(t *testing.T) {
	set := regexp.MustCompile(`(?m)^\s*(?:-\s+|-e\s+)?AGENTRQ_SECRETS_ENCRYPTION_KEY["']?[ \t]*[=:][ \t]*([^\s"'$<\\#]{8,})`)
	for _, file := range []string{
		".env.example", "backend/cmd/server/_config/.env.example", "docker-compose.yml", "README.md", "README.zh-CN.md", "DOCKER.md", "SETUP.md",
		"docs/SETUP_PRODUCTION.md", "docs/SETUP_QUICK_START.md", "docs/SETUP_TROUBLESHOOTING.md", "docs/ENCRYPTION_KEY.md", "scripts/setup.sh",
	} {
		b, err := os.ReadFile("../../../" + file)
		if err != nil {
			t.Fatal(err)
		}
		// These two take the old name from an .env that has it.
		if file != "docker-compose.yml" && file != "scripts/setup.sh" && strings.Contains(string(b), oldKeyEnv) {
			t.Errorf("%s names the key's old variable", file)
		}
		for _, m := range set.FindAllStringSubmatch(string(b), -1) {
			if !security.IsPublishedKey(m[1]) {
				t.Errorf("%s shows the key %q", file, m[1])
			}
		}
	}
}
