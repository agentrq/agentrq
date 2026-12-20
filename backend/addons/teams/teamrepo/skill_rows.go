// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// Skill is a team workspace's skill, a row of teammodel.TeamSkill's table.
type Skill struct {
	ID              int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	TeamWorkspaceID int64 `gorm:"not null"`
	Name            string
	Description     string
	SourceType      string
	SourceRepo      string
	SourceRef       string
	SourceCommit    string
	SourcePath      string
	LocallyModified bool
	FileCount       int
	TotalBytes      int
}

// TableName is teammodel.TeamSkill's.
func (Skill) TableName() string { return "addon_teams_skills" }

// SkillFile is a file of a team skill, a row of teammodel.TeamSkillFile's
// table; field for field the server's own skill files', so one of those
// converts to it.
type SkillFile struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
	SkillID   int64
	Path      string
	SizeBytes int
	SHA256    string
	StorageID string
	Version   int64 `gorm:"not null;default:1"`
}

// TableName is teammodel.TeamSkillFile's.
func (SkillFile) TableName() string { return "addon_teams_skill_files" }

// accountSkillRow is an account's own skill, as the server's skills table
// holds it: WorkspaceID and TeamWorkspaceID 0, and LinkedSkillID 0 but on
// a link from before team workspaces owned skills.
type accountSkillRow struct {
	ID              int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	UserID          int64
	WorkspaceID     int64
	TeamWorkspaceID int64
	Name            string
	Description     string
	SourceType      string
	SourceRepo      string
	SourceRef       string
	SourceCommit    string
	SourcePath      string
	LocallyModified bool
	LinkedSkillID   int64
}

func (accountSkillRow) TableName() string { return "skills" }

// accountSkillFileRow is a file of an account's skill, as the server's
// skill_files table holds it: SkillFile's columns.
type accountSkillFileRow SkillFile

func (accountSkillFileRow) TableName() string { return "skill_files" }

// ownSkill selects userID's own skill of that name, or of that id.
func ownSkill(tx *gorm.DB, userID int64) *gorm.DB {
	return tx.Model(&accountSkillRow{}).Where("user_id = ? AND workspace_id = ? AND team_workspace_id = ?", userID, 0, 0)
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// replaceSkill writes s and exactly the given files inside tx, and returns
// the storage ids of the files it dropped, for the caller to purge after the
// commit.
func replaceSkill(tx *gorm.DB, s *Skill, files []SkillFile) ([]string, error) {
	var dropped []string
	if err := tx.Save(s).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&SkillFile{}).Where("skill_id = ?", s.ID).Pluck("storage_id", &dropped).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("skill_id = ?", s.ID).Delete(&SkillFile{}).Error; err != nil {
		return nil, err
	}
	for i := range files {
		files[i].SkillID = s.ID
	}
	if len(files) > 0 {
		if err := tx.Create(&files).Error; err != nil {
			return nil, err
		}
	}
	return dropped, recount(tx, s)
}

// upsertSkillFile writes one file of s inside tx and returns the storage id
// of the content it replaced ("" for a new file). Each write moves the file
// to its next version. With expect, the write is made only on that version,
// 0 being no file yet: another is addon.ErrVersionConflict, as is a write
// that loses a race.
func upsertSkillFile(tx *gorm.DB, s *Skill, f *SkillFile, expect *int64) (string, error) {
	var replaced string
	if err := tx.Save(s).Error; err != nil {
		return "", err
	}
	var old SkillFile
	err := tx.Where("skill_id = ? AND path = ?", s.ID, f.Path).First(&old).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		if expect != nil && *expect != 0 {
			return "", addon.ErrVersionConflict
		}
		f.SkillID, f.Version = s.ID, 1
		if err := tx.Create(f).Error; err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	default:
		if expect != nil && *expect != old.Version {
			return "", addon.ErrVersionConflict
		}
		replaced = old.StorageID
		f.ID, f.CreatedAt, f.SkillID, f.Version = old.ID, old.CreatedAt, s.ID, old.Version+1
		res := tx.Model(&SkillFile{}).Where("id = ? AND version = ?", old.ID, old.Version).Updates(map[string]any{
			"updated_at": f.UpdatedAt,
			"size_bytes": f.SizeBytes,
			"sha256":     f.SHA256,
			"storage_id": f.StorageID,
			"version":    f.Version,
		})
		if res.Error != nil {
			return "", res.Error
		}
		if res.RowsAffected == 0 {
			return "", addon.ErrVersionConflict
		}
	}
	return replaced, recount(tx, s)
}

// deleteSkillFile removes one file of s inside tx and returns the storage
// id of its content.
func deleteSkillFile(tx *gorm.DB, s *Skill, path string) (string, error) {
	var f SkillFile
	err := tx.Where("skill_id = ? AND path = ?", s.ID, path).First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", addon.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if err := tx.Delete(&f).Error; err != nil {
		return "", err
	}
	if err := tx.Save(s).Error; err != nil {
		return "", err
	}
	return f.StorageID, recount(tx, s)
}

// deleteSkill removes a skill inside tx, with its files and its choices,
// and returns the storage ids of the files'
// content.
func deleteSkill(tx *gorm.DB, skillID int64) ([]string, error) {
	var storageIDs []string
	if err := tx.Model(&SkillFile{}).Where("skill_id = ?", skillID).Pluck("storage_id", &storageIDs).Error; err != nil {
		return nil, err
	}
	for _, m := range []any{&SkillFile{}, &teammodel.TeamSkillChoice{}} {
		if err := tx.Where("skill_id = ?", skillID).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	res := tx.Where("id = ?", skillID).Delete(&Skill{})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, addon.ErrNotFound
	}
	return storageIDs, nil
}

// recount keeps a skill's file count and size in step with its files.
func recount(tx *gorm.DB, s *Skill) error {
	var agg struct {
		N     int
		Bytes int
	}
	if err := tx.Model(&SkillFile{}).
		Select("COUNT(*) AS n, COALESCE(SUM(size_bytes), 0) AS bytes").
		Where("skill_id = ?", s.ID).
		Scan(&agg).Error; err != nil {
		return err
	}
	s.FileCount, s.TotalBytes = agg.N, agg.Bytes
	return tx.Model(&Skill{}).Where("id = ?", s.ID).
		Updates(map[string]any{"file_count": agg.N, "total_bytes": agg.Bytes}).Error
}
