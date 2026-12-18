// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestReply(t *testing.T) {
	// The reply is put down to the agent's workspace: what it writes carries it.
	call := context.Background()
	ctx := entity.WithAgentWorkspace(call, memParent)
	chatID := monoflake.ID(101).String()
	row := func(status string) model.Task {
		return model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: status}
	}

	t.Run("the first reply starts the task, naming only its status", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row("notstarted"), nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().UpdateTask(ctx, gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			if m.Status != "ongoing" {
				t.Errorf("status = %q, want ongoing", m.Status)
			}
			return m, nil
		})
		e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, msg model.Message) error {
			if msg.ID != 8 || msg.Sender != "agent" || msg.Text != "done" || string(msg.Metadata) != `{"k":"v"}` {
				t.Errorf("message = %+v", msg)
			}
			var atts []entity.Attachment
			if err := json.Unmarshal(msg.Attachments, &atts); err != nil || len(atts) != 1 || atts[0].ID != "0a" || atts[0].URL != "https://files/a.txt" {
				t.Errorf("attachments = %s, %v; want the one the server saved, as it was saved", msg.Attachments, err)
			}
			return nil
		})
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row("ongoing"), nil)

		id, err := e.c.Reply(call, chatID, "done", []entity.Attachment{{ID: "0a", Filename: "a.txt", MimeType: "text/plain", URL: "https://files/a.txt"}}, map[string]string{"k": "v"})
		if err != nil || id != 8 {
			t.Fatalf("reply = %d, %v", id, err)
		}
		if want := []entity.Action{entity.ActionMessageCreate}; !equalActions(e.actions(), want) {
			t.Errorf("published %v, want %v", e.actions(), want)
		}
		select {
		case <-e.stream:
		default:
			t.Error("the task was not put on the stream")
		}
	})

	// A delivery stopped before its turn began still ends with the footer; the
	// task was never started, and must stay where the poller sends it again.
	t.Run("a usage footer does not start the task", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row("notstarted"), nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row("notstarted"), nil)

		if _, err := e.c.Reply(call, chatID, "", nil, map[string]any{"type": "agent_usage"}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a task assigned to the human is not started", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		task := row("notstarted")
		task.Assignee = "human"
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(task, nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(task, nil)

		if _, err := e.c.Reply(call, chatID, "a note for you", nil, nil); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a started task keeps its status", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row("ongoing"), nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, msg model.Message) error {
			if msg.Metadata != nil {
				t.Errorf("metadata = %s, want none for a value JSON cannot hold", msg.Metadata)
			}
			return nil
		})
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(model.Task{}, errRepo)

		if _, err := e.c.Reply(call, chatID, "still going", nil, make(chan int)); err != nil {
			t.Fatal(err)
		}
		select {
		case line := <-e.stream:
			t.Errorf("unexpected event without a task to send: %s", line)
		default:
		}
	})

	t.Run("refusals and storage failures", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		if _, err := e.c.Reply(call, "", "x", nil, nil); err == nil {
			t.Error("an empty chat id was taken")
		}

		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(model.Task{ID: 101, WorkspaceID: memFork, UserID: memUser}, nil)
		if _, err := e.c.Reply(call, chatID, "x", nil, nil); err == nil {
			t.Error("a task in another workspace took a reply")
		}

		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row("ongoing"), nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).Return(errRepo)
		if _, err := e.c.Reply(call, chatID, "x", nil, nil); err != errRepo {
			t.Errorf("err = %v, want %v", err, errRepo)
		}
		if len(*e.events) != 0 {
			t.Errorf("published %v, want nothing", e.actions())
		}
	})
}

// An edit changes the message and reloads the task's page; nothing is
// published, so nobody is notified.
func TestEditMessage(t *testing.T) {
	ctx := context.Background()
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing"}
	var edited entity.Message
	edit := func(m entity.Message) (string, []byte, error) {
		edited = m
		return "edited", nil, nil
	}

	t.Run("an edit reloads the task without a notification", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().EditMessage(ctx, int64(101), int64(555), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, f func(model.Message) (string, []byte, error)) error {
			stored := model.Message{ID: 555, TaskID: 101, Text: "card", Metadata: datatypes.JSON(`{"z": 1, "a": 2}`)}
			if text, _, _ := f(stored); text != "edited" {
				t.Errorf("the repository got another edit: %q", text)
			}
			if edited.ID != 555 || edited.TaskID != 101 || edited.Text != "card" || string(edited.MetadataJSON) != `{"z": 1, "a": 2}` {
				t.Errorf("the edit was handed %+v, want the stored row with its metadata as stored", edited)
			}
			return nil
		})
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := e.c.EditMessage(ctx, 101, 555, edit); err != nil {
			t.Fatal(err)
		}
		if len(*e.events) != 0 {
			t.Errorf("published %v, want nothing", e.actions())
		}
		select {
		case <-e.stream:
		default:
			t.Error("the task was not put on the stream")
		}
	})

	t.Run("refusals and storage failures", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(model.Task{ID: 101, WorkspaceID: memFork, UserID: memUser}, nil)
		if err := e.c.EditMessage(ctx, 101, 555, edit); err == nil {
			t.Error("a task in another workspace was edited")
		}

		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().EditMessage(ctx, int64(101), int64(555), gomock.Any()).Return(errRepo)
		if err := e.c.EditMessage(ctx, 101, 555, edit); err != errRepo {
			t.Errorf("err = %v, want %v", err, errRepo)
		}

		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().EditMessage(ctx, int64(101), int64(555), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(model.Task{}, errRepo)
		if err := e.c.EditMessage(ctx, 101, 555, edit); err != nil {
			t.Errorf("err = %v; the edit was made, only the reload failed", err)
		}
		select {
		case line := <-e.stream:
			t.Errorf("unexpected event: %s", line)
		default:
		}
	})
}

// A metadata update merges into what the message held, key by key, sends the
// page the task, and is announced for Slack and telemetry.
func TestUpdateMessageMetadata(t *testing.T) {
	ctx := context.Background()
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Title: "Ask"}
	update := entity.CRUDEvent{Action: entity.ActionMessageUpdate, WorkspaceID: memParent, UserID: memUser,
		ResourceType: entity.ResourceMessage, ResourceID: 555, Actor: entity.ActorHuman, Origin: entity.OriginAPI}
	streamed := func(t *testing.T, e env) string {
		t.Helper()
		select {
		case line := <-e.stream:
			return string(line)
		default:
			t.Fatal("the task was not put on the stream")
			return ""
		}
	}

	t.Run("merged into what the message held", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555, Metadata: datatypes.JSON(`{"type": "permission_request", "status": "pending", "toolName": "Bash"}`)}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), []byte(`{"decidedBy":"rule","status":"allow","toolName":"Bash","type":"permission_request"}`)).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := e.c.UpdateMessageMetadata(ctx, 101, 555, map[string]string{"status": "allow", "decidedBy": "rule"}); err != nil {
			t.Fatal(err)
		}
		if line := streamed(t, e); !strings.Contains(line, `"type":"task.updated"`) || !strings.Contains(line, `"title":"Ask"`) {
			t.Errorf("streamed %s, want the task", line)
		}
		if len(*e.events) != 1 || (*e.events)[0] != update {
			t.Errorf("published %+v, want %+v", *e.events, update)
		}
	})

	// A message that cannot be read, or holds none, starts from nothing; the
	// page is sent the task even when it cannot be read again.
	t.Run("from nothing, and the task not read again", func(t *testing.T) {
		for _, read := range []func(*env){
			func(e *env) { e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{}, errRepo) },
			func(e *env) { e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555}, nil) },
		} {
			e := newEnv(t, model.Workspace{})
			read(&e)
			e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), []byte(`{"sessionEnded":true}`)).Return(nil)
			e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(model.Task{}, errRepo)
			if err := e.c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"sessionEnded": true}); err != nil {
				t.Fatal(err)
			}
			if line := streamed(t, e); !strings.Contains(line, `"type":"task.updated"`) {
				t.Errorf("streamed %s, want a task", line)
			}
			if len(*e.events) != 1 || (*e.events)[0] != update {
				t.Errorf("published %+v, want %+v", *e.events, update)
			}
		}
	})

	t.Run("not saved: nothing sent", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{}, errRepo)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), gomock.Any()).Return(errRepo)
		if err := e.c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"status": "cancelled"}); err != errRepo {
			t.Errorf("err = %v, want %v", err, errRepo)
		}
		assertNothingStreamed(t, e.stream)
		if len(*e.events) != 0 {
			t.Errorf("published %+v, want nothing", *e.events)
		}
	})
}

// The page is sent a reply's task with each reply named for what wrote it.
func TestReplyNamesTheRepliesThePageIsSent(t *testing.T) {
	e := newEnv(t, model.Workspace{})
	e.c.Writers = fakeWriters{named: map[int64]entity.TaskAgent{8: {Name: "claude-code"}}}
	ctx := entity.WithAgentWorkspace(context.Background(), memParent)
	e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing"}, nil)
	e.ids.EXPECT().NextID().Return(int64(8))
	e.repo.EXPECT().CreateMessage(ctx, gomock.Any()).Return(nil)
	e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(model.Task{ID: 101, Messages: []model.Message{{ID: 8, Sender: "agent", Text: "done"}}}, nil)
	if _, err := e.c.Reply(context.Background(), monoflake.ID(101).String(), "done", nil, nil); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Payload struct {
			Messages []struct {
				Agent string `json:"agent"`
			} `json:"messages"`
		} `json:"payload"`
	}
	line := <-e.stream
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil || len(got.Payload.Messages) != 1 || got.Payload.Messages[0].Agent != "claude-code" {
		t.Errorf("streamed %s (%v), want the reply named", line, err)
	}
}
