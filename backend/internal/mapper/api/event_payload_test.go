// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mm "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// The live events a page receives, byte for byte: task.created, task.updated
// and reply.received carry a task, taskPlan.updated a plan, toolCall.updated a
// call. A page holds what it was sent, so a payload that changes shape (a
// field gone, null for absent, a re-encoded metadata) changes what it shows.
//
// Each case is built from the rows as they are stored; the event helpers below
// are the only thing that may change, never the expected bytes.

var payloadAt = time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)

func fullTaskRow() model.Task {
	return model.Task{
		ID: 101, CreatedAt: payloadAt, UpdatedAt: payloadAt.Add(time.Minute), UserID: 482467435371298817, WorkspaceID: 10,
		CreatedBy: "human", Assignee: "agent", Status: "ongoing", Title: "Tidy the shop", Body: "Every shelf", Response: "done",
		ReplyText: "ok", Attachments: []byte(`[{"id":"a1","filename":"plan.md","mimeType":"text/markdown","data":"","url":"https://files.test/a1"}]`),
		Messages: []model.Message{
			{ID: 201, CreatedAt: payloadAt, TaskID: 101, UserID: 482467435371298817, Sender: "agent", Text: "Which shelf?",
				Attachments:   []byte(`[{"id":"a2","filename":"shelf.png","mimeType":"image/png","data":"aGk="}]`),
				Metadata:      []byte(`{"zeta":1,"alpha":{"big":9007199254740993,"ratio":1.50,"list":[3,1,2]},"type":"elicitation_request","status":"pending"}`),
				ByWorkspaceID: 10, AgentID: 7, AgentModelID: 8, AgentEffortID: 9},
			{ID: 202, CreatedAt: payloadAt, TaskID: 101, UserID: 482467435371298817, Sender: "human", Text: "The top one"},
		},
		ToolCalls: []model.ToolCall{
			{ID: 301, CreatedAt: payloadAt, TaskID: 101, WorkspaceID: 10, ToolName: "Bash", Description: "List", InputPreview: "ls", Status: "completed"},
			{ID: 302, CreatedAt: payloadAt, TaskID: 101, WorkspaceID: 10, ToolName: "Edit", Status: "failed", Output: "no such file"},
		},
		ToolCallCount: 250, CronSchedule: "0 9 * * *", ParentID: 99, SortOrder: 1.5, AllowAllCommands: true, ClearContext: true,
		TriggerID: 44, EventID: 45, CreatedByWorkspaceID: 11, WorkflowID: 46, WorkflowDepth: 2, CompletionTriggerType: 3,
		AgentNoteID: 47, AgentID: 7, AgentModelID: 8, AgentEffortID: 9,
	}
}

// A task as every task event carries it, before the messages are named.
func TestTaskEventPayload(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  model.Task
		want string
	}{
		{"everything set", fullTaskRow(), `{"id":"0000000001d","createdAt":"2026-12-05T06:00:00Z","updatedAt":"2026-12-05T06:01:00Z","workspaceId":"0000000000A","createdBy":"human","assignee":"agent","status":"ongoing","title":"Tidy the shop","body":"Every shelf","response":"done","replyText":"ok","attachments":[{"id":"a1","filename":"plan.md","mimeType":"text/markdown","data":"","url":"https://files.test/a1"}],"messages":[{"id":"0000000003F","createdAt":"2026-12-05T06:00:00Z","taskId":"0000000001d","userId":"0Zdhll2UkRl","sender":"agent","text":"Which shelf?","attachments":[{"id":"a2","filename":"shelf.png","mimeType":"image/png","data":"aGk="}],"metadata":{"zeta":1,"alpha":{"big":9007199254740993,"ratio":1.50,"list":[3,1,2]},"type":"elicitation_request","status":"pending"}},{"id":"0000000003G","createdAt":"2026-12-05T06:00:00Z","taskId":"0000000001d","userId":"0Zdhll2UkRl","sender":"human","text":"The top one","metadata":null}],"toolCalls":[{"id":"0000000004r","createdAt":"2026-12-05T06:00:00Z","taskId":"0000000001d","toolName":"Bash","description":"List","inputPreview":"ls","status":"completed"},{"id":"0000000004s","createdAt":"2026-12-05T06:00:00Z","taskId":"0000000001d","toolName":"Edit","status":"failed","output":"no such file"}],"toolCallCount":250,"cronSchedule":"0 9 * * *","parentId":"0000000001b","sortOrder":1.5,"allowAllCommands":true,"clearContext":true,"eventId":"0000000000j","workflowId":"0000000000k","completionTriggerType":3,"createdByWorkspaceId":"0000000000B"}`},
		{"nothing set", model.Task{ID: 102}, `{"id":"0000000001e","createdAt":"0001-01-01T00:00:00Z","updatedAt":"0001-01-01T00:00:00Z","workspaceId":"","createdBy":"","assignee":"","status":"","title":"","body":"","sortOrder":0,"allowAllCommands":false,"clearContext":false}`},
		{"unreadable attachments", model.Task{ID: 103, WorkspaceID: 10, Attachments: []byte(`{`), Messages: []model.Message{{ID: 204, TaskID: 103, Attachments: []byte(`{`), Metadata: []byte(`{"a":1}`)}}},
			`{"id":"0000000001f","createdAt":"0001-01-01T00:00:00Z","updatedAt":"0001-01-01T00:00:00Z","workspaceId":"0000000000A","createdBy":"","assignee":"","status":"","title":"","body":"","messages":[{"id":"0000000003I","createdAt":"0001-01-01T00:00:00Z","taskId":"0000000001f","userId":"00000000000","sender":"","text":"","metadata":{"a":1}}],"sortOrder":0,"allowAllCommands":false,"clearContext":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) { expectPayload(t, taskEventView(tc.row), tc.want) })
	}
}

// taskPlan.updated, for a plan and for its withdrawal.
func TestTaskPlanEventPayload(t *testing.T) {
	expectPayload(t, planEventView(10, 101, &model.TaskPlan{ID: 101, Content: "- [ ] Read", Version: 3, CreatedAt: payloadAt, UpdatedAt: payloadAt.Add(time.Minute)}),
		`{"workspaceId":"0000000000A","taskId":"0000000001d","plan":{"id":"0000000001d","content":"- [ ] Read","version":3,"createdAt":"2026-12-05T06:00:00Z","updatedAt":"2026-12-05T06:01:00Z"}}`)
	expectPayload(t, planEventView(10, 101, nil), `{"workspaceId":"0000000000A","taskId":"0000000001d","plan":null}`)
}

// toolCall.updated.
func TestToolCallEventPayload(t *testing.T) {
	expectPayload(t, toolCallEventView(10, fullTaskRow().ToolCalls[1]),
		`{"workspaceId":"0000000000A","toolCall":{"id":"0000000004s","createdAt":"2026-12-05T06:00:00Z","taskId":"0000000001d","toolName":"Edit","status":"failed","output":"no such file"}}`)
}

func expectPayload(t *testing.T, v any, want string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Errorf("payload\n got %s\nwant %s", b, want)
	}
}

// The events as the server builds them from stored rows.
func taskEventView(m model.Task) any {
	return FromTaskEntityToEventView(mm.FromTaskModelToTaskEntity(m))
}

func planEventView(ws, task int64, p *model.TaskPlan) any {
	return FromTaskPlanEntityToUpdatedView(ws, task, mm.FromTaskPlanModelToTaskPlanEntity(p))
}

func toolCallEventView(ws int64, tc model.ToolCall) any {
	return FromToolCallEntityToUpdatedView(ws, mm.FromToolCallModelToToolCallEntity(tc))
}
