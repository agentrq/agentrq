// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// TeamWorkspaceTexts is a team workspace's mission and self-learning note
// as a workspace shared into it sees them, and whether its share keeps the
// workspace's own instead (Own*). MissionInUse and SelfLearningLoopNoteInUse
// mark the team workspace whose text the workspace's agent gets.
type TeamWorkspaceTexts struct {
	TeamWorkspaceID           int64
	TeamID                    int64
	TeamName                  string
	Name                      string
	Mission                   string
	SelfLearningLoopNote      string
	OwnMission                bool
	OwnSelfLearningNote       bool
	MissionInUse              bool `gorm:"-"`
	SelfLearningLoopNoteInUse bool `gorm:"-"`
}

// ListWorkspaceTeamTexts is the mission and note of each team workspace a
// workspace is shared into while its owner is in their team and it is not
// archived, oldest team workspace first. Pass a fork's parent: a fork
// follows its parent's shares. The oldest whose share uses the team's text,
// and whose text is not blank, is marked in use, one for the mission and
// one for the note: the rule team skills of the same name follow.
func (r *Repo) ListWorkspaceTeamTexts(ctx context.Context, workspaceID int64) ([]TeamWorkspaceTexts, error) {
	rows := []TeamWorkspaceTexts{}
	err := r.conn(ctx).Table("addon_teams_workspace_shares AS sh").
		Select("tw.id AS team_workspace_id, tw.team_id, addon_teams_teams.name AS team_name, tw.name, "+
			"COALESCE(tw.mission, '') AS mission, COALESCE(tw.self_learning_loop_note, '') AS self_learning_loop_note, "+
			"sh.own_mission, sh.own_self_learning_note").
		Joins("JOIN workspaces AS w ON w.id = sh.workspace_id AND w.archived_at IS NULL").
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = w.user_id").
		Joins("JOIN addon_teams_workspaces AS tw ON tw.id = sh.team_workspace_id").
		Joins("JOIN addon_teams_teams ON addon_teams_teams.id = tw.team_id").
		Where("sh.workspace_id = ?", workspaceID).
		Order("tw.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	mission, note := false, false
	for i := range rows {
		if !mission && !rows[i].OwnMission && strings.TrimSpace(rows[i].Mission) != "" {
			rows[i].MissionInUse, mission = true, true
		}
		if !note && !rows[i].OwnSelfLearningNote && strings.TrimSpace(rows[i].SelfLearningLoopNote) != "" {
			rows[i].SelfLearningLoopNoteInUse, note = true, true
		}
	}
	return rows, nil
}

// GetTeamWorkspace is a team workspace, for a member of its team;
// addon.ErrNotFound for anyone else or a team workspace of another team.
func (r *Repo) GetTeamWorkspace(ctx context.Context, userID, teamID, teamWorkspaceID int64) (teammodel.TeamWorkspace, error) {
	return MemberTeamWorkspace(r.conn(ctx), userID, teamID, teamWorkspaceID)
}

// SetTeamWorkspaceTexts is a Member, from the team's version, setting a
// team workspace's mission and self-learning note, and returns the team's
// new version. With fromWorkspaceID, both are copied from that workspace,
// which must be shared into the team workspace by a Member, and the texts
// given are ignored. From a teammate's workspace only a text its share uses
// is copied, the team's staying as it is otherwise: one kept for its own
// agent is the teammate's alone. addon.ErrNotFound for a team, team workspace or
// workspace the member cannot reach, or a teammate's sharing neither.
func (r *Repo) SetTeamWorkspaceTexts(ctx context.Context, tw teammodel.TeamWorkspace, userID, version, fromWorkspaceID int64, act teammodel.TeamManagementActivity) (teammodel.TeamWorkspace, int64, error) {
	var out teammodel.TeamWorkspace
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, tw.TeamID, userID, version, act.CreatedAt); err != nil {
			return err
		}
		if out, err = MemberTeamWorkspace(tx, userID, tw.TeamID, tw.ID); err != nil {
			return err
		}
		if fromWorkspaceID != 0 {
			var from copySource
			if from, err = sharedInto(tx, tw.ID, fromWorkspaceID); err != nil {
				return err
			}
			mine := from.UserID == userID
			if !mine && from.OwnMission && from.OwnSelfLearningNote {
				return addon.ErrNotFound
			}
			tw.Mission, tw.SelfLearningLoopNote = out.Mission, out.SelfLearningLoopNote
			if mine || !from.OwnMission {
				tw.Mission = from.Description
			}
			if mine || !from.OwnSelfLearningNote {
				tw.SelfLearningLoopNote = from.SelfLearningLoopNote
			}
		}
		out.Mission, out.SelfLearningLoopNote, out.UpdatedAt = tw.Mission, tw.SelfLearningLoopNote, act.CreatedAt
		if err := tx.Model(&teammodel.TeamWorkspace{}).Where("id = ?", tw.ID).
			Updates(map[string]any{"mission": out.Mission, "self_learning_loop_note": out.SelfLearningLoopNote, "updated_at": out.UpdatedAt}).Error; err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action, act.TargetWorkspaceID = tw.TeamID, userID, teammodel.TeamActivityTeamWorkspaceTexts, nil
		act.Details = TeamActivityDetails(map[string]string{"name": out.Name})
		return Record(tx, act)
	})
	return out, next, err
}

// copySource is a workspace's texts, its owner and whether its share keeps
// each text for its own agent.
type copySource struct {
	Description          string
	SelfLearningLoopNote string
	UserID               int64
	OwnMission           bool
	OwnSelfLearningNote  bool
}

// sharedInto is a workspace shared into the team workspace while its owner
// is in the team and it is not archived; addon.ErrNotFound otherwise.
func sharedInto(tx *gorm.DB, teamWorkspaceID, workspaceID int64) (copySource, error) {
	return first[copySource](tx.Model(&workspaceRow{}).
		Select("COALESCE(workspaces.description, '') AS description, COALESCE(workspaces.self_learning_loop_note, '') AS self_learning_loop_note, "+
			"workspaces.user_id, sh.own_mission, sh.own_self_learning_note").
		Joins("JOIN addon_teams_workspace_shares AS sh ON sh.workspace_id = workspaces.id AND sh.team_workspace_id = ?", teamWorkspaceID).
		Joins("JOIN addon_teams_members AS m ON m.team_id = sh.team_id AND m.user_id = workspaces.user_id").
		Where("workspaces.id = ? AND workspaces.archived_at IS NULL", workspaceID))
}
