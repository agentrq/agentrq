// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// `make dev` gets a key for a database with nothing in it, the same one again
// for the database it made it for, and none for any other that has run.
func TestDevKey(t *testing.T) {
	ctx := context.Background()
	for database, use := range configDatabases(t) {
		t.Run(database, func(t *testing.T) {
			freshEnv(t)
			use(t)
			file := filepath.Join(t.TempDir(), "key")
			dev := func() string {
				t.Helper()
				key, err := DevKey(ctx, bundledConfig(t), file)
				if err != nil {
					t.Fatal(err)
				}
				return key
			}
			start := func(key string) {
				t.Helper()
				t.Setenv(newKeyEnv, key)
				cfg, err := Load(bundledConfig(t))
				if err != nil {
					t.Fatalf("the server does not start on it: %v", err)
				}
				cfg.DB.Close(ctx)
				os.Unsetenv(newKeyEnv)
			}

			// A refused start leaves a database behind, with nothing in it.
			if _, err := Load(bundledConfig(t)); err == nil {
				t.Fatal("a new server started with no key")
			}
			key := dev()
			if len(key) != 32 || security.IsPublishedKey(key) {
				t.Fatalf("a new database got a key of %d characters", len(key))
			}
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("the key file: %v", err)
			}
			if dev() != key {
				t.Error("another key before the first start")
			}
			start(key)
			if dev() != key {
				t.Error("its own database did not get its key")
			}

			// The kept key is of another database: this one is left alone.
			if err := os.WriteFile(file, []byte(ownKey(t)), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := dev(); got != "" {
				t.Error("a key that does not open the database")
			}
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if got := dev(); got != "" {
				t.Error("a new key for a database that has run")
			}
			if _, err := os.Stat(file); err == nil {
				t.Error("a key file was made for it")
			}

			t.Setenv(newKeyEnv, ownKey(t))
			if got := dev(); got != "" {
				t.Error("a key over the one that is set")
			}
		})
	}
}

// The database is read as it is: migrating moves an add-on's data with it.
func TestDevKeyDoesNotMigrate(t *testing.T) {
	ctx := context.Background()
	freshEnv(t)
	dir := t.TempDir()
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(dir, "agentrq.db"))
	key, err := DevKey(ctx, bundledConfig(t), filepath.Join(dir, "key"))
	if err != nil || len(key) != 32 {
		t.Fatalf("a database that is not there yet: %d characters, %v", len(key), err)
	}
	db, err := openDatabase(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	tables, err := db.Conn(ctx).Migrator().GetTables()
	if err != nil || len(tables) != 0 {
		t.Errorf("it made %v, %v", tables, err)
	}
}

func TestDevKeyFails(t *testing.T) {
	ctx := context.Background()
	freshEnv(t)
	dir := t.TempDir()
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(dir, "agentrq.db"))
	if _, err := DevKey(ctx, bundledConfig(t), dir); err == nil {
		t.Error("a key file that cannot be read")
	}
	if _, err := DevKey(ctx, bundledConfig(t), filepath.Join(dir, "no", "such", "key")); err == nil {
		t.Error("a key file that cannot be written")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := DevKey(cancelled, bundledConfig(t), filepath.Join(dir, "key")); err == nil {
		t.Error("a database that cannot be read")
	}
	t.Setenv("AGENTRQ_POSTGRES_ENABLED", "true")
	t.Setenv("AGENTRQ_POSTGRES_DSN", "host=127.0.0.1 port=1 user=nobody dbname=none connect_timeout=2")
	if _, err := DevKey(ctx, bundledConfig(t), filepath.Join(dir, "key")); err == nil {
		t.Error("a database that cannot be opened")
	}
	t.Setenv("AGENTRQ_POSTGRES_ENABLED", "false")
	t.Setenv("AGENTRQ_SQLITE_ENABLED", "false")
	if _, err := DevKey(ctx, bundledConfig(t), filepath.Join(dir, "key")); err == nil {
		t.Error("no database")
	}
	t.Setenv("AGENTRQ_NODE_ID", "not a number")
	if _, err := DevKey(ctx, bundledConfig(t), filepath.Join(dir, "key")); err == nil {
		t.Error("a config that does not read")
	}
}
