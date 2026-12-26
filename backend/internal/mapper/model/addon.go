// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// FromMessageModelToAddOnMessage is message m, saved on task t, as an add-on
// hears it: put down, as the repository puts it down, to the agent and
// workspace ctx names when m names none.
func FromMessageModelToAddOnMessage(ctx context.Context, t model.Task, m model.Message) addon.Message {
	if m.ByWorkspaceID == 0 {
		m.ByWorkspaceID = attribution.Workspace(ctx)
	}
	if m.Sender == "agent" && m.AgentID == 0 {
		m.AgentID = attribution.AgentOf(ctx).ID
	}
	return addon.Message{
		ID: m.ID, TaskID: t.ID, UserID: t.UserID, WorkspaceID: t.WorkspaceID, Sender: m.Sender, Text: m.Text,
		Card: AddOnCard(m.Metadata), ByWorkspaceID: m.ByWorkspaceID, AgentID: m.AgentID,
	}
}

// AddOnCard is a message's metadata when it is an A2UI card, nil otherwise.
func AddOnCard(metadata []byte) []byte {
	var m struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(metadata, &m) != nil || m.Type != "a2ui" {
		return nil
	}
	return metadata
}

// FromTaskModelToAddOnTask is task t as an add-on reads it.
func FromTaskModelToAddOnTask(t model.Task) addon.Task {
	return addon.Task{ID: t.ID, UserID: t.UserID, WorkspaceID: t.WorkspaceID, Title: t.Title, Status: t.Status, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

// AddOnCaller is who makes the change ctx carries, as an add-on reads it.
func AddOnCaller(ctx context.Context) addon.Caller {
	return addon.Caller{Origin: entity.GetOrigin(ctx).String(), WorkspaceID: attribution.Workspace(ctx), AgentID: attribution.AgentOf(ctx).ID}
}

// FromAddOnNewTaskToCreateTaskRequest is the server's request to create an add-on's task: by
// an agent when the supervisor or an MCP call makes it, the files typed as
// ones a browser cannot run.
func FromAddOnNewTaskToCreateTaskRequest(ctx context.Context, t addon.NewTask) entity.CreateTaskRequest {
	createdBy := "human"
	if t.BySupervisor || entity.GetOrigin(ctx) == entity.OriginMCP {
		createdBy = "agent"
	}
	var atts []entity.Attachment
	for _, f := range t.Attachments {
		atts = append(atts, entity.Attachment{Filename: f.Filename, MimeType: storage.SafeContentType(f.MimeType), Data: base64.StdEncoding.EncodeToString(f.Data)})
	}
	return entity.CreateTaskRequest{
		UserID: monoflake.ID(t.UserID).String(),
		Task: entity.Task{
			WorkspaceID:      t.WorkspaceID,
			CreatedBy:        createdBy,
			Assignee:         cmp.Or(t.Assignee, "agent"),
			Title:            t.Title,
			Body:             t.Body,
			Status:           "notstarted",
			AllowAllCommands: t.AllowAllCommands,
			ClearContext:     t.ClearContext,
			ChosenAgent:      t.ChosenAgent,
			ChosenModel:      t.ChosenModel,
			ChosenEffort:     t.ChosenEffort,
			Attachments:      atts,
		},
		BySupervisor: t.BySupervisor,
	}
}

// FromAccountIDResetModelToAddOnAccountIDReset is a recorded account id reset
// as an add-on reads it.
func FromAccountIDResetModelToAddOnAccountIDReset(r model.AccountIDReset) addon.AccountIDReset {
	return addon.AccountIDReset{OldID: r.OldID, NewID: r.NewID, At: r.ResetAt}
}
