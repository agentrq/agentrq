// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"

	"gorm.io/gorm"
)

// A caller reads a row, changes it and writes it back, while others change or
// delete it. So a write names the fields it changed and goes only over a row
// that is still there. Never gorm's Save: it writes every column, putting back
// what was switched off meanwhile, and inserts the row again when it is gone.

const errColumn err = "update: not a column it may write"

// The fields each update may name.
var (
	machineColumns   = map[string]bool{"Name": true, "Enabled": true, "MaxSessions": true}
	workspaceColumns = map[string]bool{
		"Name": true, "Description": true, "ArchivedAt": true, "UnarchivedAt": true, "Icon": true, "NotificationSettings": true,
		"AutoAllowedTools": true, "AllowAllCommands": true, "ClearContextDefault": true,
		"SelfLearningLoopNote": true, "InputSendDelaySeconds": true, "WorkingDirectory": true,
	}
	eventColumns        = map[string]bool{"PayloadGuidelines": true}
	eventTriggerColumns = map[string]bool{
		"WorkspaceID": true, "Title": true, "Body": true, "Assignee": true, "CronSchedule": true,
		"AllowAllCommands": true, "EmitEventID": true, "TargetKind": true, "TargetID": true,
		"MadeForUserID": true, "ChangedForUserID": true, "Status": true,
	}
	workflowColumns     = map[string]bool{"Name": true, "Description": true, "StartEventID": true, "Layout": true}
	workflowStepColumns = map[string]bool{
		"WorkspaceID": true, "EmitEventID": true, "Title": true, "Body": true, "Assignee": true, "AllowAllCommands": true,
		"MadeForUserID": true, "ChangedForUserID": true, "Status": true,
	}
	hookRegistrationColumns = map[string]bool{"Name": true, "Enabled": true, "Inputs": true, "Routes": true}
	skillColumns            = map[string]bool{
		"Description": true, "SourceType": true, "SourceRepo": true, "SourceRef": true,
		"SourceCommit": true, "SourcePath": true, "LocallyModified": true, "LinkedSkillID": true,
	}
)

// updateRow is updateRowIn in a transaction of its own.
func updateRow[T any](db *gorm.DB, row T, one func(*gorm.DB) *gorm.DB, allowed map[string]bool, columns []string) (T, error) {
	var out T
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		out, err = updateRowIn(tx, row, one, allowed, columns)
		return err
	})
	if err != nil {
		var none T
		return none, err
	}
	return out, nil
}

// updateRowIn writes the named fields of row, and UpdatedAt, over the row one
// finds, and returns that row as it now stands; ErrNotFound when there is
// none.
func updateRowIn[T any](tx *gorm.DB, row T, one func(*gorm.DB) *gorm.DB, allowed map[string]bool, columns []string) (T, error) {
	var out T
	selected := []string{"UpdatedAt"}
	for _, c := range columns {
		if !allowed[c] {
			return out, fmt.Errorf("%w: %q of %T", errColumn, c, row)
		}
		selected = append(selected, c)
	}
	res := one(tx.Model(new(T))).Select(selected).Updates(&row)
	if res.Error != nil {
		return out, res.Error
	}
	if res.RowsAffected == 0 {
		return out, ErrNotFound
	}
	err := one(tx).Take(&out).Error
	return out, err
}

// owned finds the row of an id that is userID's.
func owned(id, userID int64) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB { return db.Where("id = ? AND user_id = ?", id, userID) }
}
