// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
)

// followUpMetadata marks a message as a follow-up. Not a "type": a typed
// message leaves the conversation the supervisor and the page read.
var followUpMetadata = datatypes.JSON(`{"followUp":true}`)

// Why FollowUpTask refuses.
const (
	errFollowUpText     err = "text is required"
	errFollowUpAssignee err = "the task is assigned to the human: a follow-up is for the agent's tasks; reply instead"
	errFollowUpCron     err = "the task is a schedule: follow up one of its runs instead"
	errRateLimited      err = "rate limit exceeded"
)

// IsFollowUp says whether a message is a follow-up FollowUpTask posted, from
// its metadata as stored.
func IsFollowUp(m entity.Message) bool {
	var meta struct {
		FollowUp bool `json:"followUp"`
	}
	return len(m.MetadataJSON) > 0 && json.Unmarshal(m.MetadataJSON, &meta) == nil && meta.FollowUp
}

// FollowUpTask posts text to an agent's task as a follow-up and hands the
// task back to the agent: notstarted, so the poller offers it again with the
// follow-up before its body, unless the agent is on it, ongoing.
func (c *controller) FollowUpTask(ctx context.Context, req entity.FollowUpTaskRequest) (*entity.FollowUpTaskResponse, error) {
	if strings.TrimSpace(req.Text) == "" {
		return nil, errFollowUpText
	}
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
		return nil, errFollowUpAssignee
	}
	if m.Status == "cron" {
		return nil, errFollowUpCron
	}
	if m.Status == "paused" {
		return nil, entity.ErrTaskPaused
	}
	if ctx, _, err = c.asSupervisor(ctx, req.BySupervisor, uid); err != nil {
		return nil, err
	}

	msg := model.Message{
		ID:        c.idgen.NextID(),
		CreatedAt: time.Now(),
		TaskID:    m.ID,
		UserID:    uid,
		Sender:    "human",
		Text:      req.Text,
		Metadata:  followUpMetadata,
	}

	updated, err := c.asItStands(ctx, m, func(next *model.Task) ([]string, error) {
		if next.Status == "cron" {
			return nil, errFollowUpCron
		}
		if next.Assignee != "agent" {
			return nil, errFollowUpAssignee
		}
		if next.Status != "ongoing" {
			next.Status = "notstarted"
		}
		next.UpdatedAt = time.Now()
		return []string{"Status"}, nil
	}, func(next model.Task, columns []string) (model.Task, error) {
		// In one write with the status, and waiting by it: a task taken up
		// meanwhile has the message wait for its agent. One not yet taken up is
		// offered again with its follow-ups.
		msg.WaitsForAgent = next.Status == "ongoing"
		return c.repository.PostMessage(ctx, msg, next, columns...)
	})
	if err != nil {
		return nil, err
	}
	c.heardMessage(ctx, m, msg)
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMessageCreate,
		WorkspaceID:  req.WorkspaceID,
		UserID:       uid,
		ResourceType: entity.ResourceMessage,
		ResourceID:   msg.ID,
		Actor:        entity.ActorHuman,
	})

	c.emitEvent(ctx, entity.CRUDEvent{
		Action:        entity.ActionTaskUpdate,
		WorkspaceID:   updated.WorkspaceID,
		UserID:        updated.UserID,
		ResourceType:  entity.ResourceTask,
		ResourceID:    updated.ID,
		Actor:         entity.ActorHuman,
		StatusChanged: updated.StatusChanged,
	})
	return &entity.FollowUpTaskResponse{Task: modelMapper.FromTaskModelToTaskEntity(updated), MessageID: msg.ID}, nil
}
