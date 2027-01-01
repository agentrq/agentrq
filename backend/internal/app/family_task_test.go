// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The agents of a parent and its forks read each other's tasks by ID, change
// none of them, and read no other workspace's.
func TestAForkFamilysAgentsReadEachOthersTasksAndChangeNone(t *testing.T) {
	const forkID, siblingID int64 = 4_200_020, 4_200_021
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	for _, w := range []model.Workspace{
		{ID: forkID, UserID: pinUserID, Name: "Pins-fork001", ForkOfID: pinWorkspaceID},
		{ID: siblingID, UserID: pinUserID, Name: "Pins-fork002", ForkOfID: pinWorkspaceID},
	} {
		if _, err := env.repo.CreateWorkspace(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	other := monoflake.ID(env.otherWorkspaceTask(t)).String()
	fork := connectPinAgent(t, env.app, pinUserID, forkID, "claude-code")

	for name, tc := range map[string]struct {
		agent     *pinAgent
		in        int64
		workspace string
	}{
		"a fork reads its parent's":   {fork, pinWorkspaceID, "Pins"},
		"a fork reads another fork's": {fork, siblingID, "Pins-fork002"},
		"a parent reads its fork's":   {env.agent, forkID, "Pins-fork001"},
	} {
		t.Run(name, func(t *testing.T) {
			task := model.Task{ID: tc.in + 100, WorkspaceID: tc.in, UserID: pinUserID, CreatedBy: "human", Assignee: "human", Status: "notstarted", Title: "T", Body: "The body in " + tc.workspace}
			if _, err := env.repo.CreateTask(ctx, task); err != nil {
				t.Fatal(err)
			}
			id := monoflake.ID(task.ID).String()

			text, refused := tc.agent.tool("task", "get", map[string]any{"taskId": id, "includeConversation": true})
			if refused || !strings.Contains(text, "read only") || !strings.Contains(text, `"`+tc.workspace+`"`) || !strings.Contains(text, task.Body) {
				t.Errorf("get answered %q (refused: %v)", text, refused)
			}
			for action, payload := range map[string]map[string]any{
				"updateStatus": {"taskId": id, "status": "ongoing"},
				"updateBody":   {"taskId": id, "body": "Changed"},
				"reply":        {"taskId": id, "text": "Hello"},
			} {
				if text, refused := tc.agent.tool("task", action, payload); !refused {
					t.Errorf("%s was not refused: %q", action, text)
				}
			}
			if now, err := env.repo.GetTask(ctx, tc.in, task.ID, pinUserID); err != nil || now.Status != "notstarted" || now.Body != task.Body || len(now.Messages) != 0 {
				t.Errorf("the task is now %+v, %v", now, err)
			}
			if text, refused := tc.agent.tool("task", "get", map[string]any{"taskId": other}); !refused || !strings.Contains(text, "not found") {
				t.Errorf("a task of another workspace answered %q (refused: %v)", text, refused)
			}
		})
	}
}
