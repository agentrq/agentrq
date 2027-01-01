// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// updateBody hands the task and its new body to the store, and puts the task
// as it now stands on the page's stream.
func TestTaskTool_UpdateBody(t *testing.T) {
	bus := eventbus.New()
	ps := &WorkspaceServer{workspaceID: 1, userID: "user", bus: bus}
	stream := bus.Subscribe(1, "user", "user")
	var gotID int64
	var gotBody string
	ps.SetTaskBodies(func(_ context.Context, taskID int64, body string) (entity.Task, error) {
		gotID, gotBody = taskID, body
		return entity.Task{ID: taskID, WorkspaceID: 1, Title: "Release", Body: body, Status: "notstarted"}, nil
	})

	res, _, err := ps.handleTask(context.Background(), nil, TaskParams{Action: "updateBody", Payload: map[string]any{"taskId": "0kGogHmaqvZ", "body": "Add the changelog."}})
	if err != nil {
		t.Fatal(err)
	}
	if text, isErr := taskResult(t, res); isErr || text != "task 0kGogHmaqvZ body updated" {
		t.Fatalf("answered %q (error %v)", text, isErr)
	}
	if gotID == 0 || gotBody != "Add the changelog." {
		t.Errorf("stored task %d with body %q", gotID, gotBody)
	}
	select {
	case msg := <-stream:
		if s := string(msg); !strings.Contains(s, `"task.updated"`) || !strings.Contains(s, `"body":"Add the changelog."`) {
			t.Errorf("streamed %s", s)
		}
	case <-time.After(time.Second):
		t.Fatal("the page was not told")
	}
}

// Every refusal says what is wrong, and none reaches the store.
func TestTaskTool_UpdateBodyRefusals(t *testing.T) {
	refused := errors.New("only a not started task's body can be changed; this one is ongoing")
	archived := time.Now()
	for _, tc := range []struct {
		name    string
		ps      *WorkspaceServer
		payload map[string]any
		want    string
	}{
		{"archived", &WorkspaceServer{archivedAt: &archived}, map[string]any{"taskId": "0kGogHmaqvZ", "body": "b"}, "workspace is archived and read-only"},
		{"no task", &WorkspaceServer{}, map[string]any{"taskId": "", "body": "b"}, "taskId and body are required"},
		{"no body", &WorkspaceServer{}, map[string]any{"taskId": "0kGogHmaqvZ", "body": ""}, "taskId and body are required"},
		{"bad id", &WorkspaceServer{}, map[string]any{"taskId": "!", "body": "b"}, "invalid taskId format"},
		{"no store", &WorkspaceServer{}, map[string]any{"taskId": "0kGogHmaqvZ", "body": "b"}, "this server cannot change a task's body"},
		{"started", &WorkspaceServer{updateBody: func(context.Context, int64, string) (entity.Task, error) { return entity.Task{}, refused }},
			map[string]any{"taskId": "0kGogHmaqvZ", "body": "b"}, "failed to update task body: " + refused.Error()},
		{"unknown field", &WorkspaceServer{}, map[string]any{"taskId": "0kGogHmaqvZ", "description": "b"}, `updateBody: bad payload: unknown field "description"; updateBody takes {taskId, body}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := tc.ps.handleTask(context.Background(), nil, TaskParams{Action: "updateBody", Payload: tc.payload})
			if err != nil {
				t.Fatal(err)
			}
			if text, isErr := taskResult(t, res); !isErr || !strings.HasPrefix(text, tc.want) {
				t.Errorf("answered %q (error %v), want an error starting %q", text, isErr, tc.want)
			}
		})
	}
}
