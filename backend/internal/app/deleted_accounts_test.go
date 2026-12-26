// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// A server that cannot read who was deleted does not start: it would take
// their tokens. The row here says it was made at a time no read understands.
func TestAServerThatCannotReadTheDeletedAccountsDoesNotStart(t *testing.T) {
	cfg := testConfig(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(cfg.Storage.StorageDir, "agentrq.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE users (id bigint, email varchar(255), name varchar(255), picture text, created_at datetime, updated_at datetime, deleted_at datetime, PRIMARY KEY (id))").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO users (id, email, created_at, deleted_at) VALUES (5, 'x', 'unreadable', ?)", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
	if _, err := New(cfg); err == nil || !strings.HasPrefix(err.Error(), "deleted accounts: ") {
		t.Errorf("New = %v, want it to say it cannot read the deleted accounts", err)
	}
}

// Over the whole server: an account deleted before the start is refused, and
// one deleted now is refused from its next request, its workspace gone soon
// after. Both with the accounts in the server's own table and in an add-on's.
func TestADeletedAccountIsSignedOutEverywhere(t *testing.T) {
	ada := addon.Account{ID: 6, Email: "ada@example.com", Name: "Ada"}
	t.Run("users", func(t *testing.T) {
		deletedAccountIsSignedOut(t, testConfig(t, signingIn(t)), accounts.Users(), func(db *gorm.DB) error {
			// Deleted on its row alone, as an older version left it.
			gone := model.User{ID: 5, Email: "x", DeletedAt: gorm.DeletedAt{Time: time.Now().UTC(), Valid: true}}
			return errors.Join(db.AutoMigrate(&model.User{}), db.Create(&gone).Error, accounts.Users().Create(db, ada))
		})
	})
	t.Run("add-on", func(t *testing.T) {
		store, keeping := testAccounts(), keepingAccounts(t)
		signing := signingIn(t)
		deletedAccountIsSignedOut(t, testConfig(t, keeping, signing), store, func(db *gorm.DB) error {
			// Deleted on its row alone here too.
			now := time.Now().UTC()
			gone := addon.Account{ID: 5, Email: "x", DeletedAt: &now}
			return errors.Join((addontest.Accounts{}).Migrate(db), store.Create(db, addon.Account{ID: 5, Email: "x"}),
				store.MarkDeleted(db, gone), store.Create(db, ada))
		})
	})
}

// deletedAccountIsSignedOut starts cfg's server over what seed leaves in its
// database: account 5 deleted and account 6 not, kept in store.
func deletedAccountIsSignedOut(t *testing.T, cfg Config, store addon.Accounts, seed func(*gorm.DB) error) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(cfg.Storage.StorageDir, "agentrq.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed(db); err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if err := a.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if code, _ := signedIn(t, a, 5, "GET", "/api/v1/auth/user", nil); code != 401 {
		t.Errorf("an account deleted before the start: %d, want 401", code)
	}
	if code, body := signedIn(t, a, 6, "GET", "/api/v1/auth/user", nil); code != 200 {
		t.Fatalf("GET /auth/user = %d %s", code, body)
	}
	if code, body := signedIn(t, a, 6, "POST", "/api/v1/workspaces", map[string]any{"workspace": map[string]any{"name": "site"}}); code != 201 {
		t.Fatalf("create a workspace: %d %s", code, body)
	}
	if code, _ := signedIn(t, a, 6, "DELETE", "/api/v1/account", map[string]any{"confirmation": "delete"}); code != 422 {
		t.Errorf("a wrong sentence: %d, want 422", code)
	}
	if code, body := signedIn(t, a, 6, "DELETE", "/api/v1/account", map[string]any{"confirmation": "DELETE ALL MY DATA"}); code != 204 {
		t.Fatalf("DELETE /account = %d %s", code, body)
	}
	if code, _ := signedIn(t, a, 6, "GET", "/api/v1/workspaces", nil); code != 401 {
		t.Errorf("a session of the deleted account: %d, want 401", code)
	}
	left := int64(1)
	for deadline := time.Now().Add(10 * time.Second); left != 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := db.Model(&model.Workspace{}).Where("user_id = ?", 6).Count(&left).Error; err != nil {
			t.Fatal(err)
		}
	}
	if left != 0 {
		t.Errorf("%d workspaces left", left)
	}
	if u, err := store.Deleted(db, 6); err != nil || u.Email != model.DeletedEmail(6) || u.Name != "" || u.DeletedAt == nil {
		t.Errorf("the row kept: %+v, %v", u, err)
	}
}

// closes records what closeAccount closed, in order.
type closes struct{ got []string }

func (c *closes) CloseAccount(id, _ string) int { c.got = append(c.got, "acp "+id); return 0 }
func (c *closes) RemoveAccount(id string) int   { c.got = append(c.got, "mcp "+id); return 0 }
func (c *closes) CloseUser(id string)           { c.got = append(c.got, "pages "+id) }

type closesBrowsers struct{ *closes }

func (c closesBrowsers) CloseAccount(id int64) {
	c.got = append(c.got, "browsers "+monoflake.ID(id).String())
}

func TestCloseAccount(t *testing.T) {
	c := &closes{}
	closeAccount(c, c, closesBrowsers{c}, c)(5)
	id := monoflake.ID(5).String()
	if want := []string{"acp " + id, "mcp " + id, "browsers " + id, "pages " + id}; !slices.Equal(c.got, want) {
		t.Errorf("closed %v, want %v", c.got, want)
	}
}
