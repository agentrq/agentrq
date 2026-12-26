// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The names are stored by add-ons, so they never change.
func TestObjectTypes(t *testing.T) {
	want := []ObjectType{"workspace", "machine", "pano", "skill", "event", "workflow", "hook", "hookRegistration"}
	if got := ObjectTypes(); !slices.Equal(got, want) {
		t.Errorf("object types = %q, want %q", got, want)
	}
}

// When a deleted account was deleted is read from the server's record of it,
// for many at once; one that is not deleted is left out.
func TestAccountsDeletedAt(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AccountsDeletedAt(db, []int64{5}); err == nil {
		t.Error("read with no record to read")
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := errors.Join(db.AutoMigrate(&model.AccountDeletion{}), db.Create(&[]model.AccountDeletion{
		{UserID: 5, DeletedAt: at}, {UserID: 6, DeletedAt: at.Add(time.Hour)}, {UserID: 7, DeletedAt: at},
	}).Error); err != nil {
		t.Fatal(err)
	}
	got, err := AccountsDeletedAt(db, []int64{5, 6, 8})
	if err != nil || len(got) != 2 || !got[5].Equal(at) || !got[6].Equal(at.Add(time.Hour)) {
		t.Errorf("deleted at %v, %v", got, err)
	}
	if got, err := AccountsDeletedAt(db, nil); err != nil || len(got) != 0 {
		t.Errorf("no ids: %v, %v", got, err)
	}
}
