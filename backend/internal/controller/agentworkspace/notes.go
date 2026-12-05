// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Notes reads the workspace's notes for its agent as they are now, so an edit
// reaches tasks already queued; the copy read when the server started is used
// if that read fails. A team workspace's note its share uses replaces the
// workspace's own.
func (c Controller) Notes(ctx context.Context) string {
	_, note := c.texts(ctx)
	return note
}

// Mission is the team workspace's mission the workspace's agent gets in place
// of its own, read as it is now; "" when it gets its own, or the team's cannot
// be read, which leaves the server's own description.
func (c Controller) Mission(ctx context.Context) string {
	_, teams := c.teamTexts(ctx)
	for _, t := range teams {
		if t.MissionInUse {
			return t.Mission
		}
	}
	return ""
}

// texts is the mission and self-learning note the workspace's agent gets: its
// team workspace's where its share uses them, its own otherwise.
func (c Controller) texts(ctx context.Context) (mission, note string) {
	workspace, teams := c.teamTexts(ctx)
	mission, note = workspace.Description, workspace.SelfLearningLoopNote
	for _, t := range teams {
		if t.MissionInUse {
			mission = t.Mission
		}
		if t.SelfLearningLoopNoteInUse {
			note = t.SelfLearningLoopNote
		}
	}
	return mission, note
}

// teamTexts is the workspace as it is now (the copy read at start when it
// cannot be read), and the team texts of the team workspaces it is shared
// into: a fork follows its parent's shares. A failed team read is logged and
// reads none.
func (c Controller) teamTexts(ctx context.Context) (model.Workspace, []base.TeamWorkspaceTexts) {
	workspace, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		workspace = c.started
	}
	teams, err := c.Repo.ListWorkspaceTeamTexts(ctx, workspace.ContentID())
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", c.workspaceID).Msg("could not read the team's mission and note")
		return workspace, nil
	}
	return workspace, teams
}
