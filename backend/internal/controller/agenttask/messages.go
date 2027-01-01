// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Reply posts the agent's message to a task, starting a task that had not,
// unless it is assigned to the human.
// Its attachments are already saved: the MCP server saves them first, since
// a card in the message names them by their stored links.
func (c Controller) Reply(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
	// What the agent writes is put down to its workspace.
	ctx = entity.WithAgentWorkspace(ctx, c.workspaceID)
	id := monoflake.IDFromBase62(chatID)
	if id == 0 {
		return 0, fmt.Errorf("invalid chat ID: %s", chatID)
	}
	taskID := id.Int64()
	m, err := c.task(ctx, taskID)
	if err != nil {
		return 0, err
	}

	var attsData []byte
	if len(attachments) > 0 {
		attsData, _ = json.Marshal(attachments)
	}

	var metadataJSON datatypes.JSON
	if metadata != nil {
		if b, err := json.Marshal(metadata); err == nil {
			metadataJSON = datatypes.JSON(b)
		}
	}

	uid := c.uid()
	// A usage footer is no sign the task was started: a turn marks its task
	// ongoing before it prompts, and a delivery stopped before its turn began
	// still ends with one (#1351), which must leave the task to be sent again.
	// A task assigned to the human changes status only by hand.
	if m.Status == "notstarted" && m.Assignee != "human" && !isUsageFooter(metadataJSON) && !isDenialNote(metadataJSON) {
		// Refused, and left as it is, when a person settled it meanwhile.
		m.IfStatus, m.Status = m.Status, "ongoing"
		_, _ = c.Repo.UpdateTaskByAgent(ctx, m, "Status")
	}

	msgID := c.IDs.NextID()
	msg := model.Message{
		ID:          msgID,
		CreatedAt:   time.Now(),
		TaskID:      taskID,
		UserID:      uid,
		Sender:      "agent",
		Text:        text,
		Attachments: datatypes.JSON(attsData),
		Metadata:    metadataJSON,
	}

	if err := c.Repo.CreateMessage(ctx, msg); err != nil {
		// Only a task that is gone has no message for sure: a failure that
		// came as the database committed may have stored it.
		if gone := c.Repo.CheckTaskOwner(context.WithoutCancel(ctx), taskID, uid); errors.Is(gone, entity.ErrNotFound) {
			return 0, err
		}
		return 0, entity.MayBeStoredError{Err: err}
	}
	c.heard(ctx, m, msg)

	c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionMessageCreate,
			WorkspaceID:  c.workspaceID,
			UserID:       uid,
			ResourceType: entity.ResourceMessage,
			ResourceID:   msgID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginMCP,
		},
	})

	if latest, err := c.Repo.GetTask(ctx, c.workspaceID, taskID, uid); err == nil {
		c.publishTask(c.taskView(ctx, latest))
	}
	return msgID, nil
}

// EditMessage changes one of the task's messages in place, with what edit
// makes of it. An edit is no new message: nothing is notified, and the page
// only reloads the task.
func (c Controller) EditMessage(ctx context.Context, taskID, messageID int64, edit func(entity.Message) (string, []byte, error)) error {
	t, err := c.task(ctx, taskID)
	if err != nil {
		return err
	}
	var edited model.Message
	if err := c.Repo.EditMessage(ctx, taskID, messageID, func(m model.Message) (string, []byte, error) {
		text, metadata, err := edit(modelMapper.FromMessageModelToMessageEntity(m))
		edited, edited.Text, edited.Metadata = m, text, metadata
		return text, metadata, err
	}); err != nil {
		return err
	}
	c.heard(ctx, t, edited)
	if latest, err := c.Repo.GetTask(ctx, c.workspaceID, taskID, c.uid()); err == nil {
		c.publishTask(c.taskView(ctx, latest))
	}
	return nil
}

// UpdateMessageMetadata merges metadata into what a message's holds, key by
// key, a null taking its key out, and announces the change. A card its task closed takes no answer.
func (c Controller) UpdateMessageMetadata(ctx context.Context, taskID int64, messageID int64, metadata any) error {
	b, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	var update map[string]any
	if err := json.Unmarshal(b, &update); err != nil {
		return fmt.Errorf("message metadata is not an object: %w", err)
	}
	m, err := c.Repo.MergeMessageMetadata(ctx, taskID, messageID, func(held map[string]any) error {
		if err := entity.CheckClosedCard(held, update); err != nil {
			return err
		}
		maps.Copy(held, update)
		maps.DeleteFunc(held, func(key string, v any) bool { _, set := update[key]; return set && v == nil })
		return nil
	})
	if err != nil {
		return err
	}
	uid := c.uid()
	// A card updated in place carries only the card: the text was heard when
	// written.
	if card := modelMapper.AddOnCard(b); card != nil {
		c.heard(ctx, model.Task{ID: taskID, UserID: uid, WorkspaceID: c.workspaceID},
			model.Message{ID: messageID, TaskID: taskID, Sender: m.Sender, ByWorkspaceID: m.ByWorkspaceID, AgentID: m.AgentID, Metadata: card})
	}
	if latest, err := c.Repo.GetTask(ctx, c.workspaceID, taskID, uid); err != nil {
		zlog.Warn().Err(err).Int64("taskID", taskID).Msg("[agenttask] failed to get the task: the page is not sent the change")
	} else {
		c.publishTask(mapper.FromTaskEntityToEventView(modelMapper.FromTaskModelToTaskEntity(latest)))
	}

	// Slack and telemetry read it off the CRUD topic.
	c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionMessageUpdate,
			WorkspaceID:  c.workspaceID,
			UserID:       uid,
			ResourceType: entity.ResourceMessage,
			ResourceID:   messageID,
			Actor:        entity.ActorHuman,
			Origin:       entity.OriginAPI,
		},
	})
	return nil
}

// isDenialNote is whether a message's metadata makes it the note of a turn
// ended on a denial, which starts nothing either: its task may have been handed
// to another agent meanwhile.
func isDenialNote(metadata datatypes.JSON) bool {
	var m struct {
		Command *string `json:"deniedCommand"`
	}
	return len(metadata) > 0 && json.Unmarshal(metadata, &m) == nil && m.Command != nil
}

// isUsageFooter is whether a message's metadata makes it the task's usage
// footer.
func isUsageFooter(metadata datatypes.JSON) bool {
	var m struct {
		Type string `json:"type"`
	}
	return len(metadata) > 0 && json.Unmarshal(metadata, &m) == nil && m.Type == entity.MessageTypeAgentUsage
}
