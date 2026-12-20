// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

const (
	// ErrSkillCap is a new team skill in a team workspace that holds as
	// many as it may.
	ErrSkillCap err = "team workspace skill cap reached"
	// ErrSkillOff is a write to a team skill the workspace is opted out of.
	ErrSkillOff err = "team skill off in this workspace"
)

// SkillRow is a team workspace's skill as one workspace, or a member,
// sees it: its team and team workspace, and whether the workspace is opted
// in (always true for a member's read on the team's page).
type SkillRow struct {
	Skill             `gorm:"embedded"`
	TeamID            int64
	TeamWorkspaceName string
	On                bool `gorm:"column:opted_in"`
}

// WorkspaceTeamWorkspace is a team workspace a workspace is shared into.
type WorkspaceTeamWorkspace struct {
	ID       int64
	Name     string
	TeamID   int64
	TeamName string
}

// SkillAccess is who reaches a team skill, and how a change is
// recorded. From a workspace (an agent, or its owner's Skills tab),
// WorkspaceID is set, the content workspace a fork reads through: it reaches
// the skills of every team workspace it is shared into while its owner is in
// that team and it is not archived, and writes only those it is opted into.
// From the team's page, UserID and TeamID are set: a member reaches every
// skill of the team's team workspaces. NewID and At make the activity rows.
type SkillAccess struct {
	WorkspaceID int64
	UserID      int64
	TeamID      int64
	NewID       func() int64
	At          time.Time
}

// teamSkillOn is whether workspace_shares AS sh's workspace is opted into
// skills: its choice row's, or with none the share's auto opt-in. Two
// false arguments.
const teamSkillOn = "(CASE WHEN choice.id IS NULL THEN sh.manual_team_skills = ? ELSE choice.off = ? END)"

// teamSkillsIn selects the team skills workspaceID reaches, with sh, its
// share into their team workspace, tw that team workspace and choice its
// choice row, if any.
func teamSkillsIn(db *gorm.DB, workspaceID int64) *gorm.DB {
	return db.Model(&Skill{}).
		Joins("JOIN addon_teams_workspace_shares AS sh ON sh.team_workspace_id = addon_teams_skills.team_workspace_id AND sh.workspace_id = ?", workspaceID).
		Joins("JOIN workspaces AS w ON w.id = sh.workspace_id AND w.archived_at IS NULL").
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = addon_teams_skills.team_workspace_id").
		Joins("LEFT JOIN addon_teams_skill_choices AS choice ON choice.skill_id = addon_teams_skills.id AND choice.workspace_id = sh.workspace_id")
}

const teamSkillColumns = "addon_teams_skills.*, tw.team_id, tw.name AS team_workspace_name"

// memberSkillOn is opted_in for a member's read, always true: a literal
// rather than a bound true, which Postgres cannot type in a select list.
const memberSkillOn = "(1 = 1) AS opted_in"

// teamSkillsOfMember selects the skills of the team's team workspaces, while
// userID is in the team.
func teamSkillsOfMember(db *gorm.DB, userID, teamID int64) *gorm.DB {
	return db.Model(&Skill{}).
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = addon_teams_skills.team_workspace_id AND tw.team_id = ?", teamID).
		Joins("JOIN addon_teams_members AS m ON m.team_id = tw.team_id AND m.user_id = ?", userID)
}

// ListWorkspaceTeamSkills lists the team skills a workspace reaches, by
// name, and whether it is opted into each; with onlyOn, only those, as its
// agent sees them. q, given, keeps those whose name or description holds it.
func (r *Repo) ListWorkspaceTeamSkills(ctx context.Context, workspaceID int64, q string, onlyOn bool) ([]SkillRow, error) {
	query := teamSkillsIn(r.conn(ctx), workspaceID).
		Select(teamSkillColumns+", "+teamSkillOn+" AS opted_in", false, false)
	if onlyOn {
		query = query.Where(teamSkillOn, false, false)
	}
	if q != "" {
		pattern := "%" + likeEscaper.Replace(strings.ToLower(q)) + "%"
		query = query.Where(`(LOWER(addon_teams_skills.name) LIKE ? ESCAPE '\' OR LOWER(addon_teams_skills.description) LIKE ? ESCAPE '\')`, pattern, pattern)
	}
	rows := []SkillRow{}
	err := query.Order("addon_teams_skills.name ASC, tw.name ASC, addon_teams_skills.id ASC").Scan(&rows).Error
	return rows, err
}

// GetWorkspaceTeamSkill is the team skill of that name a workspace reaches,
// opted in or not; addon.ErrNotFound when it reaches none. Shared into two team
// workspaces that both have one, the older team workspace's.
func (r *Repo) GetWorkspaceTeamSkill(ctx context.Context, workspaceID int64, name string) (SkillRow, error) {
	return first[SkillRow](teamSkillsIn(r.conn(ctx), workspaceID).
		Select(teamSkillColumns+", "+teamSkillOn+" AS opted_in", false, false).
		Where("addon_teams_skills.name = ?", name).
		Order("tw.id ASC"))
}

// ListWorkspaceTeamWorkspaces is the team workspaces a workspace is shared
// into while its owner is in their team and it is not archived, by name.
func (r *Repo) ListWorkspaceTeamWorkspaces(ctx context.Context, workspaceID int64) ([]WorkspaceTeamWorkspace, error) {
	rows := []WorkspaceTeamWorkspace{}
	err := r.conn(ctx).Table("addon_teams_workspace_shares AS sh").
		Select("tw.id, tw.name, tw.team_id, addon_teams_teams.name AS team_name").
		Joins("JOIN workspaces AS w ON w.id = sh.workspace_id AND w.archived_at IS NULL").
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = sh.team_workspace_id").
		Joins("JOIN addon_teams_teams ON addon_teams_teams.id = tw.team_id").
		Where("sh.workspace_id = ?", workspaceID).
		Order("tw.name ASC, tw.id ASC").
		Scan(&rows).Error
	return rows, err
}

// ListTeamWorkspaceSkills is a team workspace's skills, by name, for a
// member of its team; addon.ErrNotFound for anyone else or a team workspace of
// another team.
func (r *Repo) ListTeamWorkspaceSkills(ctx context.Context, userID, teamID, teamWorkspaceID int64) ([]SkillRow, error) {
	if _, err := MemberTeamWorkspace(r.conn(ctx), userID, teamID, teamWorkspaceID); err != nil {
		return nil, err
	}
	rows := []SkillRow{}
	err := teamSkillsOfMember(r.conn(ctx), userID, teamID).
		Select(teamSkillColumns+", "+memberSkillOn).
		Where("addon_teams_skills.team_workspace_id = ?", teamWorkspaceID).
		Order("addon_teams_skills.name ASC").
		Scan(&rows).Error
	return rows, err
}

// GetTeamSkill is one of the team's skills, by id, for a member.
func (r *Repo) GetTeamSkill(ctx context.Context, userID, teamID, skillID int64) (SkillRow, error) {
	return first[SkillRow](teamSkillsOfMember(r.conn(ctx), userID, teamID).
		Select(teamSkillColumns+", "+memberSkillOn).
		Where("addon_teams_skills.id = ?", skillID))
}

// teamSkillTarget is the team workspace a write lands in and who makes it,
// checked inside the write's transaction.
type teamSkillTarget struct {
	TeamWorkspace teammodel.TeamWorkspace
	ActorID       int64
}

// reachTeamWorkspace checks that access reaches a team workspace, and
// returns it with the actor to record: the workspace's owner, or the member.
func reachTeamWorkspace(tx *gorm.DB, a SkillAccess, teamWorkspaceID int64) (teamSkillTarget, error) {
	if a.WorkspaceID == 0 {
		tw, err := MemberTeamWorkspace(tx, a.UserID, a.TeamID, teamWorkspaceID)
		return teamSkillTarget{TeamWorkspace: tw, ActorID: a.UserID}, err
	}
	var row struct {
		teammodel.TeamWorkspace `gorm:"embedded"`
		OwnerID                 int64
	}
	err := tx.Table("addon_teams_workspace_shares AS sh").
		Select("tw.*, w.user_id AS owner_id").
		Joins("JOIN workspaces AS w ON w.id = sh.workspace_id AND w.archived_at IS NULL").
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = sh.team_workspace_id").
		Where("sh.workspace_id = ? AND sh.team_workspace_id = ?", a.WorkspaceID, teamWorkspaceID).
		Limit(1).Scan(&row).Error
	if err != nil {
		return teamSkillTarget{}, err
	}
	if row.ID == 0 {
		return teamSkillTarget{}, addon.ErrNotFound
	}
	return teamSkillTarget{TeamWorkspace: row.TeamWorkspace, ActorID: row.OwnerID}, nil
}

// reachTeamSkill checks that access may change the team skill, and returns
// it with its target: from a workspace, only while it is opted in
// (ErrSkillOff when it reaches it but is not).
func reachTeamSkill(tx *gorm.DB, a SkillAccess, skillID int64) (Skill, teamSkillTarget, error) {
	s, err := first[Skill](tx.Where("id = ?", skillID))
	if err != nil {
		return Skill{}, teamSkillTarget{}, err
	}
	t, err := reachTeamWorkspace(tx, a, s.TeamWorkspaceID)
	if err != nil {
		return Skill{}, teamSkillTarget{}, err
	}
	if a.WorkspaceID != 0 {
		var n int64
		if err := teamSkillsIn(tx, a.WorkspaceID).Where("addon_teams_skills.id = ?", skillID).Where(teamSkillOn, false, false).Count(&n).Error; err != nil {
			return Skill{}, teamSkillTarget{}, err
		}
		if n == 0 {
			return Skill{}, teamSkillTarget{}, ErrSkillOff
		}
	}
	return s, t, nil
}

// lockTeamWorkspace holds the team workspace's row until the transaction
// ends, so two new skills counted against its cap run one after the other.
func lockTeamWorkspace(tx *gorm.DB, id int64, at time.Time) error {
	res := tx.Exec("UPDATE addon_teams_workspaces SET version = version + 1, updated_at = ? WHERE id = ?", at, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return nil
}

// underTeamSkillCap refuses one more skill in a team workspace that has
// maxSkills; 0 is no cap.
func underTeamSkillCap(tx *gorm.DB, teamWorkspaceID int64, maxSkills int) error {
	if maxSkills <= 0 {
		return nil
	}
	var n int64
	if err := tx.Model(&Skill{}).Where("team_workspace_id = ?", teamWorkspaceID).Count(&n).Error; err != nil {
		return err
	}
	if n >= int64(maxSkills) {
		return ErrSkillCap
	}
	return nil
}

// recordTeamSkill writes the activity of a change to a team skill.
func recordTeamSkill(tx *gorm.DB, a SkillAccess, t teamSkillTarget, action, name string) error {
	act := teammodel.TeamManagementActivity{
		ID: a.NewID(), TeamID: t.TeamWorkspace.TeamID, ActorUserID: t.ActorID, Action: action, CreatedAt: a.At,
		Details: TeamActivityDetails(map[string]string{"skill": name, "teamWorkspace": t.TeamWorkspace.Name}),
	}
	if a.WorkspaceID != 0 {
		act.TargetWorkspaceID = &a.WorkspaceID
	}
	return Record(tx, act)
}

// CreateTeamSkill stores a new skill of a team workspace with its first
// files, after checking access reaches the team workspace and it is under
// maxSkills, and records it. It returns the team id. A name the team
// workspace already has is gorm.ErrDuplicatedKey.
func (r *Repo) CreateTeamSkill(ctx context.Context, a SkillAccess, s Skill, files []SkillFile, maxSkills int) (Skill, int64, error) {
	var teamID int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTeamWorkspace(tx, s.TeamWorkspaceID, a.At); err != nil {
			return err
		}
		t, err := reachTeamWorkspace(tx, a, s.TeamWorkspaceID)
		if err != nil {
			return err
		}
		if err := underTeamSkillCap(tx, s.TeamWorkspaceID, maxSkills); err != nil {
			return err
		}
		if err := tx.Create(&s).Error; err != nil {
			return err
		}
		if _, err := replaceSkill(tx, &s, files); err != nil {
			return err
		}
		teamID = t.TeamWorkspace.TeamID
		return recordTeamSkill(tx, a, t, teammodel.TeamActivitySkillCreated, s.Name)
	})
	if err != nil {
		return Skill{}, 0, err
	}
	return s, teamID, nil
}

// ReplaceTeamSkill writes exactly the given files to an existing team
// skill, as a re-import does, after checking access may change it. It
// returns the skill and the storage ids of the files it dropped.
func (r *Repo) ReplaceTeamSkill(ctx context.Context, a SkillAccess, s Skill, files []SkillFile) (Skill, []string, error) {
	var dropped []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		cur, _, err := reachTeamSkill(tx, a, s.ID)
		if err != nil {
			return err
		}
		s.TeamWorkspaceID, s.CreatedAt = cur.TeamWorkspaceID, cur.CreatedAt
		dropped, err = replaceSkill(tx, &s, files)
		return err
	})
	if err != nil {
		return Skill{}, nil, err
	}
	return s, dropped, nil
}

// UpsertTeamSkillFile writes one file of an existing team skill, after
// checking access may change it, on expect as UpsertSkillFile does. It
// returns the skill, the file as stored and the storage id it replaced.
func (r *Repo) UpsertTeamSkillFile(ctx context.Context, a SkillAccess, s Skill, f SkillFile, expect *int64) (Skill, SkillFile, string, error) {
	var replaced string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		cur, _, err := reachTeamSkill(tx, a, s.ID)
		if err != nil {
			return err
		}
		s.TeamWorkspaceID = cur.TeamWorkspaceID
		replaced, err = upsertSkillFile(tx, &s, &f, expect)
		return err
	})
	if err != nil {
		return Skill{}, SkillFile{}, "", err
	}
	return s, f, replaced, nil
}

// DeleteTeamSkillFile removes one file of a team skill access may change.
func (r *Repo) DeleteTeamSkillFile(ctx context.Context, a SkillAccess, s Skill, path string) (Skill, string, error) {
	var storageID string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		cur, _, err := reachTeamSkill(tx, a, s.ID)
		if err != nil {
			return err
		}
		s.TeamWorkspaceID = cur.TeamWorkspaceID
		storageID, err = deleteSkillFile(tx, &s, path)
		return err
	})
	if err != nil {
		return Skill{}, "", err
	}
	return s, storageID, nil
}

// DeleteTeamSkill deletes a team skill for every workspace, as a member of
// its team, and records it. It returns the team id and the storage ids to
// purge after the commit.
func (r *Repo) DeleteTeamSkill(ctx context.Context, a SkillAccess, skillID int64) (int64, []string, error) {
	var teamID int64
	var storageIDs []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		s, t, err := reachTeamSkill(tx, a, skillID)
		if err != nil {
			return err
		}
		if storageIDs, err = deleteSkill(tx, skillID); err != nil {
			return err
		}
		teamID = t.TeamWorkspace.TeamID
		return recordTeamSkill(tx, a, t, teammodel.TeamActivitySkillDeleted, s.Name)
	})
	return teamID, storageIDs, err
}

// setChoice stores a workspace's choice of a team skill, replacing any.
func setChoice(tx *gorm.DB, c teammodel.TeamSkillChoice) error {
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "skill_id"}, {Name: "workspace_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"off", "user_id"}),
	}).Create(&c).Error
}

// SetTeamSkillChoice opts a workspace into, or out of, a team skill it
// reaches, as its owner chose, and records it. It returns the team id.
func (r *Repo) SetTeamSkillChoice(ctx context.Context, a SkillAccess, c teammodel.TeamSkillChoice) (int64, error) {
	var teamID int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		s, err := first[Skill](tx.Where("id = ?", c.SkillID))
		if err != nil {
			return err
		}
		t, err := reachTeamWorkspace(tx, a, s.TeamWorkspaceID)
		if err != nil {
			return err
		}
		c.WorkspaceID = a.WorkspaceID
		if err := setChoice(tx, c); err != nil {
			return err
		}
		teamID = t.TeamWorkspace.TeamID
		action := teammodel.TeamActivitySkillOptedIn
		if c.Off {
			action = teammodel.TeamActivitySkillOptedOut
		}
		return recordTeamSkill(tx, a, t, action, s.Name)
	})
	return teamID, err
}

// OptOutTeamSkill is an agent deleting a team skill its workspace is opted
// into: the workspace is opted out, and the skill is deleted when no
// workspace is opted in any more (one with auto opt-in on and no choice
// counts as opted in). It returns the team id, whether the skill was
// deleted, and the storage ids to purge after the commit.
func (r *Repo) OptOutTeamSkill(ctx context.Context, a SkillAccess, c teammodel.TeamSkillChoice) (int64, bool, []string, error) {
	var teamID int64
	var gone bool
	var storageIDs []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		s, t, err := reachTeamSkill(tx, a, c.SkillID)
		if err != nil {
			return err
		}
		teamID = t.TeamWorkspace.TeamID
		c.WorkspaceID, c.Off = a.WorkspaceID, true
		if err := setChoice(tx, c); err != nil {
			return err
		}
		if err := recordTeamSkill(tx, a, t, teammodel.TeamActivitySkillOptedOut, s.Name); err != nil {
			return err
		}
		var n int64
		if err := tx.Table("addon_teams_workspace_shares AS sh").
			Joins("JOIN workspaces AS w ON w.id = sh.workspace_id").
			Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
			Joins("LEFT JOIN addon_teams_skill_choices AS choice ON choice.skill_id = ? AND choice.workspace_id = sh.workspace_id", s.ID).
			Where("sh.team_workspace_id = ?", s.TeamWorkspaceID).
			Where(teamSkillOn, false, false).
			Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		if storageIDs, err = deleteSkill(tx, s.ID); err != nil {
			return err
		}
		gone = true
		return recordTeamSkill(tx, a, t, teammodel.TeamActivitySkillDeleted, s.Name)
	})
	return teamID, gone, storageIDs, err
}

// GiveSkillToTeam moves userID's own skill into a team workspace its
// workspace (the content workspace, for a fork) is shared into, keeping its
// id: the account's skill is deleted with deleteOwn (addon.AccountSkills'
// Delete) and the team workspace's made of it, in one transaction. It
// belongs to no person from then on, and is on wherever the team
// workspace's shares opt in. files are its files with their content copied
// to the team workspace's keys, by path. It is refused as addon.ErrNotFound
// for a skill not the account's own or a team workspace the workspace does
// not reach, ErrSkillCap over maxSkills, gorm.ErrDuplicatedKey when the team
// workspace has a skill of its name, and addon.ErrVersionConflict when the
// skill's files are no longer those of files. It returns the team id and the
// storage ids of the account skill's files, to purge after the commit.
func (r *Repo) GiveSkillToTeam(ctx context.Context, a SkillAccess, deleteOwn func(tx *gorm.DB, userID, skillID int64) ([]string, error),
	userID, skillID, teamWorkspaceID int64, files []SkillFile, maxSkills int) (int64, []string, error) {
	var teamID int64
	var replaced []string
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockTeamWorkspace(tx, teamWorkspaceID, a.At); err != nil {
			return err
		}
		t, err := reachTeamWorkspace(tx, a, teamWorkspaceID)
		if err != nil {
			return err
		}
		if err := underTeamSkillCap(tx, teamWorkspaceID, maxSkills); err != nil {
			return err
		}
		own, err := first[accountSkillRow](ownSkill(tx, userID).Where("id = ? AND linked_skill_id = ?", skillID, 0))
		if err != nil {
			return err
		}
		copies, err := givenFiles(tx, own.ID, files)
		if err != nil {
			return err
		}
		if replaced, err = deleteOwn(tx, userID, own.ID); err != nil {
			return err
		}
		s := Skill{ID: own.ID, CreatedAt: own.CreatedAt, UpdatedAt: own.UpdatedAt, TeamWorkspaceID: teamWorkspaceID, Name: own.Name,
			Description: own.Description, SourceType: own.SourceType, SourceRepo: own.SourceRepo, SourceRef: own.SourceRef,
			SourceCommit: own.SourceCommit, SourcePath: own.SourcePath, LocallyModified: own.LocallyModified}
		if err := tx.Create(&s).Error; err != nil {
			return err
		}
		if len(copies) > 0 {
			if err := tx.Create(&copies).Error; err != nil {
				return err
			}
		}
		if err := recount(tx, &s); err != nil {
			return err
		}
		teamID = t.TeamWorkspace.TeamID
		return recordTeamSkill(tx, a, t, teammodel.TeamActivitySkillGiven, s.Name)
	})
	if err != nil {
		return 0, nil, err
	}
	return teamID, replaced, nil
}

// givenFiles are the files of the account's skill skillID as the team
// workspace's, ids and versions kept, each with its content at the key
// files gives its path; addon.ErrVersionConflict when the skill's files are
// not those of files, as when one was added or deleted since they were read.
func givenFiles(tx *gorm.DB, skillID int64, files []SkillFile) ([]SkillFile, error) {
	keys := make(map[string]string, len(files))
	for _, f := range files {
		keys[f.Path] = f.StorageID
	}
	var own []accountSkillFileRow
	if err := tx.Where("skill_id = ?", skillID).Order("path ASC").Find(&own).Error; err != nil {
		return nil, err
	}
	if len(own) != len(keys) {
		return nil, addon.ErrVersionConflict
	}
	copies := make([]SkillFile, len(own))
	for i, f := range own {
		key, ok := keys[f.Path]
		if !ok {
			return nil, addon.ErrVersionConflict
		}
		copies[i] = SkillFile(f)
		copies[i].StorageID = key
	}
	return copies, nil
}

// optInTeamSkillsOnNow keeps a workspace's team skills on when its share's
// auto opt-in is turned off: every skill of the team workspace it is on for
// with no choice gets one, on, so only later skills start off.
func optInTeamSkillsOnNow(tx *gorm.DB, s teammodel.WorkspaceShare, newID func() int64, at time.Time) error {
	var ids []int64
	if err := tx.Model(&Skill{}).
		Where("team_workspace_id = ?", s.TeamWorkspaceID).
		Where("NOT EXISTS (SELECT 1 FROM addon_teams_skill_choices AS choice WHERE choice.skill_id = addon_teams_skills.id AND choice.workspace_id = ?)", s.WorkspaceID).
		Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := setChoice(tx, teammodel.TeamSkillChoice{ID: newID(), CreatedAt: at, SkillID: id, WorkspaceID: s.WorkspaceID, UserID: s.UserID}); err != nil {
			return err
		}
	}
	return nil
}

// teamSkillsOfTeam selects the ids of the team's team workspaces' skills.
func teamSkillsOfTeam(tx *gorm.DB, teamID int64) *gorm.DB {
	return tx.Model(&Skill{}).Select("id").
		Where("team_workspace_id IN (?)", tx.Model(&teammodel.TeamWorkspace{}).Select("id").Where("team_id = ?", teamID))
}

// dropTeamSkillChoices deletes the workspaces' choices of the team's skills,
// once their shares into it are gone.
func dropTeamSkillChoices(tx *gorm.DB, teamID int64, workspaceIDs []int64) error {
	if len(workspaceIDs) == 0 {
		return nil
	}
	return tx.Where("workspace_id IN ? AND skill_id IN (?)", workspaceIDs, teamSkillsOfTeam(tx, teamID)).
		Delete(&teammodel.TeamSkillChoice{}).Error
}

// deleteTeamSkills deletes the team's skills, their files and choices, and
// returns the blobs to purge once the change commits.
func deleteTeamSkills(tx *gorm.DB, teamID int64) ([]string, error) {
	var blobs []string
	if err := tx.Model(&SkillFile{}).Where("skill_id IN (?)", teamSkillsOfTeam(tx, teamID)).Pluck("storage_id", &blobs).Error; err != nil {
		return nil, err
	}
	for _, m := range []any{&teammodel.TeamSkillChoice{}, &SkillFile{}} {
		if err := tx.Where("skill_id IN (?)", teamSkillsOfTeam(tx, teamID)).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	err := tx.Where("team_workspace_id IN (?)", tx.Model(&teammodel.TeamWorkspace{}).Select("id").Where("team_id = ?", teamID)).
		Delete(&Skill{}).Error
	return blobs, err
}
