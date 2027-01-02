// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// A workspace added or removed anywhere — the supervisor's forkWorkspace among
// them — reaches its owner's open web app, and only its owner's.
func TestPublishWorkspaceListChange(t *testing.T) {
	const owner, other, workspace = int64(7), int64(8), int64(42)
	cases := []struct {
		name      string
		ev        entity.CRUDEvent
		handled   bool
		published bool
	}{
		{"create", entity.CRUDEvent{Action: entity.ActionWorkspaceCreate, ResourceType: entity.ResourceWorkspace}, true, true},
		{"delete", entity.CRUDEvent{Action: entity.ActionWorkspaceDelete, ResourceType: entity.ResourceWorkspace}, true, true},
		{"fork merge", entity.CRUDEvent{Action: entity.ActionWorkspaceForkMerge, ResourceType: entity.ResourceWorkspace}, true, true},
		{"move to another account", entity.CRUDEvent{Action: entity.ActionWorkspaceMove, ResourceType: entity.ResourceWorkspace}, true, true},
		{"id reset", entity.CRUDEvent{Action: entity.ActionWorkspaceResetID, ResourceType: entity.ResourceWorkspace}, true, true},
		// The fork's create is what announces it; a second event would read the list twice.
		{"fork create", entity.CRUDEvent{Action: entity.ActionWorkspaceForkCreate, ResourceType: entity.ResourceWorkspace}, true, false},
		{"update", entity.CRUDEvent{Action: entity.ActionWorkspaceUpdate, ResourceType: entity.ResourceWorkspace}, true, true},
		{"site share", entity.CRUDEvent{Action: entity.ActionSiteShare, ResourceType: entity.ResourceWorkspace}, true, false},
		{"task", entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := eventbus.New()
			mine := bus.Subscribe(0, monoflake.ID(owner).String(), monoflake.ID(owner).String())
			theirs := bus.Subscribe(0, monoflake.ID(other).String(), monoflake.ID(other).String())
			tc.ev.UserID, tc.ev.WorkspaceID, tc.ev.ResourceID = owner, workspace, workspace

			if got := publishWorkspaceListChange(bus, tc.ev); got != tc.handled {
				t.Fatalf("handled = %v, want %v", got, tc.handled)
			}
			select {
			case line := <-theirs:
				t.Fatalf("another account was told: %s", line)
			default:
			}
			select {
			case line := <-mine:
				if !tc.published {
					t.Fatalf("unexpected event: %s", line)
				}
				var got struct {
					Type    string            `json:"type"`
					Payload map[string]string `json:"payload"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
					t.Fatal(err)
				}
				if got.Type != "workspaces.changed" || got.Payload["workspaceId"] != monoflake.ID(workspace).String() {
					t.Fatalf("event = %+v", got)
				}
			default:
				if tc.published {
					t.Fatal("the owner was not told")
				}
			}
		})
	}
}

// A deleted task's event names the task alone, its row being gone, in the
// workspace the event names; an event of no task's is none.
func TestTaskEventOfADelete(t *testing.T) {
	const workspace, task = int64(42), int64(9)
	evt, ws, err := TaskEvent(context.Background(), nil, nil, entity.CRUDEvent{Action: entity.ActionTaskDelete, ResourceType: entity.ResourceTask, WorkspaceID: workspace, ResourceID: task})
	b, _ := json.Marshal(evt)
	if err != nil || ws != workspace || string(b) != `{"type":"task.deleted","payload":{"id":"`+monoflake.ID(task).String()+`","workspaceId":"`+monoflake.ID(workspace).String()+`"}}` {
		t.Fatalf("delete: %s in %d, %v", b, ws, err)
	}
	for _, ev := range []entity.CRUDEvent{
		{Action: entity.ActionTaskDelete, ResourceType: entity.ResourceWorkspace, WorkspaceID: workspace},
		{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceMessage, WorkspaceID: workspace},
	} {
		if evt, _, err := TaskEvent(context.Background(), nil, nil, ev); err != nil || evt.Type != "" {
			t.Errorf("%v of a %v: %+v, %v", ev.Action, ev.ResourceType, evt, err)
		}
	}
}

// Every CRUD event the web app reacts to reaches the owner's stream as the
// event it listens for, and nothing reaches it for what it cannot show.
func TestForwardCRUDEvent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const task, message = int64(101), int64(201)
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "parent"},
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing"},
		&model.Message{ID: message, TaskID: task, UserID: memUser, Sender: "agent", Text: "done"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})

	ev := func(r entity.ResourceType, a entity.Action, id int64) entity.CRUDEvent {
		return entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: r, Action: a, ResourceID: id}
	}
	for _, tc := range []struct {
		name string
		ev   entity.CRUDEvent
		want string // the event type, or "" for none
	}{
		{"workspace created", ev(entity.ResourceWorkspace, entity.ActionWorkspaceCreate, memParent), "workspaces.changed"},
		{"task created", ev(entity.ResourceTask, entity.ActionTaskCreate, task), "task.created"},
		{"task completed", ev(entity.ResourceTask, entity.ActionTaskComplete, task), "status.updated"},
		{"task updated", ev(entity.ResourceTask, entity.ActionTaskUpdate, task), "task.updated"},
		{"task deleted", ev(entity.ResourceTask, entity.ActionTaskDelete, task), "task.deleted"},
		{"reply", ev(entity.ResourceMessage, entity.ActionMessageCreate, message), "reply.received"},
		{"reply that is gone", ev(entity.ResourceMessage, entity.ActionMessageCreate, 999), ""},
		{"task that is gone", ev(entity.ResourceTask, entity.ActionTaskUpdate, 999), ""},
		{"workspace that is gone", entity.CRUDEvent{WorkspaceID: 999, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: task}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := eventbus.New()
			ch := bus.Subscribe(0, monoflake.ID(memUser).String(), monoflake.ID(memUser).String())

			ForwardCRUDEvent(context.Background(), repo, nil, bus, tc.ev)

			select {
			case line := <-ch:
				var got struct {
					Type string `json:"type"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
					t.Fatal(err)
				}
				if got.Type != tc.want {
					t.Fatalf("event = %q, want %q", got.Type, tc.want)
				}
			default:
				if tc.want != "" {
					t.Fatalf("no event, want %q", tc.want)
				}
			}
		})
	}
}

// Two messages stored at the same moment: both events carry the whole task, so
// each says which of them it is about. A change that is no message names none.
func TestForwardCRUDEvent_NamesItsMessage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const task, read, bash = int64(401), int64(501), int64(502)
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "parent"},
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing"},
		&model.Message{ID: read, TaskID: task, UserID: memUser, Sender: "agent", Text: "Read"},
		&model.Message{ID: bash, TaskID: task, UserID: memUser, Sender: "agent", Text: "Bash"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	for _, tc := range []struct {
		ev   entity.CRUDEvent
		want string
	}{
		{entity.CRUDEvent{ResourceType: entity.ResourceMessage, Action: entity.ActionMessageCreate, ResourceID: read}, monoflake.ID(read).String()},
		{entity.CRUDEvent{ResourceType: entity.ResourceMessage, Action: entity.ActionMessageCreate, ResourceID: bash}, monoflake.ID(bash).String()},
		{entity.CRUDEvent{ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: task}, ""},
	} {
		evt, _, err := TaskEvent(context.Background(), repo, nil, tc.ev)
		if err != nil || evt.MessageID != tc.want {
			t.Errorf("%s names message %q, %v; want %q", evt.Type, evt.MessageID, err, tc.want)
		}
	}
}

// stubLastAgents answers LastTaskAgents and MessageWriters from fixed maps,
// or with err.
type stubLastAgents struct {
	names   map[int64]entity.TaskAgent
	writers map[int64]entity.TaskAgent
	err     error
}

func (s stubLastAgents) LastTaskAgents(_ context.Context, _ []int64) (map[int64]entity.TaskAgent, error) {
	return s.names, s.err
}

func (s stubLastAgents) MessageWriters(_ context.Context, _ []model.Message) (map[int64]entity.TaskAgent, error) {
	return s.writers, s.err
}

// A reply's event names the agent, model and reasoning level behind each of
// the task's replies; a message with none, or a failed lookup, names nobody.
func TestForwardCRUDEvent_NamesEachReply(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const task, asked, answered = int64(201), int64(301), int64(302)
	now := time.Now()
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "parent"},
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing"},
		&model.Message{ID: asked, TaskID: task, UserID: memUser, Sender: "human", Text: "go", CreatedAt: now},
		&model.Message{ID: answered, TaskID: task, UserID: memUser, Sender: "agent", Text: "done", CreatedAt: now.Add(time.Second), AgentID: 7},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	codex := entity.TaskAgent{Name: "codex-acp", Model: "GPT-5", Effort: "High"}

	for _, tc := range []struct {
		name   string
		agents LastTaskAgents
		want   entity.TaskAgent
	}{
		{"named", stubLastAgents{writers: map[int64]entity.TaskAgent{answered: codex}}, codex},
		{"lookup failed", stubLastAgents{err: errors.New("database unavailable")}, entity.TaskAgent{}},
		{"no namer", nil, entity.TaskAgent{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := eventbus.New()
			ch := bus.Subscribe(0, monoflake.ID(memUser).String(), monoflake.ID(memUser).String())

			ForwardCRUDEvent(context.Background(), repo, tc.agents, bus, entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceMessage, Action: entity.ActionMessageCreate, ResourceID: answered})

			select {
			case line := <-ch:
				var got struct {
					Type    string `json:"type"`
					Payload struct {
						Messages []map[string]any `json:"messages"`
					} `json:"payload"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
					t.Fatal(err)
				}
				if got.Type != "reply.received" || len(got.Payload.Messages) != 2 {
					t.Fatalf("event = %s with %d messages, want reply.received with 2", got.Type, len(got.Payload.Messages))
				}
				for _, key := range []string{"agent", "agentModel", "agentEffort"} {
					if _, ok := got.Payload.Messages[0][key]; ok {
						t.Fatalf("the person's message carries %s", key)
					}
				}
				reply := got.Payload.Messages[1]
				for key, want := range map[string]string{"agent": tc.want.Name, "agentModel": tc.want.Model, "agentEffort": tc.want.Effort} {
					v, ok := reply[key]
					if want == "" && ok {
						t.Fatalf("%s = %v, want it left out so the page keeps its own", key, v)
					}
					if want != "" && v != want {
						t.Fatalf("%s = %v, want %q", key, v, want)
					}
				}
			default:
				t.Fatal("no event")
			}
		})
	}
}

// A task's event names the agent behind its latest change, so a card names
// the agent the moment one picks the task up; a failed lookup names nobody.
func TestForwardCRUDEvent_NamesTheAgent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const task = int64(101)
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser, Name: "parent"},
		&model.Task{ID: task, WorkspaceID: memParent, UserID: memUser, Title: "a task", Status: "ongoing"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(sqliteConn{db: db})
	claude := entity.TaskAgent{Name: "claude-code", Model: "Opus", Effort: "High"}

	for _, tc := range []struct {
		name   string
		agents LastTaskAgents
		want   entity.TaskAgent
	}{
		{"named", stubLastAgents{names: map[int64]entity.TaskAgent{task: claude}}, claude},
		{"no model or level", stubLastAgents{names: map[int64]entity.TaskAgent{task: {Name: "gemini-cli"}}}, entity.TaskAgent{Name: "gemini-cli"}},
		{"lookup failed", stubLastAgents{err: errors.New("database unavailable")}, entity.TaskAgent{}},
		{"no namer", nil, entity.TaskAgent{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := eventbus.New()
			ch := bus.Subscribe(0, monoflake.ID(memUser).String(), monoflake.ID(memUser).String())

			ForwardCRUDEvent(context.Background(), repo, tc.agents, bus, entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: task})

			select {
			case line := <-ch:
				var got struct {
					Payload map[string]any `json:"payload"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
					t.Fatal(err)
				}
				for key, want := range map[string]string{"agent": tc.want.Name, "agentModel": tc.want.Model, "agentEffort": tc.want.Effort} {
					v, ok := got.Payload[key]
					if want == "" && ok {
						t.Fatalf("%s = %v, want the field left out", key, v)
					}
					if want != "" && v != want {
						t.Fatalf("%s = %v, want %q", key, v, want)
					}
				}
			default:
				t.Fatal("no event")
			}
		})
	}
}
