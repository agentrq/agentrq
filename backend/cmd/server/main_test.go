// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/app"
	"github.com/agentrq/agentrq/backend/internal/repository/postgres"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// The binary carries what the server used to read from beside it.
func TestTheBinaryCarriesTheWebAppAndConfig(t *testing.T) {
	if _, err := fs.Stat(webApp(), "index.html"); err != nil {
		t.Errorf("web app: %v", err)
	}
	for _, name := range []string{"_config/base.yaml", "_config/development.yaml", "_config/production.yaml"} {
		if _, err := fs.Stat(bundled, name); err != nil {
			t.Errorf("config: %v", err)
		}
	}
}

// recorder notes the blocks read.
type recorder struct {
	config.Service
	keys map[string]bool
}

func (r *recorder) Populate(key string, _ any) error {
	r.keys[key] = true
	return nil
}

// A block missing from LoadConfig is silently its zero value: its env vars
// do nothing, with no error anywhere.
func TestLoadConfigReadsEveryBlock(t *testing.T) {
	r := &recorder{keys: map[string]bool{}}
	if _, err := app.LoadConfig(r); err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeOf(app.Config{})
	for i := range typ.NumField() {
		key, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
		if key == "" || key == "-" {
			continue
		}
		if !r.keys[key] {
			t.Errorf("the %q block is never loaded", key)
		}
		delete(r.keys, key)
	}
	for key := range r.keys {
		t.Errorf("loads %q, which app.Config does not have", key)
	}
}

func TestLoadConfigTakesTheEnv(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_TRUSTED_PROXIES", "10.0.0.0/8")
	t.Setenv("AGENTRQ_CLIENT_IP_HEADER", "X-Forwarded-For")
	t.Setenv("AGENTRQ_MCP_OPENAI_APPS_CHALLENGE", "challenge")
	t.Setenv("AGENTRQ_SENTRY_DSN", "https://key@sentry.example.com/1")
	t.Setenv("AGENTRQ_PROMETHEUS_TOKEN", "0123456789abcdef0123456789abcdef")
	svc, err := config.NewFS(bundled)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := app.LoadConfig(svc)
	if err != nil {
		t.Fatal(err)
	}
	// On by default, with limits a first visit to the web app stays under: about
	// 160 requests in half a second, with the service worker's precache.
	if !cfg.Ddos.Enabled || cfg.Ddos.MaxRequestsPerSecond != 200 || cfg.Ddos.BlockDuration != time.Minute {
		t.Errorf("ddos = %+v", cfg.Ddos)
	}
	if !cfg.Ratelimit.Enabled || cfg.Ratelimit.MaxPerIP != 1200 || cfg.Ratelimit.MaxPerUser != 600 || cfg.Ratelimit.Window != time.Minute {
		t.Errorf("ratelimit = %+v", cfg.Ratelimit)
	}
	if cfg.Network.TrustedProxies != "10.0.0.0/8" || cfg.Network.ClientIPHeader != "X-Forwarded-For" || cfg.MCP.OpenAIAppsChallenge != "challenge" {
		t.Errorf("network = %+v, mcp = %+v", cfg.Network, cfg.MCP)
	}
	// Off unless turned on.
	if cfg.Sentry.Enabled || cfg.Sentry.DSN != "https://key@sentry.example.com/1" {
		t.Errorf("sentry = %+v", cfg.Sentry)
	}
	if cfg.Prometheus.Enabled || cfg.Prometheus.Token != "0123456789abcdef0123456789abcdef" {
		t.Errorf("prometheus = %+v", cfg.Prometheus)
	}
}

type failing struct{ config.Service }

func (failing) Populate(string, any) error { return errors.New("bad yaml") }

func TestLoadConfigNamesTheBadBlock(t *testing.T) {
	if _, err := app.LoadConfig(failing{}); err == nil || !strings.HasSuffix(err.Error(), ": bad yaml") {
		t.Errorf("err = %v", err)
	}
}

// The pool's sizes come from the env through the bundled config, and a wrong
// one stops the start before the database is dialed.
func TestPostgresPoolFromTheEnv(t *testing.T) {
	start := func(t *testing.T, open, idle string) error {
		t.Helper()
		t.Setenv("AGENTRQ_POSTGRES_ENABLED", "true")
		// An sslmode the driver cannot read: a start that gets past the sizes
		// stops at once, without dialing.
		t.Setenv("AGENTRQ_POSTGRES_SSL_MODE", "no-such-mode")
		t.Setenv("AGENTRQ_POSTGRES_MAX_OPEN_CONNS", open)
		t.Setenv("AGENTRQ_POSTGRES_MAX_IDLE_CONNS", idle)
		svc, err := config.NewFS(bundled)
		if err != nil {
			t.Fatal(err)
		}
		_, err = postgres.New(postgres.Params{Config: svc})
		return err
	}
	for _, c := range []struct{ name, open, idle, says string }{
		{"not a number", "lots", "", `AGENTRQ_POSTGRES_MAX_OPEN_CONNS is "lots"`},
		{"too small", "0", "", "AGENTRQ_POSTGRES_MAX_OPEN_CONNS is 0"},
		// Read as written, not as YAML would type it: 16, or the default.
		{"hexadecimal", "0x10", "", `AGENTRQ_POSTGRES_MAX_OPEN_CONNS is "0x10"`},
		{"null", "", "null", `AGENTRQ_POSTGRES_MAX_IDLE_CONNS is "null"`},
		{"negative", "", "-1", "AGENTRQ_POSTGRES_MAX_IDLE_CONNS is -1"},
		{"idle above open", "5", "8", "AGENTRQ_POSTGRES_MAX_IDLE_CONNS is 8"},
		// Accepted sizes: the start goes on to read the DSN.
		{"unset", "", "", "postgres.dsn"},
		{"small", "15", "5", "postgres.dsn"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := start(t, c.open, c.idle); err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("err = %v, want it to say %q", err, c.says)
			}
		})
	}
}

// The bundled DSN takes its TLS settings from the env, and a networked
// Postgres is reached only over TLS once they ask for it.
func TestPostgresTLSFromTheEnv(t *testing.T) {
	dsn := func(t *testing.T) *pgconn.Config {
		t.Helper()
		svc, err := config.NewFS(bundled)
		if err != nil {
			t.Fatal(err)
		}
		var pg struct {
			DSN string `yaml:"dsn"`
		}
		if err := svc.Populate("postgres", &pg); err != nil {
			t.Fatal(err)
		}
		cfg, err := pgconn.ParseConfig(pg.DSN)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	t.Run("off by default", func(t *testing.T) {
		if cfg := dsn(t); cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
			t.Errorf("tls = %v, fallbacks = %d", cfg.TLSConfig, len(cfg.Fallbacks))
		}
	})
	t.Run("require", func(t *testing.T) {
		t.Setenv("AGENTRQ_POSTGRES_SSL_MODE", "require")
		if cfg := dsn(t); cfg.TLSConfig == nil || len(cfg.Fallbacks) != 0 {
			t.Errorf("tls = %v, fallbacks = %d: plain text is still possible", cfg.TLSConfig, len(cfg.Fallbacks))
		}
	})
	t.Run("verify-full with a CA file", func(t *testing.T) {
		t.Setenv("AGENTRQ_POSTGRES_HOST", "db.example.com")
		t.Setenv("AGENTRQ_POSTGRES_SSL_MODE", "verify-full")
		t.Setenv("AGENTRQ_POSTGRES_SSL_ROOT_CERT", writeCA(t))
		cfg := dsn(t)
		if cfg.TLSConfig == nil || len(cfg.Fallbacks) != 0 || cfg.TLSConfig.RootCAs == nil || cfg.TLSConfig.ServerName != "db.example.com" {
			t.Errorf("tls = %+v, fallbacks = %d", cfg.TLSConfig, len(cfg.Fallbacks))
		}
	})
}

// The lines a start writes as it reads its config, an adopted setting's audit
// line among them, carry the server's fields.
func TestTheConfigIsLoadedWithTheServersLogger(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_AUTH_JWT_SECRET", "a-test-secret")
	t.Setenv("AGENTRQ_SECRETS_ENCRYPTION_KEY", "a-key-of-this-test-servers-own-x")
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	svc, err := config.NewFS(bundled)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	stderr, logger := os.Stderr, zlog.Logger
	os.Stderr = out
	t.Cleanup(func() {
		os.Stderr, zlog.Logger = stderr, logger
		out.Close()
	})
	cfg, err := load(svc)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DB.Close(context.Background())
	written, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(written), "config: stored the block") {
		t.Fatalf("no config line in the log: %s", written)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(written)), "\n") {
		if !strings.Contains(line, `"service":{"name":`) || !strings.Contains(line, `"deployment":{`) {
			t.Errorf("a line without the server's fields: %s", line)
		}
	}
}

// writeCA writes a self-signed CA certificate, in a folder whose name has a
// space, and returns its path.
func writeCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "my certs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
