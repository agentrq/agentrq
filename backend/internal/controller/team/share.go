// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/addonevent"
	"github.com/agentrq/agentrq/backend/internal/controller/teamview"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

func shareEntity(s base.WorkspaceShareWithTeam) entity.WorkspaceShare {
	return entity.WorkspaceShare{
		TeamID: s.TeamID, TeamName: s.TeamName, WorkspaceID: s.WorkspaceID,
		SharedParts: entity.SharedParts{
			Tasks: !s.HideTasks, Memory: !s.HideMemory, AutoOptInSkills: !s.ManualTeamSkills,
			TeamMission: !s.OwnMission, TeamSelfLearningNote: !s.OwnSelfLearningNote,
		},
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

// onOff is how an activity's details name a part shared or held back.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (c *controller) ListShares(ctx context.Context, userID, workspaceID int64) ([]entity.WorkspaceShare, error) {
	if _, err := c.repo.GetWorkspace(ctx, workspaceID, userID); err != nil {
		return nil, err
	}
	rows, err := c.repo.ListWorkspaceShares(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.WorkspaceShare, len(rows))
	for i, s := range rows {
		out[i] = shareEntity(s)
	}
	return out, nil
}

// workspaceActivity is a new activity that names the workspace as it was
// called then, which the log keeps after it is renamed or deleted.
func (c *controller) workspaceActivity(ws model.Workspace) model.TeamManagementActivity {
	act := c.activity()
	act.Details = base.TeamActivityDetails(map[string]string{"workspaceName": ws.Name})
	return act
}

// ShareWorkspace shares the account's workspace with a team it is in, where
// it shows in the team workspace of its name, created when the team has none, letting the team read the parts given; on a
// workspace already shared, it sets the parts. The repository checks the
// account is in the team, under the team's lock.
func (c *controller) ShareWorkspace(ctx context.Context, ch entity.TeamChange, workspaceID int64, parts entity.SharedParts) (entity.WorkspaceShare, error) {
	ws, err := c.repo.GetWorkspace(ctx, workspaceID, ch.UserID)
	if err != nil {
		return entity.WorkspaceShare{}, err
	}
	if ws.ForkOfID != 0 {
		return entity.WorkspaceShare{}, teamErr(entity.TeamInvalid, "a fork follows its parent: share the parent workspace instead")
	}
	if ws.ArchivedAt != nil {
		return entity.WorkspaceShare{}, teamErr(entity.TeamInvalid, "an archived workspace cannot be shared")
	}
	now := c.now()
	// Its id is taken first, so a team workspace created by the share is
	// recorded before the share. One created starts with the sharer's
	// mission and self-learning note, each one its share uses.
	tw := model.TeamWorkspace{
		ID: c.ids.NextID(), CreatedAt: now, UpdatedAt: now, Name: strings.TrimSpace(ws.Name), NameKey: teamview.WorkspaceKey(ws.Name), Version: 1,
		Mission: ws.Description, SelfLearningLoopNote: ws.SelfLearningLoopNote,
	}
	act := c.activity()
	act.Details = base.TeamActivityDetails(map[string]string{
		"workspaceName": ws.Name, "tasks": onOff(parts.Tasks), "memory": onOff(parts.Memory),
		"autoOptInSkills": onOff(parts.AutoOptInSkills), "teamMission": onOff(parts.TeamMission),
		"teamSelfLearningNote": onOff(parts.TeamSelfLearningNote),
	})
	s, next, err := c.repo.SetWorkspaceShare(ctx, model.WorkspaceShare{
		ID: c.ids.NextID(), TeamID: ch.TeamID, WorkspaceID: workspaceID, UserID: ch.UserID, CreatedAt: now, UpdatedAt: now,
		HideTasks: !parts.Tasks, HideMemory: !parts.Memory, ManualTeamSkills: !parts.AutoOptInSkills,
		OwnMission: !parts.TeamMission, OwnSelfLearningNote: !parts.TeamSelfLearningNote,
		KeepMission: parts.KeepTeamMission, KeepSelfLearningNote: parts.KeepTeamSelfLearningNote,
	}, tw, c.ids.NextID, ch.Version, act)
	if err != nil {
		return entity.WorkspaceShare{}, fromRepo(err)
	}
	c.emitShared(ctx, ch.UserID, workspaceID, ch.TeamID)
	out := shareEntity(s)
	out.Version = next
	return out, nil
}

func (c *controller) UnshareWorkspace(ctx context.Context, ch entity.TeamChange, workspaceID int64) (int64, error) {
	ws, err := c.repo.GetWorkspace(ctx, workspaceID, ch.UserID)
	if err != nil {
		return 0, err
	}
	var next int64
	err = c.keeping(ctx, base.TeamSkillsLeaving{TeamID: ch.TeamID, WorkspaceID: workspaceID}, func(keep base.TeamSkillCopies) ([]string, error) {
		var err error
		next, err = c.repo.DeleteWorkspaceShare(ctx, workspaceID, ch.TeamID, ch.UserID, ch.Version, c.workspaceActivity(ws), keep)
		return nil, err
	})
	return next, err
}

func (c *controller) CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return c.repo.CanReadTasksInTeam(ctx, userID, teamID, workspaceID)
}

func (c *controller) ListTeamWorkspaces(ctx context.Context, userID, teamID int64) ([]entity.TeamWorkspace, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return nil, err
	}
	rows, err := c.repo.ListTeamWorkspaces(ctx, teamID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.TeamWorkspace, len(rows))
	for i, w := range rows {
		out[i] = entity.TeamWorkspace{
			ID: w.ID, Name: w.Name, ForkOfID: w.ForkOfID, TeamWorkspaceID: w.TeamWorkspaceID, SharedName: w.SharedName,
			OwnerID: w.UserID, OwnerName: w.OwnerName, OwnerPicture: w.OwnerPicture,
			Tasks: !w.HideTasks,
		}
	}
	return out, nil
}

func teamWorkspaceTexts(tw model.TeamWorkspace) entity.TeamWorkspaceTexts {
	return entity.TeamWorkspaceTexts{
		TeamID: tw.TeamID, TeamWorkspaceID: tw.ID, Name: tw.Name,
		Mission: tw.Mission, SelfLearningLoopNote: tw.SelfLearningLoopNote, UpdatedAt: tw.UpdatedAt,
	}
}

// GetTeamWorkspaceTexts is a team workspace's mission and self-learning
// note, for a member of its team.
func (c *controller) GetTeamWorkspaceTexts(ctx context.Context, userID, teamID, teamWorkspaceID int64) (entity.TeamWorkspaceTexts, error) {
	tw, err := c.repo.GetTeamWorkspace(ctx, userID, teamID, teamWorkspaceID)
	if err != nil {
		return entity.TeamWorkspaceTexts{}, err
	}
	return teamWorkspaceTexts(tw), nil
}

// SetTeamWorkspaceTexts sets a team workspace's mission and self-learning
// note, which the agents of the workspaces shared into it get in place of
// their own; or copies both from a member's workspace shared into it.
func (c *controller) SetTeamWorkspaceTexts(ctx context.Context, ch entity.TeamChange, rq entity.SetTeamWorkspaceTexts) (entity.TeamWorkspaceTexts, error) {
	tw, next, err := c.repo.SetTeamWorkspaceTexts(ctx, model.TeamWorkspace{
		ID: rq.TeamWorkspaceID, TeamID: ch.TeamID, Mission: rq.Mission, SelfLearningLoopNote: rq.SelfLearningLoopNote,
	}, ch.UserID, ch.Version, rq.FromWorkspaceID, c.activity())
	if err != nil {
		return entity.TeamWorkspaceTexts{}, fromRepo(err)
	}
	audit.SuccessFromContext(ctx, audit.TeamWorkspaceUpdate).Str("team_id", monoflake.ID(ch.TeamID).String()).
		Str("team_workspace_id", monoflake.ID(rq.TeamWorkspaceID).String()).Msg("team workspace texts changed")
	c.emit(ctx, entity.ActionTeamWorkspaceTextsSave, ch.UserID, 0, ch.TeamID)
	out := teamWorkspaceTexts(tw)
	out.Version = next
	return out, nil
}

// emitShared tells of a workspace shared with a team as an add-on tells of
// it, through Host.Emit's path: the event consumer, hooks and add-ons take
// the same workspace.shared either way.
func (c *controller) emitShared(ctx context.Context, userID, workspaceID, teamID int64) {
	if c.pubsub == nil {
		return
	}
	_ = addonevent.Publish(ctx, c.pubsub, addon.Event{
		Type: "workspace.shared", WorkspaceID: workspaceID, UserID: userID,
		Resource: "team", ResourceID: teamID, Actor: "human", Origin: "api",
	})
}
