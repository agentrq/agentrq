// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// auditLines sends zlog to a buffer for the test and reads back its audit
// lines.
func auditLines(t *testing.T) func() []map[string]any {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	return func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}
}

func checkAuditLine(t *testing.T, got []map[string]any, want map[string]any) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("%d audit lines, want 1: %v", len(got), got)
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %v, want %v (line %v)", k, got[0][k], v, got[0])
		}
	}
}

// A task write names the client its entry point put in ctx, and the task by
// its ids; a ctx with no client is the server's, which names the account.
func TestATaskWriteIsAudited(t *testing.T) {
	lines := auditLines(t)
	client := audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceCoreMCP, UserID: "0caller", IP: "203.0.113.4"}
	auditTask(audit.ContextWithClient(context.Background(), client), audit.TaskBodyUpdate, testUserIDStr, 1, 10).Msg("task body changed")
	checkAuditLine(t, lines(), map[string]any{"action": "task.body_update", "actor": "agent", "request_source": "coremcp",
		"user_id": "0caller", "ip": "203.0.113.4", "workspace_id": monoflake.ID(1).String(), "task_id": monoflake.ID(10).String()})

	auditTask(context.Background(), audit.TaskDelete, testUserIDStr, 1, 10).Msg("task deleted")
	checkAuditLine(t, lines(), map[string]any{"action": "task.delete", "actor": "system", "request_source": "internal", "user_id": testUserIDStr})

	auditTask(context.Background(), audit.TaskDelete, "", 1, 10).Msg("task deleted")
	if l := lines(); len(l) != 1 || l[0]["user_id"] != nil {
		t.Errorf("a line with no account named one: %v", l)
	}
}

// Through the controller: a write that went through is audited once, with
// what it changed to where that is no one's text; a refused one is not.
func TestTaskWritesAreAuditedOnlyWhenTheyGoThrough(t *testing.T) {
	lines := auditLines(t)
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: testUserIDStr})

	e := newTestController(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, SortOrder: 1}, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "SortOrder").Return(model.Task{ID: 10, WorkspaceID: 1, SortOrder: 2.5}, nil)
	if _, err := e.controller.UpdateTaskOrder(ctx, entity.UpdateTaskOrderRequest{WorkspaceID: 1, TaskID: 10, SortOrder: 2.5, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
	checkAuditLine(t, lines(), map[string]any{"action": "task.order_update", "actor": "user", "request_source": "api",
		"user_id": testUserIDStr, "task_id": monoflake.ID(10).String()})

	e = newTestController(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).
		Return(model.Task{ID: 10, WorkspaceID: 1, Title: "Old", CreatedAt: time.Now().Add(-8 * 24 * time.Hour)}, nil)
	if _, err := e.controller.UpdateTaskTitle(ctx, entity.UpdateTaskTitleRequest{WorkspaceID: 1, TaskID: 10, Title: "Secret plan", UserID: testUserIDStr}); err == nil {
		t.Fatal("an old task was renamed")
	}
	if l := lines(); len(l) != 0 {
		t.Errorf("a refused rename was audited: %v", l)
	}
}

// A message changed by the person is audited by its id, never its metadata.
func TestAMessageWriteIsAudited(t *testing.T) {
	lines := auditLines(t)
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: testUserIDStr})

	e := newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, nil)
	e.repo.EXPECT().UpdateMessageMetadata(gomock.Any(), int64(10), int64(500), gomock.Any()).Return(nil)
	if err := e.controller.UpdateMessageMetadata(ctx, entity.UpdateMessageMetadataRequest{
		WorkspaceID: 1, TaskID: 10, MessageID: 500, Metadata: map[string]string{"answer": "private"}, UserID: testUserIDStr,
	}); err != nil {
		t.Fatal(err)
	}
	got := lines()
	checkAuditLine(t, got, map[string]any{"action": "message.metadata_update", "actor": "user", "workspace_id": monoflake.ID(1).String(),
		"task_id": monoflake.ID(10).String(), "message_id": monoflake.ID(500).String()})
	if b, _ := json.Marshal(got); bytes.Contains(b, []byte("private")) {
		t.Errorf("the metadata reached the log: %s", b)
	}
}
