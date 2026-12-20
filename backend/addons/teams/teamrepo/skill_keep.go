// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"maps"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// SkillToKeep is a team skill a workspace of the ending shares is opted
// into, with the workspace and its owner, who keeps it.
type SkillToKeep struct {
	Skill             `gorm:"embedded"`
	TeamWorkspaceName string
	KeepWorkspaceID   int64
	KeepUserID        int64
}

// KeptSkill is a team skill one workspace keeps.
type KeptSkill struct {
	WorkspaceID int64
	SkillID     int64
}

// OwnSkillName is an account skill's name, in that account.
type OwnSkillName struct {
	UserID int64
	Name   string
}

// KeepOn is an account skill a kept team skill became, on in the
// workspace that kept it.
type KeepOn struct {
	UserID      int64
	SkillID     int64
	WorkspaceID int64
}

// SkillCopies is what the owners of the ending shares keep of the team
// skills they lose, as planned before the change, with the reads the plan
// relied on: the change stores it only if those are still so, and is
// ErrSkillsChanged otherwise.
type SkillCopies struct {
	// Kept is every team skill kept, by workspace, with its SkillFileSums.
	Kept map[KeptSkill]string
	// Names is every account skill name the plan relied on, with what
	// AccountSkills.Sums read for it then: "" for a name the account did
	// not have.
	Names map[OwnSkillName]string
	// Skills are the new account skills, their files written.
	Skills []addon.WrittenSkill
	// On turns each kept skill, new or the account's own, on in its
	// workspace.
	On []KeepOn
}

// SkillFileSums is a skill's files by path and content in one string, as
// the server sums an account skill's: two are the same when theirs are.
func SkillFileSums(files []SkillFile) string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = f.Path + "\x00" + f.SHA256
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// teamSkillsLeaving selects the team skills the shares sel names are opted
// into, each with the workspace and owner that keep it.
func teamSkillsLeaving(db *gorm.DB, sel SkillsLeaving) *gorm.DB {
	q := db.Table("addon_teams_workspace_shares AS sh").
		Select("skills.*, tw.name AS team_workspace_name, sh.workspace_id AS keep_workspace_id, w.user_id AS keep_user_id").
		Joins("JOIN workspaces AS w ON w.id = sh.workspace_id AND w.archived_at IS NULL").
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = sh.team_workspace_id").
		Joins("JOIN skills ON skills.team_workspace_id = sh.team_workspace_id").
		Joins("LEFT JOIN addon_teams_skill_choices AS choice ON choice.skill_id = skills.id AND choice.workspace_id = sh.workspace_id").
		Where("sh.team_id = ?", sel.TeamID).
		Where(teamSkillOn, false, false)
	if sel.UserID != 0 {
		q = q.Where("sh.user_id = ?", sel.UserID)
	}
	if sel.WorkspaceID != 0 {
		q = q.Where("sh.workspace_id = ?", sel.WorkspaceID)
	}
	return q.Order("w.user_id ASC, skills.name ASC, tw.id ASC, sh.workspace_id ASC")
}

// ListSkillsToKeep is the team skills the shares sel names are opted into,
// one row per workspace, by owner, then name.
func (r *Repo) ListSkillsToKeep(ctx context.Context, sel SkillsLeaving) ([]SkillToKeep, error) {
	rows := []SkillToKeep{}
	err := teamSkillsLeaving(r.conn(ctx), sel).Scan(&rows).Error
	return rows, err
}

// SkillFiles is a skill's files, by path.
func (r *Repo) SkillFiles(ctx context.Context, skillID int64) ([]SkillFile, error) {
	var files []SkillFile
	err := r.conn(ctx).Where("skill_id = ?", skillID).Order("path asc").Find(&files).Error
	return files, err
}

// SkillFile is one file of a skill; addon.ErrNotFound when it has none at
// path.
func (r *Repo) SkillFile(ctx context.Context, skillID int64, path string) (SkillFile, error) {
	return first[SkillFile](r.conn(ctx).Where("skill_id = ? AND path = ?", skillID, path))
}

// OwnSkill is the id of userID's own skill of that name, 0 when the
// account has none, and what sums reads for it.
func (r *Repo) OwnSkill(ctx context.Context, userID int64, name string, sums func(tx *gorm.DB, userID int64, name string) (string, error)) (int64, string, error) {
	db := r.conn(ctx)
	var ids []int64
	if err := db.Model(&Skill{}).Where("user_id = ? AND workspace_id = ? AND team_workspace_id = ? AND name = ?", userID, accountSkill, 0, name).
		Limit(1).Pluck("id", &ids).Error; err != nil {
		return 0, "", err
	}
	if len(ids) == 0 {
		return 0, "", nil
	}
	s, err := sums(db, userID, name)
	return ids[0], s, err
}

// fileSumsOf is each skill's SkillFileSums.
func fileSumsOf(tx *gorm.DB, skillIDs []int64) (map[int64]string, error) {
	var files []SkillFile
	if err := tx.Where("skill_id IN ?", skillIDs).Find(&files).Error; err != nil {
		return nil, err
	}
	bySkill := map[int64][]SkillFile{}
	for _, f := range files {
		bySkill[f.SkillID] = append(bySkill[f.SkillID], f)
	}
	out := make(map[int64]string, len(skillIDs))
	for _, id := range skillIDs {
		out[id] = SkillFileSums(bySkill[id])
	}
	return out, nil
}

// keptNow is SkillCopies.Kept as the rows are now.
func keptNow(tx *gorm.DB, sel SkillsLeaving) (map[KeptSkill]string, error) {
	var rows []SkillToKeep
	if err := teamSkillsLeaving(tx, sel).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[KeptSkill]string, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]int64, len(rows))
	for i, s := range rows {
		ids[i] = s.ID
	}
	sums, err := fileSumsOf(tx, ids)
	if err != nil {
		return nil, err
	}
	for _, s := range rows {
		out[KeptSkill{WorkspaceID: s.KeepWorkspaceID, SkillID: s.ID}] = sums[s.ID]
	}
	return out, nil
}

// namesNow is SkillCopies.Names as the accounts are now.
func namesNow(tx *gorm.DB, names map[OwnSkillName]string, sums func(tx *gorm.DB, userID int64, name string) (string, error)) (map[OwnSkillName]string, error) {
	out := make(map[OwnSkillName]string, len(names))
	for n := range names {
		s, err := sums(tx, n.UserID, n.Name)
		if err != nil {
			return nil, err
		}
		out[n] = s
	}
	return out, nil
}

// KeepStep is the step of the change ending the shares sel names that
// stores c through accounts, the server's account skills: it holds the
// team's team workspaces, so no team skill changes until the change
// commits, and is ErrSkillsChanged when a team skill kept or an account
// skill name the plan read is no longer as it was.
func KeepStep(sel SkillsLeaving, c SkillCopies, accounts addon.AccountSkills) func(tx *gorm.DB, at time.Time) error {
	return func(tx *gorm.DB, at time.Time) error {
		if err := tx.Exec("UPDATE addon_teams_workspaces SET version = version + 1, updated_at = ? WHERE team_id = ?", at, sel.TeamID).Error; err != nil {
			return err
		}
		kept, err := keptNow(tx, sel)
		if err != nil {
			return err
		}
		names, err := namesNow(tx, c.Names, accounts.Sums)
		if err != nil {
			return err
		}
		if !maps.Equal(kept, c.Kept) || !maps.Equal(names, c.Names) {
			return ErrSkillsChanged
		}
		for _, w := range c.Skills {
			if err := accounts.Create(tx, w); err != nil {
				if errors.Is(err, addon.ErrSkillNameTaken) {
					return ErrSkillsChanged
				}
				return err
			}
		}
		for _, on := range c.On {
			if err := accounts.TurnOn(tx, on.UserID, on.SkillID, on.WorkspaceID); err != nil {
				return err
			}
		}
		return nil
	}
}
