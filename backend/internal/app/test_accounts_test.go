// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// testAccounts is the server's store where the test accounts add-on keeps them.
func testAccounts() addon.Accounts { return accounts.WithRoot(addontest.Accounts{}) }

// keepingAccounts has that add-on keep a test server's accounts, beside the
// add-ons the test has registered by now.
func keepingAccounts(t *testing.T) func(*Config) {
	t.Helper()
	// Once: a test with two servers asks twice.
	kept := addontest.AccountsAddOn()
	if !slices.ContainsFunc(addon.Registered(), func(a addon.AddOn) bool { return a.Name == kept.Name }) {
		withAddOns(t, append(addon.Registered(), kept)...)
	}
	return overlaid(t, map[string]string{"addontest": "enabled: true\n"})
}

// seedOldUsers puts accounts in the users table an earlier release kept them
// in, which a server of its own never makes.
func seedOldUsers(t *testing.T, db *gorm.DB, users ...model.User) {
	t.Helper()
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// testRepo is a repository of the test's own on such a server's database.
func testRepo(a *App) base.Repository { return base.NewWithAccounts(a.db, testAccounts) }
