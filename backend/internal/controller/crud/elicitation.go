// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/mustafaturan/monoflake"
)

// elicitationMaxWait is the longest the elicit tool waits (mcp's
// elicitMaxTimeout; that package imports this one). Questions asked before
// they carried an expiresAt are past their deadline once this has passed.
const elicitationMaxWait = time.Hour

const errElicitationAnswered err = "the elicitation is answered"

// CloseExpiredElicitation closes a question to the human that is past its
// deadline, for an answer that found nobody waiting for it.
//
// Only the deadline makes that safe: the agent may be waiting on another
// instance, so nobody waiting here proves nothing before it.
//
// Not audited, as answering the question is not.
func (c *controller) CloseExpiredElicitation(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	t, err := c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	for _, msg := range t.Messages {
		if status := questionClosedWith(msg, req.RequestID); status != "" {
			return &entity.CloseExpiredElicitationResponse{Closed: true, TaskClosed: status, Task: modelMapper.FromTaskModelToTaskEntity(t)}, nil
		}
		meta, ok := pendingElicitation(msg, req.RequestID)
		if !ok {
			continue
		}
		if time.Now().Before(elicitationDeadline(meta, msg.CreatedAt)) {
			return &entity.CloseExpiredElicitationResponse{}, nil
		}
		// Looked at again under the lock: an answer may have just come in.
		_, err := c.repository.MergeMessageMetadata(ctx, req.TaskID, msg.ID, func(held map[string]any) error {
			if held["status"] != "pending" {
				return errElicitationAnswered
			}
			held["status"] = "cancel"
			return nil
		})
		if errors.Is(err, errElicitationAnswered) {
			break
		}
		if err != nil {
			return nil, err
		}
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionMessageUpdate,
			WorkspaceID:  req.WorkspaceID,
			UserID:       uid,
			ResourceType: entity.ResourceMessage,
			ResourceID:   msg.ID,
			Actor:        entity.ActorHuman,
		})
		if t, err = c.repository.GetTask(ctx, req.WorkspaceID, req.TaskID, uid); err != nil {
			return nil, err
		}
		return &entity.CloseExpiredElicitationResponse{Closed: true, Task: modelMapper.FromTaskModelToTaskEntity(t)}, nil
	}
	return &entity.CloseExpiredElicitationResponse{}, nil
}

// pendingElicitation is msg's metadata when msg is the still-pending question
// requestID names.
func pendingElicitation(msg model.Message, requestID string) (map[string]any, bool) {
	if metadataType(msg.Metadata) != elicitationType {
		return nil, false
	}
	var meta map[string]any
	_ = json.Unmarshal(msg.Metadata, &meta)
	return meta, meta["requestId"] == requestID && meta["status"] == "pending"
}

// questionClosedWith is the status that closed msg with its task, when msg is
// the question requestID names.
func questionClosedWith(msg model.Message, requestID string) string {
	if metadataType(msg.Metadata) != elicitationType {
		return ""
	}
	var meta struct{ RequestID, TaskClosed string }
	_ = json.Unmarshal(msg.Metadata, &meta)
	if meta.RequestID != requestID {
		return ""
	}
	return meta.TaskClosed
}

func elicitationDeadline(meta map[string]any, askedAt time.Time) time.Time {
	if s, ok := meta["expiresAt"].(string); ok {
		if at, err := time.Parse(time.RFC3339, s); err == nil {
			return at
		}
	}
	return askedAt.Add(elicitationMaxWait)
}
