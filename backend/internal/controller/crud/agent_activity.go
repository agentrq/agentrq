// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"slices"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// RecordSessionOptions keeps the model or effort last asked of a session's
// agent, which Claude Code in a terminal never reports itself.
func (c *controller) RecordSessionOptions(ctx context.Context, req entity.RecordSessionOptionsRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.SessionID).Int64()
	if uid == 0 || id == 0 {
		return fmt.Errorf("invalid session")
	}
	return c.repository.RecordSessionOptions(ctx, id, uid, req.Model, req.Effort)
}

// RecordSessionAsking keeps whether a session's agent has a question waiting on
// its terminal, and says which workspace that is, so its pages can be told.
// Only a question that was not already waiting is announced, for the
// notifications: agentrqd says it again on each connection.
func (c *controller) RecordSessionAsking(ctx context.Context, req entity.RecordSessionAskingRequest) (*entity.RecordSessionAskingResponse, error) {
	s, changed, err := c.repository.RecordSessionAsking(ctx, req.SessionID, req.MachineID, req.Asking)
	if err != nil {
		return nil, err
	}
	rs := &entity.RecordSessionAskingResponse{}
	// A sign-in's prompt is its own dialog's to show: no agent is asking.
	if s.WorkspaceID == 0 || s.Kind == model.SessionKindACPLogin {
		return rs, nil
	}
	rs.WorkspaceID = monoflake.ID(s.WorkspaceID).String()
	if !req.Asking {
		rs.StillAsking = c.otherAsking(ctx, s.UserID, s.WorkspaceID, s.ID)
	}
	if changed && req.Asking {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionSessionAsking,
			WorkspaceID:  s.WorkspaceID,
			UserID:       s.UserID,
			ResourceType: entity.ResourceSession,
			ResourceID:   s.ID,
			Actor:        entity.ActorAgent,
		})
	}
	return rs, nil
}

// otherAsking reports whether an agent of the workspace other than sessionID's
// has a question waiting: pages hold one flag for the workspace. A failed
// lookup answers no, as [controller.liveAgents] does.
func (c *controller) otherAsking(ctx context.Context, uid, workspaceID, sessionID int64) bool {
	sessions, err := c.repository.ListLiveSessionsByUser(ctx, uid)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents are asking; the workspace is said to have none")
		return false
	}
	return slices.ContainsFunc(sessions, func(s model.Session) bool {
		return s.WorkspaceID == workspaceID && s.ID != sessionID && s.Asking
	})
}

// liveAgents is what the reads of workspaces carry of their agents: those with
// a question waiting in their terminal, as each live session's agentrqd last
// said, and those that do not answer. The live events that say so are never
// sent again, so a page loaded or reconnected later learns it only from a read.
// Best effort, as the team texts are: a failed lookup says neither.
func (c *controller) liveAgents(ctx context.Context, uid int64) (asking map[int64]bool, noAnswer map[int64]quietAgent) {
	sessions, err := c.repository.ListLiveSessionsByUser(ctx, uid)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents are asking; the workspaces are read with none asking")
		return nil, nil
	}
	asking = make(map[int64]bool, len(sessions))
	for _, s := range sessions {
		if s.Asking {
			asking[s.WorkspaceID] = true
		}
	}
	return asking, c.noAnswer(ctx, uid, modelMapper.FromSessionModelsToAgentTurnEntities(sessions))
}

// ListAgentActivity is what the database knows of each workspace's agent: its
// live session, newest first if there are several, and its latest ongoing
// task. Whether it is connected is the MCP server's to say, not this.
func (c *controller) ListAgentActivity(ctx context.Context, req entity.ListAgentActivityRequest) (*entity.ListAgentActivityResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	sessions, err := c.repository.ListLiveSessionsByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	tasks, err := c.repository.LatestOngoingAgentTasks(ctx, uid)
	if err != nil {
		return nil, err
	}

	out := make(map[int64]entity.AgentActivity, len(sessions)+len(tasks))
	ids := make([]int64, 0, len(sessions))
	noAnswer := c.noAnswer(ctx, uid, modelMapper.FromSessionModelsToAgentTurnEntities(sessions))
	for _, s := range sessions {
		if _, seen := out[s.WorkspaceID]; seen {
			continue
		}
		// A workspace with a quiet agent is told by that agent's session.
		q, quiet := noAnswer[s.WorkspaceID]
		if quiet && s.ID != q.session {
			continue
		}
		out[s.WorkspaceID] = entity.AgentActivity{
			WorkspaceID:   s.WorkspaceID,
			MachineID:     s.MachineID,
			Model:         s.Model,
			LastOutputAt:  s.LastOutputAt,
			UsageLimited:  s.UsageLimited,
			UsageResetsAt: s.UsageResetsAt,
		}
		if quiet {
			a := out[s.WorkspaceID]
			a.NoAnswerSince = &q.since
			out[s.WorkspaceID] = a
		}
		ids = append(ids, s.WorkspaceID)
	}
	for wid, tid := range tasks {
		a := out[wid]
		if q, ok := noAnswer[wid]; ok {
			tid = q.tasks[0]
		}
		a.WorkspaceID, a.TaskID = wid, tid
		out[wid] = a
	}
	// Best effort, as nameWorkspaces is: a machine's agents without names
	// are still the answer.
	if len(ids) > 0 {
		if names, err := c.repository.WorkspaceNamesByID(ctx, ids, uid); err == nil {
			for _, id := range ids {
				a := out[id]
				a.WorkspaceName = names[id]
				out[id] = a
			}
		}
	}
	return &entity.ListAgentActivityResponse{Workspaces: out}, nil
}
