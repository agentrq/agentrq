// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBundledJWTSecretRequiresConfiguration(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(filepath.Join("..", "..", "..", "cmd", "server")); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(origWd)

	previous, wasSet := os.LookupEnv("AGENTRQ_AUTH_JWT_SECRET")
	defer func() {
		if wasSet {
			_ = os.Setenv("AGENTRQ_AUTH_JWT_SECRET", previous)
		} else {
			_ = os.Unsetenv("AGENTRQ_AUTH_JWT_SECRET")
		}
	}()
	if err := os.Unsetenv("AGENTRQ_AUTH_JWT_SECRET"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENV", "production")

	loadSecret := func() string {
		svc, err := New()
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			APIJWTSecret string `yaml:"apiJwtSecret"`
			MCPJWTSecret string `yaml:"mcpJwtSecret"`
		}
		if err := svc.Populate("auth", &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.APIJWTSecret != cfg.MCPJWTSecret {
			t.Fatalf("API secret %q and MCP secret %q differ", cfg.APIJWTSecret, cfg.MCPJWTSecret)
		}
		return cfg.APIJWTSecret
	}

	if got := loadSecret(); got != "" {
		t.Fatalf("unset JWT secret resolved to a non-empty value")
	}
	if err := os.Setenv("AGENTRQ_AUTH_JWT_SECRET", "configured-test-secret"); err != nil {
		t.Fatal(err)
	}
	if got := loadSecret(); got != "configured-test-secret" {
		t.Fatalf("configured JWT secret = %q, want configured-test-secret", got)
	}
}

func TestConfig(t *testing.T) {
	// Create temporary _config directory
	tmpDir, err := os.MkdirTemp("", "config_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	oldConfigPath := _configPath
	// We can't change _configPath because it's a constant.
	// But we can change working directory!

	origWd, _ := os.Getwd()
	os.Chdir(tmpDir)
	defer os.Chdir(origWd)

	// Setup _config
	os.Mkdir("_config", 0755)

	baseYaml := `
app:
  name: "BaseApp"
database:
  host: "localhost"
  port: 5432
`
	devYaml := `
app:
  name: "DevApp"
database:
  port: ${DB_PORT:5433}
`
	os.WriteFile("_config/base.yaml", []byte(baseYaml), 0644)
	os.WriteFile("_config/development.yaml", []byte(devYaml), 0644)

	t.Run("NewAndPopulate", func(t *testing.T) {
		os.Setenv("DB_PORT", "9999")
		defer os.Unsetenv("DB_PORT")

		s, err := New()
		if err != nil {
			t.Fatalf("failed to init config: %v", err)
		}

		if s.App() != "AgentRQ" {
			t.Errorf("App mismatch: %s", s.App())
		}
		if s.AppShortName() != "agentrq" {
			t.Errorf("AppShortName mismatch: %s", s.AppShortName())
		}
		if s.Version() != "v0.28.8" {
			t.Errorf("Expected version v0.28.8, got %s", s.Version())
		}
		if Release() != strings.TrimPrefix(s.Version(), "v") {
			t.Errorf("Release() = %s, want %s without its v", Release(), s.Version())
		}
		if s.Env() != "development" {
			t.Errorf("Env mismatch: %s", s.Env())
		}

		type DbCfg struct {
			Host string `yaml:"host"`
			Port int    `yaml:"port"`
		}
		var db DbCfg
		err = s.Populate("database", &db)
		if err != nil {
			t.Fatal(err)
		}
		if db.Host != "localhost" {
			t.Errorf("DB Host mismatch: %s", db.Host)
		}
		if db.Port != 9999 {
			t.Errorf("DB Port mismatch: %d", db.Port)
		}

		// Non-existent key
		err = s.Populate("nonexistent", &db)
		if err != nil {
			t.Errorf("unexpected error for missing key: %v", err)
		}

		// Invalid unmarshal
		err = s.Populate("app", func() {})
		if err == nil {
			t.Error("expected error for invalid unmarshal target, got nil")
		}
	})

	t.Run("EnvMethods", func(t *testing.T) {
		s := &service{env: ""}
		if s.Env() != "development" { // should call env() helper
			t.Errorf("expected development env, got %s", s.Env())
		}
	})

	t.Run("EnvVarOverride", func(t *testing.T) {
		os.Setenv("ENV", "production")
		defer os.Unsetenv("ENV")

		prodYaml := `
database:
  host: "prod-db"
`
		os.WriteFile("_config/production.yaml", []byte(prodYaml), 0644)

		s, err := New()
		if err != nil {
			t.Fatal(err)
		}
		if s.Env() != "production" {
			t.Errorf("expected production env, got %s", s.Env())
		}
	})

	t.Run("ErrorPaths", func(t *testing.T) {
		// Test missing files or invalid yaml
		os.Remove("_config/base.yaml")
		_, err := New()
		if err == nil {
			t.Error("expected error for missing base.yaml")
		}

		os.WriteFile("_config/base.yaml", []byte("invalid: yaml: :"), 0644)
		_, err = New()
		if err == nil {
			t.Error("expected error for invalid base.yaml")
		}
	})

	_ = oldConfigPath // avoid unused warning in mind
}

func TestMergeMaps(t *testing.T) {
	a := map[string]any{"k1": "v1", "k2": map[string]any{"s1": "v2"}}
	b := map[string]any{"k1": "v1-over", "k2": map[string]any{"s2": "v3"}}

	merged := mergeMaps(a, b)
	if merged["k1"] != "v1-over" {
		t.Errorf("k1 mismatch: %v", merged["k1"])
	}
	k2 := merged["k2"].(map[string]any)
	if k2["s1"] != "v2" || k2["s2"] != "v3" {
		t.Errorf("k2 merge mismatch: %v", k2)
	}
}

func TestErrError(t *testing.T) {
	var e err = "test error"
	if e.Error() != "test error" {
		t.Errorf("expected 'test error', got %s", e.Error())
	}
}

func TestEnvValuesAreLiteral(t *testing.T) {
	origWd, _ := os.Getwd()
	os.Chdir(t.TempDir())
	defer os.Chdir(origWd)
	os.Mkdir("_config", 0755)

	os.WriteFile("_config/base.yaml", []byte(`
s3:
  bucket: "${T_BUCKET:}"
  secret: "${T_SECRET:}"
  endpoint: ${T_ENDPOINT:}
  region: "${T_REGION:us-east-1}"
  port: ${T_PORT:3000}
  dsn: "host=${T_HOST:localhost} port=5432"
`), 0644)
	os.WriteFile("_config/development.yaml", nil, 0644)

	t.Setenv("T_BUCKET", `"my-bucket"`)
	t.Setenv("T_SECRET", "a\"b: #c\nd")
	t.Setenv("T_ENDPOINT", `'https://s3.example.com'`)
	t.Setenv("T_PORT", "9000")
	t.Setenv("T_HOST", "db")

	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var got struct {
		Bucket   string `yaml:"bucket"`
		Secret   string `yaml:"secret"`
		Endpoint string `yaml:"endpoint"`
		Region   string `yaml:"region"`
		Port     int    `yaml:"port"`
		DSN      string `yaml:"dsn"`
	}
	if err := s.Populate("s3", &got); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"bucket":   {got.Bucket, "my-bucket"},
		"secret":   {got.Secret, "a\"b: #c\nd"},
		"endpoint": {got.Endpoint, "https://s3.example.com"},
		"region":   {got.Region, "us-east-1"},
		"dsn":      {got.DSN, "host=db port=5432"},
	}
	for k, v := range want {
		if v[0] != v[1] {
			t.Errorf("%s = %q, want %q", k, v[0], v[1])
		}
	}
	if got.Port != 9000 {
		t.Errorf("port = %d, want 9000", got.Port)
	}
}

func TestLoadErrors(t *testing.T) {
	origWd, _ := os.Getwd()
	dir := t.TempDir()
	if _, err := load(os.DirFS(dir), "missing.yaml"); err == nil {
		t.Error("expected error for a missing file")
	}
	os.Chdir(dir)
	defer os.Chdir(origWd)
	os.Mkdir("_config", 0755)
	os.WriteFile("_config/base.yaml", []byte("a: b\n"), 0644)
	t.Setenv("ENV", "staging")
	if _, err := New(); err == nil {
		t.Error("expected error for a missing env file")
	}

	os.WriteFile(dir+"/list.yaml", []byte("- a\n- b\n"), 0644)
	if _, err := load(os.DirFS(dir), "list.yaml"); err == nil {
		t.Error("expected error for a non-mapping document")
	}
}

// The server reads its config from the copy built into the binary, not from
// the working directory.
func TestNewFSReadsTheGivenFS(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("ENV", "development")
	svc, err := NewFS(fstest.MapFS{
		"_config/base.yaml":        {Data: []byte("app:\n  port: 1\n  name: base\n")},
		"_config/development.yaml": {Data: []byte("app:\n  port: 2\n")},
	})
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}
	var got struct {
		Port int    `yaml:"port"`
		Name string `yaml:"name"`
	}
	if err := svc.Populate("app", &got); err != nil {
		t.Fatal(err)
	}
	if got.Port != 2 || got.Name != "base" {
		t.Errorf("app = %+v, want port 2 from development.yaml and name from base.yaml", got)
	}
}

// The logs and the metrics name agentrq-pro's release only where the server
// was built as one and runs licensed.
func TestRunningNamesTheProReleaseWhenLicensed(t *testing.T) {
	t.Cleanup(func() { ProVersion = "" })
	for _, tc := range []struct {
		pro      string
		licensed bool
		want     string
	}{
		{"v0.4.2", true, "v0.4.2-0.28.0"},
		{"v0.4.2", false, "v0.28.0"},
		{"", true, "v0.28.0"},
		{"", false, "v0.28.0"},
	} {
		ProVersion = tc.pro
		if got := Running("v0.28.0", tc.licensed); got != tc.want {
			t.Errorf("pro %q, licensed %v: %s, want %s", tc.pro, tc.licensed, got, tc.want)
		}
	}
}

func TestEnvSwitch(t *testing.T) {
	const name = "AGENTRQ_TEST_SWITCH"
	if on, err := EnvSwitch(name); on || err != nil {
		t.Errorf("unset: %v, %v", on, err)
	}
	for val, want := range map[string]bool{"": false, " ": false, "true": true, "TRUE": true, "1": true, `"true"`: true, " true ": true, "false": false, "0": false} {
		t.Setenv(name, val)
		if on, err := EnvSwitch(name); on != want || err != nil {
			t.Errorf("%q: %v, %v", val, on, err)
		}
	}
	t.Setenv(name, "hunter2")
	if on, err := EnvSwitch(name); on || err != ErrNotTrueOrFalse {
		t.Errorf("unreadable: %v, %v", on, err)
	}
}

// A secret from an env var is the text it was written as, while a number yaml
// reads exactly stays one, and other settings are typed as before.
func TestASecretFromEnvKeepsItsText(t *testing.T) {
	t.Setenv("T_LONG", "123456789012345678901234567890")
	t.Setenv("T_ZEROS", "0012345")
	t.Setenv("T_EXACT", "5")
	t.Setenv("T_NULL", "null")
	t.Setenv("T_ON", "True")
	t.Setenv("T_EMPTY", "")
	s, err := NewFS(fstest.MapFS{
		"_config/base.yaml": {Data: []byte(`
b:
  clientSecret: ${T_ZEROS}
  apiKey: ${T_LONG}
  maxTokens: ${T_EXACT}
  password: ${T_EMPTY}
  key: ${T_NULL}
  tokenLogin: ${T_ON}
  tokens:
    - ${T_ZEROS}
    - id: a
      value: ${T_LONG}
  secret:
    inner: ${T_ZEROS}
  tokenUrl: ${T_ZEROS}
  list:
    - token: ${T_ZEROS}
      port: ${T_ZEROS}
`)},
		"_config/development.yaml": {Data: nil},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	if err := s.Populate("b", &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"clientSecret": "0012345", "apiKey": "123456789012345678901234567890", "maxTokens": 5, "password": nil, "key": nil, "tokenLogin": true,
		"tokens": []any{"0012345", map[string]any{"id": "a", "value": "123456789012345678901234567890"}},
		"secret": map[string]any{"inner": 5349}, "tokenUrl": 5349,
		"list": []any{map[string]any{"token": "0012345", "port": 5349}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}
