// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"reflect"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// teamHooks are core's team code's part in the server's own changes, as an
// add-on's hooks are: a deleted workspace's shares, memory exclusions and
// team skill choices go, after its row; a reset id moves them and the team
// log's targets; a deleted Pano doc's shares go, after its row, and the
// PanoDocUnshared hooks hear it left every team.
func teamHooks() addon.Hooks {
	return addon.Hooks{
		WorkspaceDeleted: func(tx *gorm.DB, workspaceID int64) error {
			for _, m := range teamWorkspaceRows {
				if err := tx.Where("workspace_id = ?", workspaceID).Delete(m).Error; err != nil {
					return err
				}
			}
			return nil
		},
		WorkspaceIDReset: func(tx *gorm.DB, _, oldID, newID int64) error {
			for _, m := range teamWorkspaceRows {
				// A fresh model each time, as ResetWorkspaceID's.
				if err := tx.Model(freshModel(m)).Where("workspace_id = ?", oldID).UpdateColumn("workspace_id", newID).Error; err != nil {
					return err
				}
			}
			return tx.Model(&model.TeamManagementActivity{}).Where("target_workspace_id = ?", oldID).UpdateColumn("target_workspace_id", newID).Error
		},
		PanoDocDeleted: func(tx *gorm.DB, docID int64) error {
			if err := tx.Where("doc_id = ?", docID).Delete(&model.PanoDocShare{}).Error; err != nil {
				return err
			}
			return runHooks(hooks.panoDocUnshared, func(f func(*gorm.DB, int64, int64) error) error { return f(tx, 0, docID) })
		},
	}
}

// teamWorkspaceRows are the team tables whose workspace_id names a
// workspace of an account's.
var teamWorkspaceRows = []any{&model.WorkspaceShare{}, &model.MemoryExclusion{}, &model.TeamSkillChoice{}}

// freshModel is a new, empty model of m's type: UpdateColumn writes the new
// id back into the model it is given, and on a table keyed by workspace_id
// the next reset would then match no rows.
func freshModel(m any) any {
	return reflect.New(reflect.TypeOf(m).Elem()).Interface()
}
