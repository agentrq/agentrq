// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Notes reads the workspace's notes for its agent as they are now, so an edit
// reaches tasks already queued; the copy read when the server started is used
// if that read fails. A note an add-on gives in use, such as a team
// workspace's its share uses, replaces the workspace's own.
func (c Controller) Notes(ctx context.Context) string {
	_, note := c.texts(ctx)
	return note
}

// Mission is the mission an add-on gives the workspace's agent in place of
// its own, such as its team workspace's, read as it is now; "" when it gets
// its own, or the add-ons' cannot be read, which leaves the server's own
// description.
func (c Controller) Mission(ctx context.Context) string {
	_, texts := c.addOnTexts(ctx)
	for _, t := range texts {
		if t.MissionInUse {
			return t.Mission
		}
	}
	return ""
}

// texts is the mission and self-learning note the workspace's agent gets: an
// add-on's where it gives one in use, such as its team workspace's, its own
// otherwise.
func (c Controller) texts(ctx context.Context) (mission, note string) {
	workspace, texts := c.addOnTexts(ctx)
	mission, note = workspace.Description, workspace.SelfLearningLoopNote
	for _, t := range texts {
		if t.MissionInUse {
			mission = t.Mission
		}
		if t.SelfLearningLoopNoteInUse {
			note = t.SelfLearningLoopNote
		}
	}
	return mission, note
}

// addOnTexts is the workspace as it is now (the copy read at start when it
// cannot be read), and the texts add-ons give its agent, read through a
// fork's parent. A failed read is logged and reads none.
func (c Controller) addOnTexts(ctx context.Context) (model.Workspace, []addon.WorkspaceText) {
	workspace, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		workspace = c.started
	}
	if c.Texts == nil {
		return workspace, nil
	}
	texts, err := c.Texts(ctx, workspace.ContentID())
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", c.workspaceID).Msg("could not read the team's mission and note")
		return workspace, nil
	}
	return workspace, texts
}
