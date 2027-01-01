// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
)

// familyServer is a fork's server whose own tasks do not hold task 7, which
// is t, of its parent.
func familyServer(t *testing.T, task entity.Task) *WorkspaceServer {
	t.Helper()
	ps := pushServer(t)
	ps.workspaceID, ps.contentWorkspaceID = forkID, forkParentID
	ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
	ps.SetFamilyTask(func(_ context.Context, id int64) (entity.Task, string, error) {
		if id != task.ID {
			return entity.Task{}, "", entity.ErrNotFound
		}
		return task, "api", nil
	})
	return ps
}

// A fork's agent reads its parent's task, told that it is not its own, and
// the messages waiting for the parent's agent still wait.
func TestGetReadsATaskOfTheForkFamilyWithoutTakingIt(t *testing.T) {
	task := followedUpTask()
	task.WorkspaceID = forkParentID
	for i := range task.Messages {
		task.Messages[i].TaskID, task.Messages[i].WaitsForAgent = task.ID, true
	}
	ps := familyServer(t, task)
	rows := &waitingRows{messages: append([]entity.Message(nil), task.Messages...)}
	ps.SetWaitingMessages(rows)
	ps.SetWorkspaceNotes(func(context.Context) string { return "the fork's note" }, nil)

	id := monoflake.ID(task.ID).String()
	want := "Task details (read only: it is a task of workspace \"api\", not yours to work on, change or reply to):\nID: " + id + "\nStatus: notstarted" + wantFollowUps + "\nDetails: Do it."
	res, _, _ := ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: id})
	if got := resultText(t, res); res.IsError || got != want {
		t.Errorf("get = %q, want %q", got, want)
	}

	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: id, IncludeConversation: true, Limit: 2})
	if got := resultText(t, res); !strings.HasPrefix(got, want+"\n\nConversation:\n") || !strings.Contains(got, "Also cover the error path.") || !strings.Contains(got, `"total":4`) {
		t.Errorf("get with the conversation = %q", got)
	}
	if got := rows.waiting(); len(got) != len(task.Messages) {
		t.Errorf("only %v still wait, want all %d", got, len(task.Messages))
	}
	if reads := ps.hands().reads; len(reads) != 0 {
		t.Errorf("noted as read: %+v", reads)
	}
}

// A task moved into this workspace between the two reads is its own.
func TestGetTakesATaskMovedInMeanwhileAsItsOwn(t *testing.T) {
	ps := familyServer(t, entity.Task{ID: 7, WorkspaceID: forkID, Status: "ongoing", Body: "Do it."})
	res, _, _ := ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: monoflake.ID(7).String()})
	if got := resultText(t, res); !strings.HasPrefix(got, "Task details:\n") {
		t.Errorf("get = %q, want its own task", got)
	}
}

func TestGetAttachmentReadsOneOfTheForkFamily(t *testing.T) {
	store, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.SaveRawAttachment(store, forkParentID, 7, "att1", []byte("the log"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	ps := familyServer(t, entity.Task{ID: 7, WorkspaceID: forkParentID, Attachments: []entity.Attachment{{ID: "att1", Filename: "log.txt", MimeType: "text/plain"}}})
	ps.storage = store

	res, _, _ := ps.handleGetAttachment(context.Background(), nil, GetAttachmentParams{TaskID: monoflake.ID(7).String(), AttachmentID: "att1", Format: AttachmentFormatText})
	var got AttachmentView
	if res.IsError || json.Unmarshal([]byte(resultText(t, res)), &got) != nil || got.TextContent != "the log" {
		t.Fatalf("getAttachment: %s", resultText(t, res))
	}
}

// Only a task that is not here is looked for elsewhere, and one that is
// nowhere in the family stays not found.
func TestTheForkFamilyIsReadOnlyWhenTheTaskIsNotHere(t *testing.T) {
	get := func(ps *WorkspaceServer, id int64) string {
		res, _, _ := ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: monoflake.ID(id).String()})
		if !res.IsError {
			t.Fatalf("got %s, want an error", resultText(t, res))
		}
		return resultText(t, res)
	}
	ps := familyServer(t, entity.Task{ID: 7})
	if got := get(ps, 8); !strings.Contains(got, "not found") {
		t.Errorf("a task of nobody's: %q", got)
	}
	ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, errors.New("database down") }
	if got := get(ps, 7); strings.Contains(got, "not found") {
		t.Errorf("a failed read was looked for elsewhere: %q", got)
	}
	ps = familyServer(t, entity.Task{ID: 7})
	ps.SetFamilyTask(nil)
	if got := get(ps, 7); !strings.Contains(got, "not found") {
		t.Errorf("with no family to read: %q", got)
	}
}
