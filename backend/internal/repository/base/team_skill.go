// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The team skills' store is the Teams add-on's, teamrepo: these name its
// types and forward to it, converting the server's skill rows, the same
// columns, at the edge.
const (
	// ErrTeamSkillCap is a new team skill in a team workspace that holds as
	// many as it may.
	ErrTeamSkillCap = teamrepo.ErrSkillCap
	// ErrTeamSkillOff is a write to a team skill the workspace is opted out of.
	ErrTeamSkillOff = teamrepo.ErrSkillOff
)

type (
	// TeamSkillAccess is who reaches a team skill: teamrepo.SkillAccess.
	TeamSkillAccess = teamrepo.SkillAccess
	// WorkspaceTeamWorkspace is a team workspace a workspace is shared into.
	WorkspaceTeamWorkspace = teamrepo.WorkspaceTeamWorkspace
)

// teamSkillOn is whether workspace_shares AS sh's workspace is opted into
// skills: its choice row's, or with none the share's auto opt-in. Two
// false arguments. teamrepo has its own.
const teamSkillOn = "(CASE WHEN choice.id IS NULL THEN sh.manual_team_skills = ? ELSE choice.off = ? END)"

// TeamSkillRow is a team workspace's skill as one workspace, or a member,
// sees it: its team and team workspace, and whether the workspace is opted
// in (always true for a member's read on the team's page).
type TeamSkillRow struct {
	model.Skill       `gorm:"embedded"`
	TeamID            int64
	TeamWorkspaceName string
	On                bool `gorm:"column:opted_in"`
}

func teamSkillRow(r teamrepo.SkillRow) TeamSkillRow {
	return TeamSkillRow{Skill: model.Skill(r.Skill), TeamID: r.TeamID, TeamWorkspaceName: r.TeamWorkspaceName, On: r.On}
}

func teamSkillRows(rows []teamrepo.SkillRow, err error) ([]TeamSkillRow, error) {
	if err != nil {
		return nil, err
	}
	out := make([]TeamSkillRow, len(rows))
	for i, r := range rows {
		out[i] = teamSkillRow(r)
	}
	return out, nil
}

func teamSkillFiles(files []model.SkillFile) []teamrepo.SkillFile {
	out := make([]teamrepo.SkillFile, len(files))
	for i, f := range files {
		out[i] = teamrepo.SkillFile(f)
	}
	return out
}

// ListWorkspaceTeamSkills forwards to teamrepo.
func (r *repository) ListWorkspaceTeamSkills(ctx context.Context, workspaceID int64, q string, onlyOn bool) ([]TeamSkillRow, error) {
	return teamSkillRows(r.teams.ListWorkspaceTeamSkills(ctx, workspaceID, q, onlyOn))
}

// GetWorkspaceTeamSkill forwards to teamrepo.
func (r *repository) GetWorkspaceTeamSkill(ctx context.Context, workspaceID int64, name string) (TeamSkillRow, error) {
	row, err := r.teams.GetWorkspaceTeamSkill(ctx, workspaceID, name)
	if err != nil {
		return TeamSkillRow{}, err
	}
	return teamSkillRow(row), nil
}

// ListWorkspaceTeamWorkspaces forwards to teamrepo.
func (r *repository) ListWorkspaceTeamWorkspaces(ctx context.Context, workspaceID int64) ([]WorkspaceTeamWorkspace, error) {
	return r.teams.ListWorkspaceTeamWorkspaces(ctx, workspaceID)
}

// ListTeamWorkspaceSkills forwards to teamrepo.
func (r *repository) ListTeamWorkspaceSkills(ctx context.Context, userID, teamID, teamWorkspaceID int64) ([]TeamSkillRow, error) {
	return teamSkillRows(r.teams.ListTeamWorkspaceSkills(ctx, userID, teamID, teamWorkspaceID))
}

// GetTeamSkill forwards to teamrepo.
func (r *repository) GetTeamSkill(ctx context.Context, userID, teamID, skillID int64) (TeamSkillRow, error) {
	row, err := r.teams.GetTeamSkill(ctx, userID, teamID, skillID)
	if err != nil {
		return TeamSkillRow{}, err
	}
	return teamSkillRow(row), nil
}

// CreateTeamSkill forwards to teamrepo.
func (r *repository) CreateTeamSkill(ctx context.Context, a TeamSkillAccess, s model.Skill, files []model.SkillFile, maxSkills int) (model.Skill, int64, error) {
	saved, teamID, err := r.teams.CreateTeamSkill(ctx, a, teamrepo.Skill(s), teamSkillFiles(files), maxSkills)
	return model.Skill(saved), teamID, err
}

// ReplaceTeamSkill forwards to teamrepo.
func (r *repository) ReplaceTeamSkill(ctx context.Context, a TeamSkillAccess, s model.Skill, files []model.SkillFile) (model.Skill, []string, error) {
	saved, dropped, err := r.teams.ReplaceTeamSkill(ctx, a, teamrepo.Skill(s), teamSkillFiles(files))
	return model.Skill(saved), dropped, err
}

// UpsertTeamSkillFile forwards to teamrepo.
func (r *repository) UpsertTeamSkillFile(ctx context.Context, a TeamSkillAccess, s model.Skill, f model.SkillFile, expect *int64) (model.Skill, model.SkillFile, string, error) {
	saved, stored, replaced, err := r.teams.UpsertTeamSkillFile(ctx, a, teamrepo.Skill(s), teamrepo.SkillFile(f), expect)
	return model.Skill(saved), model.SkillFile(stored), replaced, err
}

// DeleteTeamSkillFile forwards to teamrepo.
func (r *repository) DeleteTeamSkillFile(ctx context.Context, a TeamSkillAccess, s model.Skill, path string) (model.Skill, string, error) {
	saved, storageID, err := r.teams.DeleteTeamSkillFile(ctx, a, teamrepo.Skill(s), path)
	return model.Skill(saved), storageID, err
}

// DeleteTeamSkill forwards to teamrepo.
func (r *repository) DeleteTeamSkill(ctx context.Context, a TeamSkillAccess, skillID int64) (int64, []string, error) {
	return r.teams.DeleteTeamSkill(ctx, a, skillID)
}

// SetTeamSkillChoice forwards to teamrepo.
func (r *repository) SetTeamSkillChoice(ctx context.Context, a TeamSkillAccess, c model.TeamSkillChoice) (int64, error) {
	return r.teams.SetTeamSkillChoice(ctx, a, c)
}

// OptOutTeamSkill forwards to teamrepo.
func (r *repository) OptOutTeamSkill(ctx context.Context, a TeamSkillAccess, c model.TeamSkillChoice) (int64, bool, []string, error) {
	return r.teams.OptOutTeamSkill(ctx, a, c)
}

// GiveSkillToTeam forwards to teamrepo.
func (r *repository) GiveSkillToTeam(ctx context.Context, a TeamSkillAccess, userID, skillID, teamWorkspaceID int64, files []model.SkillFile, maxSkills int) (int64, []string, error) {
	return r.teams.GiveSkillToTeam(ctx, a, userID, skillID, teamWorkspaceID, teamSkillFiles(files), maxSkills)
}
