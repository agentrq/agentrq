// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// seedImportPlace has userID's last import have a workspace of its file landed
// as here, and another elsewhere.
func seedImportPlace(t *testing.T, db *gorm.DB, userID, here int64) {
	t.Helper()
	held := fmt.Sprintf(`{"files":[{"exportedAt":"2026-12-07T10:00:00Z","ids":[9007199254740993]}],"workspaces":{"61":%d,"62":63}}`, here)
	if err := db.Create(&model.AccountImport{UserID: userID, Held: held}).Error; err != nil {
		t.Fatal(err)
	}
}

// checkImportPlace is that it is known as want now, and all else is as it was.
func checkImportPlace(t *testing.T, db *gorm.DB, userID, want int64) {
	t.Helper()
	var row model.AccountImport
	if err := db.Take(&row, "user_id = ?", userID).Error; err != nil {
		t.Fatal(err)
	}
	var held struct {
		Files      json.RawMessage
		Workspaces map[int64]int64
	}
	if err := json.Unmarshal([]byte(row.Held), &held); err != nil {
		t.Fatalf("%q: %v", row.Held, err)
	}
	if string(held.Files) != `[{"exportedAt":"2026-12-07T10:00:00Z","ids":[9007199254740993]}]` {
		t.Errorf("the files became %s", held.Files)
	}
	if places := map[int64]int64{61: want, 62: 63}; !reflect.DeepEqual(held.Workspaces, places) {
		t.Errorf("the places are %v, want %v", held.Workspaces, places)
	}
}

func TestResetWorkspaceID_MovesWhereAnImportLanded(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		seedImportPlace(t, db, rsUser, rsOld)
		seedImportPlace(t, db, rsUser+1, rsOld)
		if _, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser); err != nil {
			t.Fatal(err)
		}
		checkImportPlace(t, db, rsUser, rsNew)
		checkImportPlace(t, db, rsUser+1, rsOld)
	})
}

func TestMergeForkIntoParent_MovesWhereAnImportLanded(t *testing.T) {
	db, repo := forkDB(t)
	seedImportPlace(t, db, wfUser, wfFork)
	if _, err := repo.MergeForkIntoParent(context.Background(), wfFork, wfParent); err != nil {
		t.Fatal(err)
	}
	checkImportPlace(t, db, wfUser, wfParent)
}
