// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

// MessageTypeAgentHandoff marks the divider a handoff posts in the thread.
const MessageTypeAgentHandoff = "agent_handoff"

// Why HandOffTask refuses.
var (
	errHandOffAgent    = &entity.HandOffError{Message: "agent is required"}
	errHandOffAssignee = &entity.HandOffError{Message: "the task is assigned to the human: assign it to the agent first"}
	errHandOffCron     = &entity.HandOffError{Message: "the task is a schedule: hand off one of its runs instead"}
)

// handOffDivider is what the divider records: the agent the task leaves, the
// one it goes to, and the model and level it is to run on.
type handOffDivider struct {
	Type   string `json:"type"`
	From   string `json:"from,omitempty"`
	To     string `json:"to"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// HandOffTask gives an agent's task to another agent. It names the new agent,
// model and level on the task, posts a divider and the text, if any, as a
// follow-up, forgets the session the task last ran on, and puts the task back
// to notstarted, so the new agent is handed it as any task, and reads the
// thread with task get. Handing back to an earlier agent starts afresh.
func (c *controller) HandOffTask(ctx context.Context, req entity.HandOffTaskRequest) (*entity.HandOffTaskResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if c.limiter != nil && !c.limiter.AllowMessage(uid) {
		return nil, errRateLimited
	}
	if _, err := c.ensureActiveWorkspace(ctx, req.WorkspaceID, req.UserID); err != nil {
		return nil, err
	}
	m, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	if m.Assignee != "agent" {
		return nil, errHandOffAssignee
	}
	if m.Status == "cron" {
		return nil, errHandOffCron
	}
	if m.Status == "paused" {
		return nil, entity.ErrTaskPaused
	}
	to := entity.Task{ChosenAgent: req.Agent, ChosenModel: req.Model, ChosenEffort: req.Effort}
	c.fileTaskChoice(ctx, &to)
	if to.ChosenAgentID == 0 {
		return nil, errHandOffAgent
	}
	if to.ChosenAgentID == m.AgentID {
		return nil, &entity.HandOffError{Message: "the task is already " + to.ChosenAgent + "'s", Conflict: true}
	}
	var from string
	if m.AgentID != 0 {
		names, _, err := c.taskAgents.Names(ctx, []int64{m.AgentID}, nil)
		if err != nil {
			return nil, err
		}
		from = names[m.AgentID]
	}

	// Read before anything is written: a hand-off half done cannot be repeated.
	left, err := c.markedTurn(ctx, m.ID, req.WorkspaceID, uid)
	if err != nil {
		return nil, err
	}

	divider, _ := json.Marshal(handOffDivider{Type: MessageTypeAgentHandoff, From: from, To: to.ChosenAgent, Model: to.ChosenModel, Effort: to.ChosenEffort})
	msgs := []model.Message{{ID: c.idgen.NextID(), CreatedAt: time.Now(), TaskID: m.ID, UserID: uid, Sender: "human",
		Text: handOffText(from, to), Metadata: divider}}
	if text := strings.TrimSpace(req.Text); text != "" {
		msgs = append(msgs, model.Message{ID: c.idgen.NextID(), CreatedAt: time.Now(), TaskID: m.ID, UserID: uid, Sender: "human",
			Text: text, Metadata: followUpMetadata})
	}
	for _, msg := range msgs {
		if err := c.repository.CreateMessage(ctx, msg); err != nil {
			return nil, err
		}
		c.heardMessage(ctx, m, msg)
		c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionMessageCreate, WorkspaceID: req.WorkspaceID, UserID: uid,
			ResourceType: entity.ResourceMessage, ResourceID: msg.ID, Actor: entity.ActorHuman})
	}

	putTaskChoice(&m, to)
	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		if next.Status == "cron" {
			return nil, errHandOffCron
		}
		next.Status, next.UpdatedAt = "notstarted", time.Now()
		return []string{"AgentID", "AgentModelID", "AgentEffortID", "AgentModeID", "Status"}, nil
	}, func(next model.Task, columns []string) (model.Task, error) {
		return c.repository.UpdateTask(ctx, next, columns...)
	})
	if err != nil {
		return nil, err
	}
	// Another agent cannot take the session up, and the one that left it is
	// to start afresh when the task comes back to it.
	if now, err := c.markedTurn(ctx, updated.ID, req.WorkspaceID, uid); err == nil {
		left = now // one may have ended or begun meanwhile
	}
	if err := c.repository.DeleteTaskAgentSession(ctx, updated.ID); err != nil {
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: updated.WorkspaceID, UserID: updated.UserID,
		ResourceType: entity.ResourceTask, ResourceID: updated.ID, Actor: entity.ActorHuman, StatusChanged: updated.StatusChanged})

	task := modelMapper.FromTaskModelToTaskEntity(updated)
	takeTaskChoice(&task, to)
	return &entity.HandOffTaskResponse{Task: task, LeftTurn: left}, nil
}

// markedTurn is the turn marked as running on a task's agent session, nil for
// none.
func (c *controller) markedTurn(ctx context.Context, taskID, workspaceID, userID int64) (*agentlink.CutTurn, error) {
	s, err := c.repository.GetTaskAgentSession(ctx, taskID, workspaceID, userID)
	if errors.Is(err, base.ErrNotFound) {
		return nil, nil
	}
	if err != nil || s.TurnStartedAt == nil {
		return nil, err
	}
	t := agenttask.MarkedTurn(s)
	return &t, nil
}

// handOffText is the divider as text, for wherever cards are not drawn:
// "Handed off · claude-code → codex-acp · GPT-5 · High".
func handOffText(from string, to entity.Task) string {
	parts := []string{"Handed off"}
	if from != "" {
		parts = append(parts, from+" → "+to.ChosenAgent)
	} else {
		parts = append(parts, "to "+to.ChosenAgent)
	}
	for _, s := range []string{to.ChosenModel, to.ChosenEffort} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}
