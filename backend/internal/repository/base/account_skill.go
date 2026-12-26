// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"errors"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrSkillNameTaken is a new account skill whose name the account has.
const ErrSkillNameTaken err = "the account has a skill of that name"

// The account skill writes a change makes inside its own transaction, as
// keeping team skills on leaving does, and an add-on through
// Host.AccountSkills: the files are written before, and purged after the
// commit.

// AccountSkillSums is OwnSkillSums of userID's skill of that name, read in
// tx; "" when the account has none.
func AccountSkillSums(tx *gorm.DB, userID int64, name string) (string, error) {
	var s model.Skill
	err := tx.Where("user_id = ? AND workspace_id = ? AND team_workspace_id = ? AND name = ?", userID, accountSkill, 0, name).Take(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var files []model.SkillFile
	if err := tx.Where("skill_id = ?", s.ID).Find(&files).Error; err != nil {
		return "", err
	}
	return OwnSkillSums(s, files), nil
}

// CreateAccountSkills creates account skills and their files, whose blobs
// are written; ErrSkillNameTaken when an account has one's name already.
func CreateAccountSkills(tx *gorm.DB, skills []model.Skill, files []model.SkillFile) error {
	if len(skills) > 0 {
		if err := tx.Create(&skills).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return ErrSkillNameTaken
			}
			return err
		}
		for _, s := range skills {
			if err := objectCreated(tx, addon.ObjectSkill, s.ID, s.UserID); err != nil {
				return err
			}
		}
	}
	if len(files) > 0 {
		return tx.Create(&files).Error
	}
	return nil
}

// TurnOnAccountSkills turns account skills on in workspaces; one on there
// already stays as it is.
func TurnOnAccountSkills(tx *gorm.DB, on []model.WorkspaceSkill) error {
	if len(on) == 0 {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&on).Error
}

// DeleteAccountSkill deletes userID's own skill, with its files and where it
// is on, and returns its blobs, to purge once tx commits; ErrNotFound when
// it is not the account's.
func DeleteAccountSkill(tx *gorm.DB, userID, skillID int64) ([]string, error) {
	var n int64
	if err := tx.Model(&model.Skill{}).Where("id = ? AND user_id = ? AND workspace_id = ? AND team_workspace_id = ?", skillID, userID, accountSkill, 0).Count(&n).Error; err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	return deleteSkill(tx, skillID)
}
