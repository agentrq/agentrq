// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

func TestOngoingTaskRefusalIsWorded(t *testing.T) {
	id, ws := monoflake.ID(11).String(), monoflake.ID(1).String()
	for _, tc := range []struct {
		title           string
		more            int64
		message, toTool string
	}{
		{"Fix the login", 0, "«Fix the login» is still ongoing in this workspace. Finish it first.",
			"another task is already ongoing in this workspace: «Fix the login» (taskId " + id + ", workspaceId " + ws + ")"},
		{"Fix the login", 2, "«Fix the login» and 2 more are still ongoing in this workspace. Finish them first.",
			"another task is already ongoing in this workspace: «Fix the login» (taskId " + id + ", workspaceId " + ws + ") and 2 more"},
		{"", 1, "An untitled task and 1 more are still ongoing in this workspace. Finish them first.",
			"another task is already ongoing in this workspace: An untitled task (taskId " + id + ", workspaceId " + ws + ") and 1 more"},
	} {
		e := &entity.OngoingTaskError{WorkspaceID: 1, TaskID: 11, Title: tc.title, More: tc.more}
		body, code := FromErrorToHTTPResponse(fmt.Errorf("task 10: %w", e))
		var got struct {
			Error struct {
				Message     string
				Code        int
				OngoingTask map[string]any
			}
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if code != http.StatusConflict || got.Error.Code != code || got.Error.Message != tc.message {
			t.Errorf("%q: %d %s", tc.title, code, body)
		}
		want := map[string]any{"id": id, "workspaceId": ws, "title": tc.title, "more": float64(tc.more)}
		if fmt.Sprint(got.Error.OngoingTask) != fmt.Sprint(want) {
			t.Errorf("%q: ongoingTask = %v, want %v", tc.title, got.Error.OngoingTask, want)
		}
		if text := FromOngoingTaskErrorToToolText(e); text != tc.toTool {
			t.Errorf("%q: tool text = %q, want %q", tc.title, text, tc.toTool)
		}
	}
	// Any other refusal carries no task.
	if body, _ := FromErrorToHTTPResponse(entity.ErrAnotherTaskOngoing); strings.Contains(string(body), "ongoingTask") {
		t.Errorf("body = %s", body)
	}
}
