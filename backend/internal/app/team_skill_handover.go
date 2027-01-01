// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// The team skills lived in the server's skills and skill_files tables, a
// team workspace's id on each skill; the Teams add-on keeps them in tables
// of its own. handOverTeamSkills moves them there, by table name, so it does
// not need Teams: it stays for good, as the team table renames do, so a
// server that skips releases still hands them over. These are the add-on's
// tables as it makes them (teammodel.TeamSkill, TeamSkillFile), for a server
// without Teams, which has nobody else to make them.

type handedOverTeamSkill struct {
	ID              int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	TeamWorkspaceID int64  `gorm:"not null;index:idx_addon_teams_skills_team_workspace_id;uniqueIndex:uk_addon_teams_skills_team_workspace_id_name,priority:1"`
	Name            string `gorm:"type:varchar(64);uniqueIndex:uk_addon_teams_skills_team_workspace_id_name,priority:2"`
	Description     string `gorm:"type:varchar(1024)"`
	SourceType      string `gorm:"type:varchar(16)"`
	SourceRepo      string `gorm:"type:varchar(255)"`
	SourceRef       string `gorm:"type:varchar(255)"`
	SourceCommit    string `gorm:"type:varchar(40)"`
	SourcePath      string `gorm:"type:varchar(255)"`
	LocallyModified bool
	FileCount       int
	TotalBytes      int
}

func (handedOverTeamSkill) TableName() string { return "addon_teams_skills" }

type handedOverTeamSkillFile struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
	SkillID   int64  `gorm:"index:idx_addon_teams_skill_files_skill_id;uniqueIndex:uk_addon_teams_skill_files_skill_id_path,priority:1"`
	Path      string `gorm:"type:varchar(255);uniqueIndex:uk_addon_teams_skill_files_skill_id_path,priority:2"`
	SizeBytes int
	SHA256    string `gorm:"type:varchar(64)"`
	StorageID string `gorm:"type:varchar(64)"`
	Version   int64  `gorm:"not null;default:1"`
}

func (handedOverTeamSkillFile) TableName() string { return "addon_teams_skill_files" }

// teamsFiles is the Teams add-on's file store as it names it: kept like
// the server's skills.
var teamsFiles = addon.AddOn{Name: "teams", FilesLike: "skills"}

// teamSkillFileMove is the content of a team skill file the handover moved,
// still to be copied from the server's skill store to the Teams add-on's,
// under its key: moveTeamSkillFiles copies it at start, when the stores
// exist. The server's own table.
type teamSkillFileMove struct {
	StorageID string `gorm:"primaryKey;type:varchar(64)"`
}

func (teamSkillFileMove) TableName() string { return "team_skill_file_moves" }

// The columns each table hands over, the same on both sides.
const (
	teamSkillColumnList = "id, created_at, updated_at, team_workspace_id, name, description, source_type, source_repo, " +
		"source_ref, source_commit, source_path, locally_modified, file_count, total_bytes"
	teamSkillFileColumnList = "id, created_at, updated_at, skill_id, path, size_bytes, sha256, storage_id, version"
	// teamSkillIDs are the ids of the team skills still in the server's
	// table.
	teamSkillIDs = "SELECT id FROM skills WHERE team_workspace_id <> 0"
)

// handOverTeamSkills moves every team skill still in the server's skills
// table, and its files, into the Teams add-on's tables, ids and versions
// kept, so the choices still point at them. Their content's keys are listed
// in team_skill_file_moves, for moveTeamSkillFiles to copy at start. It all
// moves in one transaction. A server with none
// to move, or no team_workspace_id column, does nothing; the column and its
// index stay, unused. Ids already in the add-on's tables refuse the start,
// moving nothing.
func handOverTeamSkills(conn *gorm.DB) error {
	m := conn.Migrator()
	if !m.HasTable("skills") || !m.HasColumn("skills", "team_workspace_id") {
		return nil
	}
	var n int64
	if err := conn.Table("skills").Where("team_workspace_id <> ?", 0).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if err := conn.AutoMigrate(&handedOverTeamSkill{}, &handedOverTeamSkillFile{}, &teamSkillFileMove{}); err != nil {
		return fmt.Errorf("make the team skill tables: %w", err)
	}
	zlog.Info().Int64("skills", n).Msg("migrate: handing the team skills over to the Teams add-on's tables")
	err := conn.Transaction(func(tx *gorm.DB) error {
		for _, step := range []string{
			"INSERT INTO addon_teams_skills (" + teamSkillColumnList + ") SELECT " + teamSkillColumnList + " FROM skills WHERE team_workspace_id <> 0",
			"INSERT INTO addon_teams_skill_files (" + teamSkillFileColumnList + ") SELECT " + teamSkillFileColumnList + " FROM skill_files WHERE skill_id IN (" + teamSkillIDs + ")",
			"INSERT INTO team_skill_file_moves (storage_id) SELECT DISTINCT storage_id FROM skill_files WHERE storage_id <> '' AND skill_id IN (" + teamSkillIDs + ")",
			"DELETE FROM skill_files WHERE skill_id IN (" + teamSkillIDs + ")",
			"DELETE FROM workspace_skills WHERE skill_id IN (" + teamSkillIDs + ")",
			"DELETE FROM skills WHERE team_workspace_id <> 0",
		} {
			if err := tx.Exec(step).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("hand the team skills over: %w", err)
	}
	return nil
}

// moveTeamSkillFiles copies the content of each team skill file the
// handover moved from the server's skill store, from, to the Teams add-on's,
// to, under the same key, then deletes it from the server's and takes it off
// the list. It runs at start, before anything reads the team skills. A key
// leaves the list only once the file is moved, or is surely not in the
// server's store (fs.ErrNotExist): already in the add-on's, it was moved
// before; in neither, its skill has lost its content, which is logged. Any
// other error, from either store, leaves it listed for the next start: a
// store that failed for a moment must not lose the file for good. None of
// them stops the start.
func moveTeamSkillFiles(conn *gorm.DB, from, to addon.Files) error {
	if !conn.Migrator().HasTable(&teamSkillFileMove{}) {
		return nil
	}
	var keys []string
	if err := conn.Model(&teamSkillFileMove{}).Order("storage_id").Pluck("storage_id", &keys).Error; err != nil {
		return fmt.Errorf("list the team skill files to move: %w", err)
	}
	if len(keys) > 0 {
		zlog.Info().Int("files", len(keys)).Msg("moving the team skill files to the Teams add-on's store")
	}
	for _, key := range keys {
		if !moveTeamSkillFile(key, from, to) {
			continue
		}
		if err := conn.Where("storage_id = ?", key).Delete(&teamSkillFileMove{}).Error; err != nil {
			return fmt.Errorf("mark a team skill file moved: %w", err)
		}
	}
	return nil
}

// moveTeamSkillFile moves one file, as moveTeamSkillFiles says, and answers
// whether its key is done with: moved, or surely not in from.
func moveTeamSkillFile(key string, from, to addon.Files) bool {
	data, err := from.Load(key)
	if err == nil {
		if err := to.Save(key, data); err != nil {
			zlog.Error().Err(err).Str("key", svclog.Scrub(key)).Msg("a team skill file could not be moved; the next start tries again")
			return false
		}
		if err := from.Delete(key); err != nil {
			zlog.Warn().Err(err).Str("key", svclog.Scrub(key)).Msg("a moved team skill file stays in the skill store too")
		}
		return true
	}
	if !errors.Is(err, fs.ErrNotExist) {
		zlog.Error().Err(err).Str("key", svclog.Scrub(key)).Msg("a team skill file could not be read from the skill store; the next start tries again")
		return false
	}
	_, err = to.Load(key)
	switch {
	case err == nil:
		// Moved by an earlier start, which stopped before taking it off.
	case errors.Is(err, fs.ErrNotExist):
		zlog.Warn().Str("key", svclog.Scrub(key)).Msg("a team skill file is missing from the skill store; its skill has lost its content")
	default:
		zlog.Error().Err(err).Str("key", svclog.Scrub(key)).Msg("a team skill file missing from the skill store could not be looked for in the Teams add-on's; the next start tries again")
		return false
	}
	return true
}
