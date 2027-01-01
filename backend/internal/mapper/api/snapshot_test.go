// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestSnapshotViews(t *testing.T) {
	task := entity.Task{
		ID: 1, WorkspaceID: 2, Title: "t",
		Messages:  []entity.Message{{ID: 3, Text: "hi"}},
		ToolCalls: []entity.ToolCall{{ID: 4, ToolName: "x"}},
	}
	tv := FromTaskEntityToSnapshotView(task)
	if tv.ID != b62(1) || tv.Title != "t" || len(tv.Messages) != 0 || len(tv.ToolCalls) != 0 {
		t.Errorf("task view = %+v", tv)
	}
	if len(task.Messages) != 1 || len(task.ToolCalls) != 1 {
		t.Error("the caller's task lost its conversation")
	}

	wv := FromWorkspaceEntityToSnapshotView(entity.Workspace{ID: 2, Name: "ws", Icon: "data:image/png;base64,AA=="})
	if wv.ID != b62(2) || wv.Name != "ws" || wv.Icon != "" || wv.MCPURL != "" {
		t.Errorf("workspace view = %+v", wv)
	}

	mv := FromMessageEntityToSnapshotView(entity.Message{ID: 3, TaskID: 1, Text: "hi", Sender: "human", ClientKey: "k", WaitsForAgent: true})
	if mv.ClientKey != "" || mv.WaitsForAgent || mv.ID != b62(3) || mv.TaskID != b62(1) || mv.Text != "hi" || mv.Sender != "human" {
		t.Errorf("message view = %+v", mv)
	}

	pv := FromPanoDocEntityToSnapshotView(entity.PanoDoc{ID: 7, Title: "doc", Markdown: "# body", CreatedByWorkspaceID: 2})
	if pv.ID != b62(7) || pv.Title != "doc" || pv.Markdown != "" {
		t.Errorf("pano view = %+v", pv)
	}
}
