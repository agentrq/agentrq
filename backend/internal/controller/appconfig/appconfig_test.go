// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/region"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const testKey = "a-key-of-this-test-servers-own-x"

type dbConn struct{ db *gorm.DB }

func (c dbConn) Conn(context.Context) *gorm.DB { return c.db }
func (c dbConn) Close(context.Context)         {}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&model.AppConfiguration{}, &model.AppConfigurationHistory{}, &model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func testBase(t *testing.T, yaml string) config.Service {
	t.Helper()
	t.Setenv("ENV", "development")
	svc, err := config.NewFS(fstest.MapFS{
		"_config/base.yaml":        {Data: []byte(yaml)},
		"_config/development.yaml": {Data: []byte("")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

const baseYAML = `
auth:
  jwtSecret: jwt
  rootAccessToken: root
  secretsEncryptionKey: key
smtp:
  host: mail
  port: 587
memory:
  maxFileSize: 1048576
postgres:
  dsn: host=db
sqlite:
  dsn: ./x.db
idgen:
  node: 3
`

func newTestController(t *testing.T, db *gorm.DB, base config.Service, check func(config.Service) error) Controller {
	t.Helper()
	if check == nil {
		check = func(config.Service) error { return nil }
	}
	c, err := New(Params{DB: dbConn{db}, Base: base, Key: testKey, Check: check})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func plainRows(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	var rows []model.AppConfiguration
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		plain, err := security.Decrypt(r.Val, testKey, r.Nonce)
		if err != nil {
			t.Fatalf("%s: %v", r.ConfigKey, err)
		}
		out[r.ConfigKey] = plain
	}
	return out
}

func TestNewRefusesAKeyAESCannotUse(t *testing.T) {
	if _, err := New(Params{Key: "short"}); err == nil || !strings.Contains(err.Error(), "must be 32 bytes, not 5") {
		t.Fatalf("New with a short key: %v", err)
	}
	if _, err := New(Params{Key: testKey, OtherKey: "short"}); err == nil || !strings.Contains(err.Error(), "32 bytes, not 5") {
		t.Fatalf("New with a short other key: %v", err)
	}
}

func TestTheTableName(t *testing.T) {
	if got := (model.AppConfiguration{}).TableName(); got != "_app_configurations" {
		t.Fatalf("TableName = %q", got)
	}
	if got := (model.AppConfigurationHistory{}).TableName(); got != "_app_configuration_histories" {
		t.Fatalf("TableName = %q", got)
	}
}

// The first start stores every block from yaml and env vars, encrypted, apart
// from the database's own blocks, idgen and the two auth secrets.
func TestLoadSeedsTheBlocksFromYAML(t *testing.T) {
	db := testDB(t)
	c := newTestController(t, db, testBase(t, baseYAML), nil)
	svc, err := c.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	rows := plainRows(t, db)
	want := map[string]string{
		"auth":   `{"jwtSecret":"jwt"}`,
		"memory": `{"maxFileSize":1048576}`,
		"smtp":   `{"host":"mail","port":587}`,
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %v", rows)
	}
	for k, v := range want {
		if rows[k] != v {
			t.Errorf("%s = %s, want %s", k, rows[k], v)
		}
	}
	var raw []model.AppConfiguration
	db.Find(&raw)
	for _, r := range raw {
		if strings.Contains(r.Val, "mail") || len(r.Nonce) != 24 {
			t.Errorf("%s is not encrypted: %+v", r.ConfigKey, r)
		}
	}

	var auth struct {
		JWTSecret            string `yaml:"jwtSecret"`
		RootAccessToken      string `yaml:"rootAccessToken"`
		SecretsEncryptionKey string `yaml:"secretsEncryptionKey"`
	}
	if err := svc.Populate("auth", &auth); err != nil || auth.JWTSecret != "jwt" || auth.RootAccessToken != "root" || auth.SecretsEncryptionKey != "key" {
		t.Fatalf("auth = %+v, %v", auth, err)
	}
}

// After the first start, a stored block wins over yaml and env vars, and a
// setting it lacks keeps the yaml's value.
func TestLoadPrefersTheStoredBlocks(t *testing.T) {
	db := testDB(t)
	first := newTestController(t, db, testBase(t, baseYAML), nil)
	if _, err := first.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"port":2525}`)}); err != nil {
		t.Fatal(err)
	}

	changed := strings.Replace(baseYAML, "host: mail", "host: other\n  from: me@x", 1)
	svc, err := newTestController(t, db, testBase(t, changed), nil).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var smtp struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
		From string `yaml:"from"`
	}
	if err := svc.Populate("smtp", &smtp); err != nil || smtp.Host != "other" || smtp.Port != 2525 || smtp.From != "me@x" {
		t.Fatalf("smtp = %+v, %v", smtp, err)
	}
}

// A stored block gains the settings yaml added since, with yaml's value, and
// keeps the ones yaml dropped, unread; a stored value is kept, in a group too. An
// up-to-date block is not written again.
func TestLoadBringsStoredBlocksUpToDate(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	withGroup := strings.Replace(baseYAML, "  port: 587", "  port: 587\n  tls:\n    on: false", 1)
	if _, err := newTestController(t, db, testBase(t, withGroup), nil).Load(ctx); err != nil {
		t.Fatal(err)
	}
	c := newTestController(t, db, testBase(t, withGroup), nil)
	if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"host":"admin","port":2525,"tls":{"on":true}}`)}); err != nil {
		t.Fatal(err)
	}

	changed := strings.NewReplacer(
		"  jwtSecret: jwt", "  apiJwtSecret: api\n  mcpJwtSecret: mcp",
		"    on: false", "    on: false\n    ca: pem",
	).Replace(withGroup)
	writes := 0
	db.Callback().Create().Before("gorm:create").Register("count", func(*gorm.DB) { writes++ })
	svc, err := newTestController(t, db, testBase(t, changed), nil).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows := plainRows(t, db)
	for k, want := range map[string]string{
		"auth":   `{"apiJwtSecret":"api","jwtSecret":"jwt","mcpJwtSecret":"mcp"}`,
		"smtp":   `{"host":"admin","port":2525,"tls":{"ca":"pem","on":true}}`,
		"memory": `{"maxFileSize":1048576}`,
	} {
		if rows[k] != want {
			t.Errorf("%s = %s, want %s", k, rows[k], want)
		}
	}
	if rows[setAsideKey] != `{"auth":{"jwtSecret":"jwt"}}` {
		t.Errorf("set aside = %s", rows[setAsideKey])
	}
	if writes != 3 {
		t.Errorf("%d writes, want 3, with what was set aside: memory is up to date", writes)
	}
	var auth struct {
		APIJWTSecret string `yaml:"apiJwtSecret"`
	}
	if err := svc.Populate("auth", &auth); err != nil || auth.APIJWTSecret != "api" {
		t.Fatalf("auth = %+v, %v", auth, err)
	}

	// The next start finds nothing to change.
	writes = 0
	if _, err := newTestController(t, db, testBase(t, changed), nil).Load(ctx); err != nil || writes != 0 {
		t.Fatalf("second load: %d writes, %v", writes, err)
	}
}

// A row carrying an env-only field, written by hand, never overrides the env.
func TestLoadIgnoresStoredEnvOnlyFields(t *testing.T) {
	db := testDB(t)
	c := newTestController(t, db, testBase(t, baseYAML), nil).(*controller)
	row := c.row("auth", map[string]any{"jwtSecret": "x", "rootAccessToken": "hijack"})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	svc, err := c.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var auth struct {
		JWTSecret       string `yaml:"jwtSecret"`
		RootAccessToken string `yaml:"rootAccessToken"`
	}
	if err := svc.Populate("auth", &auth); err != nil || auth.JWTSecret != "x" || auth.RootAccessToken != "root" {
		t.Fatalf("auth = %+v, %v", auth, err)
	}
}

func TestLoadErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("a row another key encrypted", func(t *testing.T) {
		db := testDB(t)
		val, nonce, _ := security.Encrypt(`{}`, "fedcba9876543210fedcba9876543210")
		db.Create(&model.AppConfiguration{ConfigKey: "smtp", Val: val, Nonce: nonce})
		_, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx)
		if err == nil || !strings.Contains(err.Error(), "config smtp: cannot decrypt it with auth.secretsEncryptionKey") {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("a row that is not an object", func(t *testing.T) {
		db := testDB(t)
		val, nonce, _ := security.Encrypt(`[1]`, testKey)
		db.Create(&model.AppConfiguration{ConfigKey: "smtp", Val: val, Nonce: nonce})
		_, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx)
		if err == nil || !strings.HasPrefix(err.Error(), "config smtp: ") {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("no table", func(t *testing.T) {
		db := testDB(t)
		db.Migrator().DropTable(&model.AppConfiguration{})
		_, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx)
		if err == nil || !strings.HasPrefix(err.Error(), "read config: ") {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("a block that cannot be read", func(t *testing.T) {
		db := testDB(t)
		// Whichever block the overlay reads first is the one named.
		_, err := newTestController(t, db, failingConfig{testBase(t, baseYAML)}, nil).Load(ctx)
		if err == nil || !strings.HasSuffix(err.Error(), ": unreadable") {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("a seed the database refuses", func(t *testing.T) {
		db := testDB(t)
		db.Callback().Create().Before("gorm:create").Register("refuse", func(tx *gorm.DB) { tx.AddError(errors.New("disk full")) })
		_, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx)
		if err == nil || err.Error() != "store config auth: disk full" {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("an update the database refuses", func(t *testing.T) {
		db := testDB(t)
		if _, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx); err != nil {
			t.Fatal(err)
		}
		db.Callback().Create().Before("gorm:create").Register("refuse", func(tx *gorm.DB) { tx.AddError(errors.New("disk full")) })
		changed := strings.Replace(baseYAML, "  port: 587", "  port: 587\n  from: me", 1)
		_, err := newTestController(t, db, testBase(t, changed), nil).Load(ctx)
		if err == nil || err.Error() != "store config smtp: disk full" {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("the read back after seeding", func(t *testing.T) {
		db := testDB(t)
		reads := 0
		// After the three that say whether the server is new, and Change's.
		db.Callback().Query().Before("gorm:query").Register("fifth", func(tx *gorm.DB) {
			if reads++; reads == 5 {
				tx.AddError(errors.New("connection lost"))
			}
		})
		_, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(ctx)
		if err == nil || err.Error() != "read config: connection lost" {
			t.Fatalf("Load: %v", err)
		}
		if rows := plainRows(t, db); len(rows) == 0 {
			t.Error("the read that failed was one before the seeding")
		}
	})

	t.Run("a stored block the overlay cannot lay", func(t *testing.T) {
		db := testDB(t)
		c := newTestController(t, db, testBase(t, baseYAML), nil)
		if _, err := c.Load(ctx); err != nil {
			t.Fatal(err)
		}
		// Whichever block the overlay reads first is the one named.
		_, err := newTestController(t, db, failingConfig{testBase(t, baseYAML)}, nil).Load(ctx)
		if err == nil || !strings.HasSuffix(err.Error(), ": unreadable") {
			t.Fatalf("Load: %v", err)
		}
	})
}

// failingConfig fails every Populate.
type failingConfig struct{ config.Service }

func (failingConfig) Populate(string, any) error { return errors.New("unreadable") }

func TestListAndUpdate(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	var checked config.Service
	c := newTestController(t, db, testBase(t, strings.Replace(baseYAML, "  jwtSecret: jwt\n", "  jwtSecret: jwt\n  n: null\n", 1)), func(svc config.Service) error {
		checked = svc
		var mem struct {
			MaxFileSize int `yaml:"maxFileSize"`
		}
		if err := svc.Populate("memory", &mem); err != nil {
			return err
		}
		if mem.MaxFileSize < 0 {
			return errors.New("memory.maxFileSize: negative")
		}
		return nil
	})
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}

	list, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, b := range list {
		keys = append(keys, b.Key+"="+string(b.Value))
	}
	if got := strings.Join(keys, " "); got != `auth={"jwtSecret":"••••••••","n":null} memory={"maxFileSize":1048576} smtp={"host":"mail","port":587}` {
		t.Fatalf("List = %s", got)
	}

	got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(`{"jwtSecret":"new","secretsEncryptionKey":"stolen","n":12345678901234567890}`)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"jwtSecret":"••••••••","n":12345678901234567890}`; string(got.Value) != want {
		t.Fatalf("Update = %s, want %s", got.Value, want)
	}
	// For the audit trail: what changed, the secret only as set.
	if want := `[{"field":"jwtSecret","before":"••••••••","after":"••••••••"},{"field":"n","before":null,"after":12345678901234567890}]`; string(got.Changes) != want {
		t.Fatalf("Changes = %s, want %s", got.Changes, want)
	}
	if rows := plainRows(t, db); rows["auth"] != `{"jwtSecret":"new","n":12345678901234567890}` {
		t.Fatalf("stored auth = %s", rows["auth"])
	}
	var auth struct {
		JWTSecret string `yaml:"jwtSecret"`
	}
	if checked.Populate("auth", &auth); auth.JWTSecret != "new" {
		t.Fatalf("Check saw auth = %+v", auth)
	}

	if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "memory", Value: json.RawMessage(`{"maxFileSize":-1}`)}); !isRefused(err, "memory.maxFileSize: negative") {
		t.Fatalf("Update with a value Check refuses: %v", err)
	}
	if rows := plainRows(t, db); rows["memory"] != `{"maxFileSize":1048576}` {
		t.Fatalf("a refused block was stored: %s", rows["memory"])
	}
	for _, v := range []string{`[1]`, `"x"`, `null`, `{`} {
		if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(v)}); !isRefused(err, "smtp: the value must be a JSON object") {
			t.Errorf("Update with %s: %v", v, err)
		}
	}
	for _, key := range []string{"postgres", "sqlite", "idgen", "nope"} {
		if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: key, Value: json.RawMessage(`{}`)}); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("Update %s: %v", key, err)
		}
	}
}

// A secret never leaves the server, and a save cannot overwrite one by
// mistake: the mask, or leaving it out, keeps it; only a new value replaces
// it, and an empty one clears it. Nested blocks alike.
func TestSecretsAreMaskedAndKept(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	yaml := `
smtp:
  host: mail
  password: pw$%#!
  unsetToken: ""
s3:
  bucket: b
  creds:
    secretAccessKey: sk
    accessKey: ak
license:
  edition: commercial
  key: lk
webhooks:
  licenseKey: wk
`
	c := newTestController(t, db, testBase(t, yaml), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := c.List(ctx)
	shown := map[string]string{}
	for _, b := range list {
		shown[b.Key] = string(b.Value)
	}
	if shown["smtp"] != `{"host":"mail","password":"••••••••","unsetToken":""}` || shown["s3"] != `{"bucket":"b","creds":{"accessKey":"ak","secretAccessKey":"••••••••"}}` {
		t.Fatalf("List = %v", shown)
	}
	if shown["license"] != `{"edition":"commercial","key":"••••••••"}` || shown["webhooks"] != `{"licenseKey":"••••••••"}` {
		t.Fatalf("license keys shown: %v", shown)
	}

	update := func(key, value string) string {
		t.Helper()
		got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: key, Value: json.RawMessage(value)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got.Value), "pw$") || strings.Contains(string(got.Value), "new-pw") {
			t.Fatalf("Update sent a secret back: %s", got.Value)
		}
		return plainRows(t, db)[key]
	}
	// Saved as shown: the mask keeps the secret.
	if got := update("smtp", `{"host":"mail2","password":"••••••••","unsetToken":""}`); got != `{"host":"mail2","password":"pw$%#!","unsetToken":""}` {
		t.Fatalf("mask: %s", got)
	}
	// Left out: kept too.
	if got := update("smtp", `{"host":"mail3"}`); got != `{"host":"mail3","password":"pw$%#!","unsetToken":""}` {
		t.Fatalf("left out: %s", got)
	}
	// A mask with nothing behind it is unset, never stored as the mask.
	if got := update("smtp", `{"host":"mail3","unsetToken":"••••••••"}`); got != `{"host":"mail3","password":"pw$%#!","unsetToken":""}` {
		t.Fatalf("mask over nothing: %s", got)
	}
	// A new value replaces it; an empty one clears it.
	if got := update("smtp", `{"password":"new-pw"}`); got != `{"password":"new-pw","unsetToken":""}` {
		t.Fatalf("new value: %s", got)
	}
	if got := update("smtp", `{"password":""}`); got != `{"password":"","unsetToken":""}` {
		t.Fatalf("cleared: %s", got)
	}
	// Nested: kept when its group is sent masked, or left out.
	if got := update("s3", `{"bucket":"b2","creds":{"accessKey":"ak2","secretAccessKey":"••••••••"}}`); got != `{"bucket":"b2","creds":{"accessKey":"ak2","secretAccessKey":"sk"}}` {
		t.Fatalf("nested mask: %s", got)
	}
	if got := update("s3", `{"bucket":"b3"}`); got != `{"bucket":"b3","creds":{"secretAccessKey":"sk"}}` {
		t.Fatalf("nested left out: %s", got)
	}
	// A group sent as something else is the operator's to replace.
	if got := update("s3", `{"creds":"none"}`); got != `{"creds":"none"}` {
		t.Fatalf("group replaced: %s", got)
	}
}

// A list of blocks, such as sign-in providers, keeps each one's secrets by
// its id: one renamed or new has none to keep, and one removed is gone.
func TestSecretsInAListAreKeptByID(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	yaml := `
auth:
  oauth2Providers:
    - id: gitlab
      clientSecret: gl-sec
      tokenUrl: https://gl/token
    - id: okta
      clientSecret: ""
    - plain
  other: []
`
	c := newTestController(t, db, testBase(t, yaml), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := c.List(ctx)
	if got := string(list[0].Value); got != `{"oauth2Providers":[{"clientSecret":"••••••••","id":"gitlab","tokenUrl":"https://gl/token"},{"clientSecret":"","id":"okta"},"plain"],"other":[]}` {
		t.Fatalf("List = %s", got)
	}

	update := func(value string) string {
		t.Helper()
		got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(value)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got.Value), "gl-sec") {
			t.Fatalf("Update sent a secret back: %s", got.Value)
		}
		return plainRows(t, db)["auth"]
	}
	// Sent back masked, reordered, with a new one: each keeps its own.
	if got := update(`{"oauth2Providers":[{"id":"new","clientSecret":"n"},{"id":"gitlab","clientSecret":"••••••••"},{"id":"okta","clientSecret":"••••••••"},"plain"]}`); got != `{"oauth2Providers":[{"clientSecret":"n","id":"new"},{"clientSecret":"gl-sec","id":"gitlab"},{"clientSecret":"","id":"okta"},"plain"]}` {
		t.Fatalf("masked: %s", got)
	}
	// Left out of its block: kept.
	if got := update(`{"oauth2Providers":[{"id":"gitlab"}]}`); got != `{"oauth2Providers":[{"clientSecret":"gl-sec","id":"gitlab"}]}` {
		t.Fatalf("left out: %s", got)
	}
	// Renamed, or with no id: nothing to keep, so the mask is unset.
	if got := update(`{"oauth2Providers":[{"id":"gl","clientSecret":"••••••••"},{"clientSecret":"••••••••"}]}`); got != `{"oauth2Providers":[{"clientSecret":"","id":"gl"},{"clientSecret":""}]}` {
		t.Fatalf("renamed: %s", got)
	}
	// A list where none was stored.
	if got := update(`{"other":[{"id":"x","apiKey":"••••••••"}]}`); got != `{"other":[{"apiKey":"","id":"x"}]}` {
		t.Fatalf("new list: %s", got)
	}
}

func isRefused(err error, msg string) bool {
	var refused *entity.AppConfigurationError
	return errors.As(err, &refused) && refused.Message == msg
}

func TestUpdateErrors(t *testing.T) {
	ctx := context.Background()
	rq := entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"port":1}`)}

	t.Run("no table", func(t *testing.T) {
		db := testDB(t)
		c := newTestController(t, db, testBase(t, baseYAML), nil)
		db.Migrator().DropTable(&model.AppConfiguration{})
		if _, err := c.Update(ctx, rq); err == nil || !strings.HasPrefix(err.Error(), "read config: ") {
			t.Fatalf("Update: %v", err)
		}
	})

	t.Run("a base the overlay cannot read", func(t *testing.T) {
		db := testDB(t)
		c := newTestController(t, db, failingConfig{testBase(t, baseYAML)}, nil)
		if _, err := c.Update(ctx, rq); !isRefused(err, "smtp: unreadable") {
			t.Fatalf("Update: %v", err)
		}
	})

	t.Run("a write the database refuses", func(t *testing.T) {
		db := testDB(t)
		c := newTestController(t, db, testBase(t, baseYAML), nil)
		db.Callback().Create().Before("gorm:create").Register("refuse", func(tx *gorm.DB) { tx.AddError(errors.New("disk full")) })
		if _, err := c.Update(ctx, rq); err == nil || err.Error() != "disk full" {
			t.Fatalf("Update: %v", err)
		}
	})

	t.Run("List with no table", func(t *testing.T) {
		db := testDB(t)
		c := newTestController(t, db, testBase(t, baseYAML), nil)
		db.Migrator().DropTable(&model.AppConfiguration{})
		if _, err := c.List(ctx); err == nil {
			t.Fatal("List with no table succeeded")
		}
	})
}

// An add-on's block names the add-on, and its license; the server's own
// blocks name none.
func TestAnAddOnsBlockNamesItsAddOn(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	notes := entity.AppConfigurationAddOn{Name: "notes", License: "PolyForm Noncommercial License 1.0.0", LicenseURL: "https://polyformproject.org/licenses/noncommercial/1.0.0", LicenseEmail: "hi@example.com", LicenseSubject: "Commercial License for Notes Add-on"}
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, baseYAML), Key: testKey, Check: func(config.Service) error { return nil },
		AddOns: map[string]entity.AppConfigurationAddOn{"smtp": notes}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if (b.Key == "smtp") != (b.AddOn != nil) || b.AddOn != nil && !reflect.DeepEqual(*b.AddOn, notes) {
			t.Errorf("%s names %+v", b.Key, b.AddOn)
		}
	}
	got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"host":"mail2"}`)})
	if err != nil || got.AddOn == nil || !reflect.DeepEqual(*got.AddOn, notes) {
		t.Fatalf("Update = %+v, %v", got, err)
	}
}

// Whether the server's license covers an add-on is asked at each read, never
// kept, and only for one with a license key of its own.
func TestTheServersLicenseIsAskedAtEachRead(t *testing.T) {
	ctx := context.Background()
	covered := false
	var asked []string
	c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, baseYAML), Key: testKey, Check: func(config.Service) error { return nil },
		AddOns:         map[string]entity.AppConfigurationAddOn{"smtp": {Name: "mail", LicenseField: "password"}, "memory": {Name: "memory"}},
		ServerLicensed: func(block string) bool { asked = append(asked, block); return covered }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{false, true, false} {
		covered, asked = want, nil
		list, err := c.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range list {
			if b.AddOn != nil && b.AddOn.ServerLicensed != (want && b.Key == "smtp") {
				t.Errorf("covered %t: %s is sent %+v", want, b.Key, b.AddOn)
			}
		}
		got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "smtp", Value: json.RawMessage(`{"host":"mail2"}`)})
		if err != nil || got.AddOn.ServerLicensed != want || got.AddOn.LicenseField != "password" {
			t.Errorf("covered %t: Update = %+v, %v", want, got, err)
		}
		if !slices.Equal(asked, []string{"smtp", "smtp"}) {
			t.Errorf("asked of %v", asked)
		}
	}
}

func TestUpdateTellsSavedOfTheBlock(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	var key string
	var size int
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, baseYAML), Key: testKey, Check: func(config.Service) error { return nil },
		Saved: func(k string, next config.Service) bool {
			var mem struct {
				MaxFileSize int `yaml:"maxFileSize"`
			}
			_ = next.Populate("memory", &mem)
			key, size = k, mem.MaxFileSize
			return false
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "memory", Value: json.RawMessage(`{"maxFileSize":7}`)}); err != nil {
		t.Fatal(err)
	}
	if key != "memory" || size != 7 {
		t.Fatalf("saved %q with %d, want memory with 7", key, size)
	}
}

// home reads as the server reads it: no is false, never a word the page would
// take for yes.
func TestTheHomeRegionIsShownAsABoolean(t *testing.T) {
	for word, want := range map[string]bool{"no": false, "off": false, "yes": true} {
		c := newTestController(t, testDB(t), testBase(t, baseYAML+"\nregions:\n  current: eu\n  home: "+word+"\n  list: []\n"), nil)
		if _, err := c.Load(context.Background()); err != nil {
			t.Fatal(err)
		}
		saved, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "regions", Value: json.RawMessage(`{"list":[]}`)})
		if err != nil {
			t.Fatal(err)
		}
		if saved.Env["home"] != want {
			t.Errorf("home: %s is shown as %#v", word, saved.Env["home"])
		}
	}
}

// The admin sees which region the server is in, which a save can't change,
// and no other block's env vars.
func TestTheOwnRegionIsShownAndNeverStored(t *testing.T) {
	db := testDB(t)
	c := newTestController(t, db, testBase(t, baseYAML+`
regions:
  current: us
  home: true
  list: []
`), nil)
	if _, err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := plainRows(t, db)["regions"]; got != `{"list":[]}` {
		t.Fatalf("stored = %s", got)
	}
	blocks, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		if b.Key != "regions" && b.Env != nil {
			t.Errorf("%s shows its env vars: %v", b.Key, b.Env)
		}
		if b.Key == "regions" && (b.Env["current"] != "us" || b.Env["home"] != true || len(b.Env) != 2) {
			t.Errorf("regions env = %v", b.Env)
		}
	}
	saved, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "regions", Value: json.RawMessage(`{"current":"eu","home":false,"list":[{"id":"us","name":"US"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"list":[{"id":"us","name":"US"}]}`; string(saved.Value) != want || saved.Env["current"] != "us" || plainRows(t, db)["regions"] != want {
		t.Fatalf("saved = %s, env %v", saved.Value, saved.Env)
	}
}

// The address sign-in providers are given follows every block that decides
// it, as stored, and only those blocks carry it.
func TestTheAppURLFollowsTheStoredConfig(t *testing.T) {
	ctx := context.Background()
	yaml := baseYAML + "\nregions:\n  current: us\n  home: true\n  list: []\n"
	c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, yaml), Key: testKey, Check: func(config.Service) error { return nil }, AppURL: func(c config.Service) string {
		var r region.Config
		if err := c.Populate("regions", &r); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("https://%d.example", len(r.List))
	}, SignInURLs: func(config.Service) []string { return []string{"https://a.example", "https://b.example"} }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	urls := func() map[string]string {
		t.Helper()
		blocks, err := c.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, b := range blocks {
			if b.AppURL != "" {
				out[b.Key] = b.AppURL
			}
		}
		return out
	}
	if got := urls(); got["regions"] != "https://0.example" || got["smtp"] != "" {
		t.Fatalf("before: %v", got)
	}
	blocks, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		if carries := b.Key == "app" || b.Key == "regions"; carries != (len(b.SignInURLs) == 2) {
			t.Errorf("%s: sign-in URLs %q", b.Key, b.SignInURLs)
		}
	}
	saved, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "regions", Value: json.RawMessage(`{"list":[{"id":"us","name":"US"}]}`)})
	if err != nil || saved.AppURL != "https://1.example" || len(saved.SignInURLs) != 2 {
		t.Fatalf("saved: %+v, %v", saved, err)
	}
	if got := urls(); got["regions"] != "https://1.example" {
		t.Fatalf("after: %v", got)
	}
}

// A block yaml no longer has as settings can't be laid under the stored one.
func TestListRefusesABaseItCannotRead(t *testing.T) {
	db := testDB(t)
	if _, err := newTestController(t, db, testBase(t, baseYAML), nil).Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	broken := newTestController(t, db, testBase(t, strings.Replace(baseYAML, "smtp:\n  host: mail\n  port: 587\n", "smtp: 5\n", 1)), nil)
	if _, err := broken.List(context.Background()); err == nil || !strings.Contains(err.Error(), "smtp") {
		t.Fatalf("err = %v", err)
	}
}

// The app block is sent with the address app.baseUrl left at its default
// takes, when that is not the default itself, and its baseUrl empty while it
// is left so; no other block, and no block without the function, changes.
func TestTheAppBlockCarriesTheDefaultBaseURL(t *testing.T) {
	ctx := context.Background()
	yaml := baseYAML + "app:\n  baseUrl: http://localhost:3000\n  port: 3000\n"
	for _, tc := range []struct {
		name               string
		url                string
		inUse              bool
		wantShown, wantURL string
	}{
		{"left at the default", "https://west.app.example", true, "", "https://west.app.example"},
		{"set", "https://west.app.example", false, "http://localhost:3000", "https://west.app.example"},
		{"no regions", "", true, "http://localhost:3000", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, yaml), Key: testKey, Check: func(config.Service) error { return nil },
				DefaultBaseURL: func(config.Service) (string, bool) { return tc.url, tc.inUse }})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Load(ctx); err != nil {
				t.Fatal(err)
			}
			blocks, err := c.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range blocks {
				if b.Key != "app" {
					if b.DefaultBaseURL != "" {
						t.Errorf("%s carries %q", b.Key, b.DefaultBaseURL)
					}
					continue
				}
				if want := `{"baseUrl":"` + tc.wantShown + `","port":3000}`; string(b.Value) != want || b.DefaultBaseURL != tc.wantURL {
					t.Errorf("app = %s, default %q", b.Value, b.DefaultBaseURL)
				}
			}
		})
	}
	// Without the function, the block is sent as stored.
	c := newTestController(t, testDB(t), testBase(t, yaml), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	saved, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "app", Value: json.RawMessage(`{"baseUrl":"http://localhost:3000","port":3000}`)})
	if err != nil || saved.DefaultBaseURL != "" || string(saved.Value) != `{"baseUrl":"http://localhost:3000","port":3000}` {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
}

// An add-on its env var turned on is on in a config made before its block was
// stored too, and no other block is touched.
func TestOverlayTurnsOnWhatAnEnvVarDoes(t *testing.T) {
	made, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, baseYAML), Key: testKey,
		AddOns: map[string]entity.AppConfigurationAddOn{"smtp": {Name: "mail", EnabledEnv: "AGENTRQ_MAIL_ENABLED"}, "memory": {Name: "memory"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, blocks := range []map[string][]byte{nil, {"smtp": []byte(`{"enabled":false}`), "memory": []byte(`{"enabled":false}`)}} {
		cfg, err := made.(*controller).overlay(blocks)
		if err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]bool{"smtp": true, "memory": false} {
			var b struct{ Enabled bool }
			if err := cfg.Populate(key, &b); err != nil || b.Enabled != want {
				t.Errorf("%s enabled %t, %v; want %t", key, b.Enabled, err, want)
			}
		}
	}
}

// The page is told what a start made of an add-on, and a save can't change the
// enabled of one its env var turned on; the caller's map stays its own.
func TestAnAddOnAnEnvVarTurnedOn(t *testing.T) {
	ctx := context.Background()
	addOns := map[string]entity.AppConfigurationAddOn{"smtp": {Name: "mail", EnabledEnv: "AGENTRQ_MAIL_ENABLED"}}
	c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, baseYAML), Key: testKey, Check: func(config.Service) error { return nil }, AddOns: addOns})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	c.AddOnsBuilt(map[string]string{"smtp": "not licensed"})
	want := entity.AppConfigurationAddOn{Name: "mail", EnabledEnv: "AGENTRQ_MAIL_ENABLED", OffReason: "not licensed"}
	// The block has no enabled stored, which is off.
	got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"host":"mail2","enabled":false}`)})
	if err != nil || !reflect.DeepEqual(*got.AddOn, want) || addOns["smtp"].OffReason != "" {
		t.Fatalf("Update = %+v, %v; the caller's %+v", got, err, addOns)
	}
	_, err = c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"host":"mail2","enabled":true}`)})
	var refused *entity.AppConfigurationError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "smtp.enabled: AGENTRQ_MAIL_ENABLED") {
		t.Errorf("a save that turns it on: %v", err)
	}
	// One that leaves it out keeps what is stored, as a block with a switch has.
	switched := strings.Replace(baseYAML, "smtp:\n", "smtp:\n  enabled: false\n", 1)
	c, err = New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, switched), Key: testKey, Check: func(config.Service) error { return nil }, AddOns: addOns})
	if err != nil || switched == baseYAML {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "smtp", Value: json.RawMessage(`{"host":"mail3"}`)})
	if err != nil || !strings.Contains(string(got.Value), `"enabled":false`) {
		t.Errorf("a save without enabled = %+v, %v", got, err)
	}
}

// An add-on an env var turns on, held off: a save it would still refuse is
// refused, and a rollback leaves
// enabled to the save that can change it.
func TestAnAddOnHeldOff(t *testing.T) {
	ctx := context.Background()
	yaml := strings.Replace(withGoogle+authnBlock, "clientId: env", "clientId: null", 1)
	google := Adoption{FromBlock: "auth", From: []string{"google"}, Block: "authn", To: []string{"google"}}
	check := func(cfg config.Service) error {
		var b struct {
			Enabled bool
			Google  struct {
				ClientSecret string `yaml:"clientSecret"`
			}
		}
		if err := cfg.Populate("authn", &b); err != nil || !b.Enabled || b.Google.ClientSecret != "" {
			return err
		}
		return errors.New("google needs a secret")
	}
	c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, yaml), Key: testKey, Check: check,
		AddOns: map[string]entity.AppConfigurationAddOn{"authn": {Name: "authn", EnabledEnv: "AGENTRQ_AUTHN_ENABLED"}}, Adopts: []Adoption{google},
		CheckAddOn: func(_ string, cfg config.Service) error { return check(cfg) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	c.AddOnsBuilt(nil)
	if got := c.(*controller).addOn("authn"); got.OffReason != "google needs a secret" {
		t.Errorf("held off = %+v", got)
	}
	save := func(id, secret string) error {
		_, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(`{"google":{"clientId":"` + id + `","clientSecret":"` + secret + `"}}`)})
		return err
	}
	var refused *entity.AppConfigurationError
	if err := save("a", ""); !errors.As(err, &refused) || !strings.Contains(err.Error(), "google needs a secret") {
		t.Errorf("a save it still refuses: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if err := save(id, "s"); err != nil {
			t.Fatal(err)
		}
	}
	past, err := c.Histories(ctx)
	if err != nil || len(past.Histories) == 0 {
		t.Fatal(past, err)
	}
	got, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: past.Histories[0].Version, Reason: "why"})
	if err != nil || strings.Contains(string(got.Changes), "enabled") || !strings.Contains(string(got.Changes), "google.clientId") {
		t.Errorf("Rollback = %v, %v", got, err)
	}
	// Nor is one to a version it refuses, which undoes other settings too.
	if past, err = c.Histories(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: past.Histories[len(past.Histories)-1].Version, Reason: "why"}); err != nil {
		t.Errorf("a rollback to a version it refuses: %v", err)
	}
}

// What the server would not start on is not written, neither as a new block nor
// as a setting a release adds to a stored one.
func TestLoadStoresNothingTheServerWouldNotStartOn(t *testing.T) {
	db := testDB(t)
	refused := errors.New("refused")
	load := func(yaml string) error {
		c, err := New(Params{DB: dbConn{db}, Base: testBase(t, yaml), Key: testKey,
			Check: func(config.Service) error { return nil },
			Starts: func(next config.Service) error {
				var smtp struct {
					Port  int    `yaml:"port"`
					Reply string `yaml:"reply"`
				}
				if err := next.Populate("smtp", &smtp); err != nil {
					return err
				}
				if smtp.Port < 0 || smtp.Reply == "bad" {
					return refused
				}
				return nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Load(context.Background())
		return err
	}
	if err := load(strings.Replace(baseYAML, "port: 587", "port: -1", 1)); !errors.Is(err, refused) {
		t.Fatalf("a new block: %v", err)
	}
	if rows := plainRows(t, db); len(rows) != 0 {
		t.Fatalf("stored all the same: %v", rows)
	}
	if err := load(baseYAML); err != nil {
		t.Fatal(err)
	}
	before := plainRows(t, db)
	if err := load(strings.Replace(baseYAML, "port: 587", "port: 587\n  reply: bad", 1)); !errors.Is(err, refused) {
		t.Fatalf("a new setting: %v", err)
	}
	if rows := plainRows(t, db); rows["smtp"] != before["smtp"] {
		t.Errorf("stored all the same: %s", rows["smtp"])
	}
	if err := load(strings.Replace(baseYAML, "port: 587", "port: 587\n  reply: good", 1)); err != nil {
		t.Fatal(err)
	}
	if rows := plainRows(t, db); !strings.Contains(rows["smtp"], `"good"`) {
		t.Errorf("mended: %s", rows["smtp"])
	}
}
