// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"reflect"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// Hooks are the Teams add-on's part in the server's own changes: a deleted
// workspace's shares, memory exclusions and team skill choices go, after its
// row; a reset id moves them and the team log's targets; a deleted Pano
// doc's shares go, after its row. They run whether Teams is on or not, so
// its rows follow the server's while it is off.
func Hooks() addon.Hooks {
	return addon.Hooks{
		WorkspaceDeleted: func(tx *gorm.DB, workspaceID int64) error {
			for _, m := range WorkspaceRows {
				if err := tx.Where("workspace_id = ?", workspaceID).Delete(m).Error; err != nil {
					return err
				}
			}
			return nil
		},
		WorkspaceIDReset: func(tx *gorm.DB, _, oldID, newID int64) error {
			return MoveWorkspaceID(tx, oldID, newID)
		},
		PanoDocDeleted: func(tx *gorm.DB, docID int64) error {
			return tx.Where("doc_id = ?", docID).Delete(&teammodel.PanoDocShare{}).Error
		},
	}
}

// WorkspaceRows are the team tables whose workspace_id names a workspace of
// an account's.
var WorkspaceRows = []any{&teammodel.WorkspaceShare{}, &teammodel.MemoryExclusion{}, &teammodel.TeamSkillChoice{}}

// MoveWorkspaceID moves the team rows that name a workspace, and the team
// log's targets, from its old id to its new one, in tx. A row moved already
// is left as it is, so moving again by the same reset changes nothing.
func MoveWorkspaceID(tx *gorm.DB, oldID, newID int64) error {
	for _, m := range WorkspaceRows {
		// A fresh model each time, as the server's reset makes one.
		if err := tx.Model(freshModel(m)).Where("workspace_id = ?", oldID).UpdateColumn("workspace_id", newID).Error; err != nil {
			return err
		}
	}
	return tx.Model(&teammodel.TeamManagementActivity{}).Where("target_workspace_id = ?", oldID).UpdateColumn("target_workspace_id", newID).Error
}

// freshModel is a new, empty model of m's type: UpdateColumn writes the new
// id back into the model it is given, and on a table keyed by workspace_id
// the next reset would then match no rows.
func freshModel(m any) any {
	return reflect.New(reflect.TypeOf(m).Elem()).Interface()
}
