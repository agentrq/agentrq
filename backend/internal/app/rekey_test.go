// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm/schema"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/rekey"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// ownKey is a key nobody else has, made for one test.
func ownKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// vaultItem is an add-on's table holding what Seal answered.
type vaultItem struct {
	ID     int64 `gorm:"primaryKey;autoIncrement:false"`
	Secret string
}

func (vaultItem) TableName() string { return "addon_vault_items" }

func vault(sealed *addon.Sealed) addon.AddOn {
	return addon.AddOn{
		Name: "vault", Block: "vault", Models: []any{&vaultItem{}}, Sealed: sealed,
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
	}
}

var vaultSealed = &addon.Sealed{Columns: []addon.SealedColumn{{Model: &vaultItem{}, Column: "secret"}}}

// A server's data under one key is moved to another while it has both, and
// the server then runs on the new key alone, with everything readable.
func TestRekeyMovesAServerToANewKey(t *testing.T) {
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			use(t)
			withAddOns(t, vault(vaultSealed))
			ctx := context.Background()
			old, next := ownKey(t), ownKey(t)
			next = next[:7] + "," + next[8:] // a comma in a key is part of it
			keys := func(current, other string) {
				if other != "" {
					current += "," + other
				}
				t.Setenv(newKeyEnv, current)
			}
			load := func() Config {
				t.Helper()
				cfg, err := Load(bundledConfig(t))
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			save := func(cfg Config, subject string) {
				t.Helper()
				var app map[string]any
				if err := json.Unmarshal(appBlock(t, cfg.AppConfig).Value, &app); err != nil {
					t.Fatal(err)
				}
				app["cookieSecure"] = subject
				value, _ := json.Marshal(app)
				if _, err := cfg.AppConfig.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "app", Value: value, Revision: appBlock(t, cfg.AppConfig).Revision, Reason: "test", AdminID: 1}); err != nil {
					t.Fatal(err)
				}
			}

			// The server as it was, on the old key, with something of each.
			keys(old, "")
			cfg := load()
			save(cfg, "true")
			seal := func(plain string) (string, string) {
				val, nonce, err := security.Encrypt(plain, old)
				if err != nil {
					t.Fatal(err)
				}
				return val, nonce
			}
			hookInputs, err := (&addOnServices{tokenKey: old}).seal("hook inputs")
			if err != nil {
				t.Fatal(err)
			}
			vaulted, err := (&addOnServices{tokenKey: old}).seal("vaulted")
			if err != nil {
				t.Fatal(err)
			}
			link := model.SlackWorkspaceLink{WorkspaceID: 1}
			link.AccessToken, link.TokenNonce = seal("slack")
			conn := model.GitLabConnection{ID: 1, UserID: 1}
			conn.AccessToken, conn.AccessNonce = seal("access")
			conn.RefreshToken, conn.RefreshNonce = seal("refresh")
			oidc := model.AppAdminOIDC{ID: 1}
			oidc.ClientSecret, oidc.Nonce = seal("oidc")
			db := cfg.DB.Conn(ctx)
			// An agent that keeps running throughout.
			key, err := newRestarter(cfg, nil, &agentlaunch.Launcher{}, nil).TokenKey(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			agent := model.Session{ID: 1, UserID: 1, MachineID: 1, WorkspaceID: 1, Status: "running", TokenKey: key}
			for _, row := range []any{&link, &conn, &oidc, &model.HookRegistration{ID: 1, Name: "h", Inputs: hookInputs, Routes: "{}"}, &vaultItem{ID: 1, Secret: vaulted}, &agent} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			cfg.DB.Close(ctx)
			// Its secret is the same one, so no start is to start it again.
			keepsRunning := func(cfg Config) {
				t.Helper()
				key, err := newRestarter(cfg, nil, &agentlaunch.Launcher{}, nil).TokenKey(ctx, "")
				if err != nil {
					t.Fatal(err)
				}
				stale, err := base.New(cfg.DB).StaleSessions(ctx, 1, 1, key, time.Time{})
				var got model.Session
				if err == nil {
					err = cfg.DB.Conn(ctx).First(&got, 1).Error
				}
				if err != nil || len(stale) != 0 || got.TokenKey != key || got.Status != "running" {
					t.Errorf("the agent is to start again: %d stale, status %q, its key is the server's: %v, %v", len(stale), got.Status, got.TokenKey == key, err)
				}
			}

			// Both keys: the server reads what the old one wrote, and writes
			// with the new one.
			keys(next, old)
			cfg = load()
			keepsRunning(cfg)
			save(cfg, "false")
			cfg.DB.Close(ctx)

			run := func(args ...string) (string, error) {
				var out bytes.Buffer
				err := Rekey(ctx, bundledConfig(t), args, &out)
				return out.String(), err
			}
			out, err := run("--check")
			if err != nil || !strings.Contains(out, "are under the other key: run rekey") {
				t.Fatalf("check = %q, %v", out, err)
			}
			out, err = run()
			if err != nil || !strings.Contains(out, "Nothing is left under the old key: remove the old key and the comma from AGENTRQ_SECRETS_ENCRYPTION_KEY") {
				t.Fatalf("rekey = %q, %v", out, err)
			}
			for _, secret := range []string{old, next, "vaulted", "refresh", hookInputs} {
				if strings.Contains(out, secret) {
					t.Errorf("the output gives away a value")
				}
			}
			for _, table := range []string{"_app_configurations", "_app_configuration_histories", "_app_admin_oidc", "slack_workspace_links", "gitlab_connections", "hook_registrations", "addon_vault_items"} {
				if !strings.Contains(out, table) {
					t.Errorf("no count for %s: %q", table, out)
				}
			}
			if out, err = run("--check"); err != nil || !strings.HasSuffix(out, "Nothing is left under the other key.\n") {
				t.Errorf("check after = %q, %v", out, err)
			}

			// The new key alone.
			keys(next, "")
			cfg = load()
			keepsRunning(cfg)
			db = cfg.DB.Conn(ctx)
			opened := func(val, nonce, want string) {
				t.Helper()
				if got, err := security.Decrypt(val, next, nonce); err != nil || got != want {
					t.Errorf("%s does not open: %v", want, err)
				}
			}
			var gotLink model.SlackWorkspaceLink
			var gotConn model.GitLabConnection
			var gotOIDC model.AppAdminOIDC
			var gotReg model.HookRegistration
			var gotItem vaultItem
			for _, row := range []any{&gotLink, &gotConn, &gotOIDC, &gotReg, &gotItem} {
				if err := db.First(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			opened(gotLink.AccessToken, gotLink.TokenNonce, "slack")
			opened(gotConn.AccessToken, gotConn.AccessNonce, "access")
			opened(gotConn.RefreshToken, gotConn.RefreshNonce, "refresh")
			opened(gotOIDC.ClientSecret, gotOIDC.Nonce, "oidc")
			for stored, want := range map[string]string{gotReg.Inputs: "hook inputs", gotItem.Secret: "vaulted"} {
				if got, err := (&addOnServices{tokenKey: next}).open(stored); err != nil || got != want {
					t.Errorf("%s does not open: %v", want, err)
				}
			}
			// A version from before the change can be put back.
			h, err := cfg.AppConfig.Histories(ctx)
			if err != nil || len(h.Histories) != 2 {
				t.Fatalf("histories = %+v, %v", h, err)
			}
			if _, err := cfg.AppConfig.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back", AdminID: 1}); err != nil {
				t.Errorf("rollback: %v", err)
			}
			cfg.DB.Close(ctx)

			// The old key opens nothing now.
			keys(old, "")
			if cfg, err := Load(bundledConfig(t)); err == nil || !strings.Contains(err.Error(), "cannot decrypt") {
				cfg.DB.Close(ctx)
				t.Errorf("the old key alone: %v", err)
			}
		})
	}
}

// The other key comes from the key's one variable alone: it is never stored nor
// shown by the admin pages, and no yaml and no admin can set it.
func TestTheOtherKeyIsNoSetting(t *testing.T) {
	ctx := context.Background()
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	other, planted := ownKey(t), ownKey(t)
	setting := []byte(`{"secretsEncryptionOtherKey": "` + planted + `"}`)
	load := func(want string) Config {
		t.Helper()
		base, err := config.Overlay(bundledConfig(t), map[string][]byte{"auth": setting})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(base)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Auth.SecretsEncryptionKey != testTokenKey || cfg.Auth.SecretsEncryptionOtherKey != want {
			t.Error("the keys are not the variable's")
		}
		return cfg
	}
	absent := func(cfg Config) {
		t.Helper()
		for _, b := range mustList(t, cfg.AppConfig) {
			if b.Key == "auth" && strings.Contains(string(b.Value), "secretsEncryption") {
				t.Error("the auth block lists a key")
			}
		}
		var row model.AppConfiguration
		if err := cfg.DB.Conn(ctx).First(&row, "config_key = ?", "auth").Error; err != nil {
			t.Fatal(err)
		}
		if stored, err := security.Decrypt(row.Val, testTokenKey, row.Nonce); err != nil || strings.Contains(stored, "secretsEncryption") {
			t.Errorf("the auth block stores a key, or does not open: %v", err)
		}
	}
	t.Setenv(newKeyEnv, testTokenKey+","+other)
	cfg := load(other)
	absent(cfg)
	if _, err := cfg.AppConfig.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "auth", Value: setting, Reason: "test", AdminID: 1}); err != nil {
		t.Fatal(err)
	}
	absent(cfg)
	cfg.DB.Close(ctx)
	t.Setenv(newKeyEnv, testTokenKey)
	cfg = load("")
	absent(cfg)
	cfg.DB.Close(ctx)
}

func TestRekeyRefusesToRun(t *testing.T) {
	ctx := context.Background()
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	withAddOns(t, vault(nil))
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := Rekey(ctx, bundledConfig(t), args, &out)
		return out.String(), err
	}
	if _, err := run(); !errors.Is(err, errUndeclared) || !strings.HasPrefix(err.Error(), "vault: ") {
		t.Errorf("an add-on that says nothing: %v", err)
	}
	if out, err := run("-h"); err != nil || !strings.Contains(out, "-skip-unreadable") {
		t.Errorf("-h = %q, %v", out, err)
	}
	if _, err := run("--force"); err == nil {
		t.Error("an unknown flag passed")
	}
	if _, err := run("now"); !errors.Is(err, errRekeyArgs) {
		t.Errorf("an argument: %v", err)
	}

	withAddOns(t)
	// A database no server has run on, which the command leaves so.
	t.Setenv(newKeyEnv, ownKey(t))
	for _, args := range [][]string{{}, {"--check"}} {
		if _, err := run(args...); !errors.Is(err, rekey.ErrNoConfig) && !errors.Is(err, rekey.ErrNoOtherKey) {
			t.Errorf("%v on a new database: %v", args, err)
		}
	}
	t.Setenv(newKeyEnv, ownKey(t)+","+ownKey(t))
	if _, err := run(); !errors.Is(err, rekey.ErrNoConfig) {
		t.Errorf("a new database: %v", err)
	}
	t.Setenv("AGENTRQ_SQLITE_ENABLED", "false")
	if _, err := run(); !errors.Is(err, errNoDatabase) {
		t.Errorf("no database: %v", err)
	}
	t.Setenv("AGENTRQ_POSTGRES_ENABLED", "true")
	t.Setenv("AGENTRQ_POSTGRES_SSL_MODE", "no-such-mode")
	if _, err := run(); err == nil || !strings.Contains(err.Error(), "postgres") {
		t.Errorf("no server: %v", err)
	}
	t.Setenv("AGENTRQ_NODE_ID", "not a number")
	if _, err := run(); err == nil {
		t.Error("a config that does not read passed")
	}
}

// The output of a run that leaves some values, or finds some neither key
// opens, says so.
func TestRekeySaysWhatItLeft(t *testing.T) {
	ctx := context.Background()
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	withAddOns(t)
	old, next := ownKey(t), ownKey(t)
	t.Setenv(newKeyEnv, old)
	cfg, err := Load(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	db := cfg.DB.Conn(ctx)
	if err := db.Create(&model.HookRegistration{ID: 1, Name: "h", Inputs: "lost", Routes: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE workspaces ADD COLUMN token_encrypted text").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO workspaces (id, user_id, token_encrypted) VALUES (1, 1, 'x')").Error; err != nil {
		t.Fatal(err)
	}
	cfg.DB.Close(ctx)
	t.Setenv(newKeyEnv, next+","+old)

	var out bytes.Buffer
	if err := Rekey(ctx, bundledConfig(t), nil, &out); !errors.Is(err, rekey.ErrUnreadable) || !strings.Contains(out.String(), "hook_registrations") {
		t.Fatalf("rekey = %q, %v", out.String(), err)
	}
	out.Reset()
	if err := Rekey(ctx, bundledConfig(t), []string{"--check"}, &out); err != nil || !strings.Contains(out.String(), "Neither key opens 1 values.") {
		t.Errorf("check = %q, %v", out.String(), err)
	}
	out.Reset()
	if err := Rekey(ctx, bundledConfig(t), []string{"--skip-unreadable"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Emptied old values no release reads, in 1 rows.", "Left 1 values neither key opens as they were.", "Keep every earlier key"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %q", want, out.String())
		}
	}
	// Again, or with the keys the wrong way round, it changes nothing and
	// does not read as a change that was made.
	out.Reset()
	if err := Rekey(ctx, bundledConfig(t), []string{"--skip-unreadable"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "wrong way round") || strings.Contains(out.String(), "Nothing is left") {
		t.Errorf("a second run says %q", out.String())
	}
}

// A value an instance still on the old key writes during the change, before
// its table is read, is moved with the rest.
func TestRekeyMovesAValueWrittenDuringIt(t *testing.T) {
	ctx := context.Background()
	setConfigEnv(t)
	dsn := filepath.Join(t.TempDir(), "agentrq.db")
	t.Setenv("AGENTRQ_SQLITE_DSN", dsn)
	withAddOns(t)
	old, next := ownKey(t), ownKey(t)
	t.Setenv(newKeyEnv, old)
	cfg, err := Load(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.DB.Close(ctx)
	// A trigger stands for an instance still on the old key, which writes as
	// soon as the change has written.
	late, err := (&addOnServices{tokenKey: old}).seal("late")
	if err != nil {
		t.Fatal(err)
	}
	trigger := "CREATE TRIGGER late AFTER UPDATE ON _app_configurations BEGIN INSERT OR IGNORE INTO hook_registrations (id, user_id, hook_id, name, enabled, token_hash, inputs, routes) VALUES (9, 1, 1, 'late', 1, '', '" + late + "', '{}'); END"
	if err := cfg.DB.Conn(ctx).Exec(trigger).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv(newKeyEnv, next+","+old)
	var out bytes.Buffer
	if err := Rekey(ctx, bundledConfig(t), nil, &out); err != nil {
		t.Fatalf("rekey = %q, %v", out.String(), err)
	}
	var reg model.HookRegistration
	if err := cfg.DB.Conn(ctx).First(&reg, 9).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := (&addOnServices{tokenKey: next}).open(reg.Inputs); err != nil || got != "late" {
		t.Errorf("the value written during the change: %v", err)
	}
}

// secretColumn names a column that could hold a secret.
var secretColumn = regexp.MustCompile(`(?i)nonce|secret|token|password|inputs|encrypted|sealed|credential|private|_key$`)

// plainColumns are the columns so named that hold nothing encrypted.
var plainColumns = map[string]string{
	"_app_configurations.config_key":    "a block's name",
	"account_import_jobs.file_key":      "a path in storage",
	"_app_admin_oidc.token_url":         "the provider's address",
	"deleted_files.storage_key":         "a path in storage",
	"hooks.blob_key":                    "a path in storage",
	"hook_delivery_keys.dedup_key":      "an id a request carries, or a hash of it",
	"hook_registrations.token_hash":     "a bcrypt hash",
	"machines.token_hash":               "a bcrypt hash",
	"machines.next_token_hash":          "a bcrypt hash",
	"messages.client_key":               "a random id the page gives a message, not a secret",
	"sessions.token_key":                "a fingerprint, made again at the next start",
	"telemetry_aggregations.period_key": "a date",
}

// A column that holds an encrypted value and is not in rekey.CoreColumns is
// left under the old key, and unreadable once that key is gone.
func TestEveryColumnThatLooksSealedIsListed(t *testing.T) {
	listed := map[string]bool{}
	for _, c := range rekey.CoreColumns() {
		listed[c.Table+"."+c.Name] = true
		if c.Nonce != "" {
			listed[c.Table+"."+c.Nonce] = true
		}
	}
	cache := &sync.Map{}
	seen, looked := map[string]bool{}, map[string]bool{}
	for _, m := range model.Migrated() {
		s, err := schema.Parse(m, cache, schema.NamingStrategy{})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range s.Fields {
			name := s.Table + "." + f.DBName
			seen[name] = true
			if f.DBName == "" || f.GORMDataType != schema.String || !secretColumn.MatchString(f.DBName) {
				continue
			}
			looked[name] = true
			if !listed[name] && plainColumns[name] == "" {
				t.Errorf("%s looks like a secret: add it to rekey.CoreColumns if it is encrypted, or to plainColumns with what it holds", name)
			}
		}
	}
	for name := range listed {
		if !seen[name] && !strings.HasSuffix(name, ".val") && !strings.HasPrefix(name, "_app_configuration") {
			t.Errorf("%s is listed and no model has it", name)
		}
	}
	for name := range plainColumns {
		if !looked[name] {
			t.Errorf("%s is in plainColumns and no column there looks like a secret", name)
		}
	}
}

// encrypting are the functions that encrypt, and the columns what each
// encrypts is stored in: every one is in rekey.CoreColumns, or an add-on's.
var encrypting = map[string]string{
	"internal/app/addon_host.go:seal":                     "an add-on's Sealed columns",
	"internal/controller/appadmin/appadmin.go:UpdateOIDC": "_app_admin_oidc.client_secret",
	"internal/controller/appadmin/appadmin.go:resealed":   "_app_admin_oidc.client_secret",
	"internal/controller/appconfig/appconfig.go:row":      "_app_configurations.val",
	"internal/controller/crud/gitlab.go:sealGitLabToken":  "gitlab_connections.access_token, refresh_token",
	"internal/controller/hook/registration.go:apply":      "hook_registrations.inputs",
	"internal/controller/rekey/rekey.go:one":              "whatever it read",
	"internal/controller/slack/slack.go:ConnectWorkspace": "slack_workspace_links.access_token",
}

// A new call that encrypts says here where it stores, so a new column cannot
// be missed for the name it has.
func TestEveryEncryptionIsKnown(t *testing.T) {
	found := map[string]bool{}
	files := token.NewFileSet()
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/service/security/") || strings.HasPrefix(rel, "internal/service/mocks/") {
			return nil
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if sel.Sel.Name == "Encrypt" {
						found[rel+":"+fn.Name.Name] = true
					}
					// security.Decrypt takes one key; a reader takes the pair,
					// security.Keys, or it cannot read while the key changes.
					if x, ok := sel.X.(*ast.Ident); ok && x.Name == "security" && sel.Sel.Name == "Decrypt" && rel != "internal/controller/rekey/rekey.go" {
						t.Errorf("%s:%s reads with one key: use security.Keys", rel, fn.Name.Name)
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for call := range found {
		if encrypting[call] == "" {
			t.Errorf("%s encrypts: say in encrypting where that is stored, and add a new column to rekey.CoreColumns", call)
		}
	}
	for call := range encrypting {
		if !found[call] {
			t.Errorf("%s no longer encrypts: take it out of encrypting", call)
		}
	}
}

// Whatever is given the key is given the other one too, or it could not read
// what that one wrote. A fingerprint is never read back: one made with a former
// key is made again at the next start.
func TestTheOtherKeyGoesWhereTheKeyGoes(t *testing.T) {
	var key, other []string
	files := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if fn, ok := n.(*ast.FuncDecl); ok && fn.Name.Name == "LoadConfig" {
				return false // where the other key comes from
			}
			if call, ok := n.(*ast.CallExpr); ok {
				if types.ExprString(call.Fun) == "security.SecretFingerprint" {
					return false
				}
			}
			if sel, ok := n.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "SecretsEncryptionKey":
					key = append(key, name)
				case "SecretsEncryptionOtherKey":
					other = append(other, name)
				}
			}
			return true
		})
	}
	// The built-in key stands in for the current one only.
	key = slices.DeleteFunc(key, func(name string) bool { return name == "built_in_key.go" })
	if len(key) < 7 || !slices.Equal(key, other) {
		t.Errorf("the key is used in %v, the other one in %v", key, other)
	}
}

// An add-on's value opens under either key, and is sealed with the current one.
func TestAddOnValuesUnderEitherKey(t *testing.T) {
	old, next := ownKey(t), ownKey(t)
	before, both := &addOnServices{tokenKey: old}, &addOnServices{tokenKey: next, otherKey: old}
	sealed, err := before.seal("value")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := both.open(sealed); err != nil || got != "value" {
		t.Errorf("an old value: %v", err)
	}
	if sealed, err = both.seal("value"); err != nil {
		t.Fatal(err)
	}
	if got, err := (&addOnServices{tokenKey: next}).open(sealed); err != nil || got != "value" {
		t.Errorf("a new value: %v", err)
	}
}

// What a change failed with is answered, and what it did is said all the same
// when it was made.
func TestReportChange(t *testing.T) {
	res := rekey.Result{Tables: []rekey.Count{{Table: "hook_registrations", Other: 3}}}
	uncounted := errors.Join(rekey.ErrUncounted, errors.New("gone"))
	left := res
	left.Left = 2
	for _, tc := range []struct {
		name string
		res  rekey.Result
		err  error
		want error
		says bool
	}{
		{"refused", rekey.Result{}, rekey.ErrNoOtherKey, rekey.ErrNoOtherKey, false},
		{"stopped", res, rekey.ErrChanged, rekey.ErrChanged, false},
		{"uncounted", res, uncounted, rekey.ErrUncounted, true},
		{"written meanwhile", left, nil, errLeft, true},
	} {
		var out bytes.Buffer
		if err := reportChange(&out, tc.res, tc.err); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if strings.Contains(out.String(), "Encrypted 3 values") != tc.says {
			t.Errorf("%s: said %q", tc.name, out.String())
		}
		if strings.Contains(out.String(), "Nothing is left") {
			t.Errorf("%s: said nothing is left", tc.name)
		}
	}
}

// A declaration changed after it was registered is refused, not skipped.
func TestRekeyRefusesABrokenDeclaration(t *testing.T) {
	declared := &addon.Sealed{}
	withAddOns(t, vault(declared))
	declared.Columns = []addon.SealedColumn{{Model: &vaultItem{}, Column: "gone"}}
	if _, _, err := sealedColumns(); err == nil || !strings.Contains(err.Error(), "no text column") {
		t.Errorf("sealed columns = %v", err)
	}
}
