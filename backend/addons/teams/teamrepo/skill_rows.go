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

// Skill is a team workspace's skill, a row of the server's skills table:
// the same columns, field for field, so a server's own skill row converts
// to it. UserID and WorkspaceID are 0, TeamWorkspaceID its team workspace.
type Skill struct {
	ID              int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	UserID          int64
	WorkspaceID     int64
	TeamWorkspaceID int64 `gorm:"not null;default:0"`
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
	Disabled        bool
	LinkedSkillID   int64 `gorm:"not null;default:0"`
}

// TableName is the server's skills table.
func (Skill) TableName() string { return "skills" }

// SkillFile is a file of a skill, a row of the server's skill_files table,
// field for field.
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

// TableName is the server's skill_files table.
func (SkillFile) TableName() string { return "skill_files" }

// workspaceSkillRow is a skill turned on in a workspace, as the server
// stores it: a team skill has none, but an account skill given to a team
// leaves its own behind, deleted as it moves.
type workspaceSkillRow struct{}

func (workspaceSkillRow) TableName() string { return "workspace_skills" }

// accountSkill is the workspace_id every skill of an account carries.
const accountSkill = 0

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

// deleteSkill removes a skill inside tx, with its files, the workspaces it
// is on in and its choices, and returns the storage ids of the files'
// content.
func deleteSkill(tx *gorm.DB, skillID int64) ([]string, error) {
	var storageIDs []string
	if err := tx.Model(&SkillFile{}).Where("skill_id = ?", skillID).Pluck("storage_id", &storageIDs).Error; err != nil {
		return nil, err
	}
	for _, m := range []any{&SkillFile{}, &workspaceSkillRow{}, &teammodel.TeamSkillChoice{}} {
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

// recount keeps a skill's file count and size in step with its files, and
// the links to it in step with it.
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
	if err := tx.Model(&Skill{}).Where("id = ?", s.ID).
		Updates(map[string]any{"file_count": agg.N, "total_bytes": agg.Bytes}).Error; err != nil {
		return err
	}
	// A link shows what it links to, so a search finds it by the same words.
	return tx.Model(&Skill{}).Where("linked_skill_id = ?", s.ID).
		Updates(map[string]any{"description": s.Description, "file_count": agg.N, "total_bytes": agg.Bytes, "updated_at": s.UpdatedAt}).Error
}
