// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestWaiting(t *testing.T) {
	ctx := context.Background()
	down := errors.New("down")
	rows := []model.Task{{ID: 1, WorkspaceID: memParent, Status: "ongoing"}, {ID: 2, WorkspaceID: memParent + 1}}
	both := []int64{memParent, memParent + 1}

	e := newEnv(t, model.Workspace{})
	w := e.c.Waiting()
	e.repo.EXPECT().ListTasksWaitedOn(ctx, both[:1]).Return(rows[:1], nil)
	e.repo.EXPECT().ListTasksWaitedOn(ctx, both).Return(rows, nil)
	if got, err := w.Tasks(ctx); err != nil || len(got) != 1 || got[0].ID != 1 || got[0].Status != "ongoing" {
		t.Fatalf("the workspace's tasks: %+v, %v", got, err)
	}
	if got, err := WaitedOn(e.repo)(ctx, both); err != nil || len(got) != 2 {
		t.Fatalf("every workspace's tasks: %+v, %v", got, err)
	}
	e.repo.EXPECT().ListWaitingMessages(ctx, int64(1)).Return([]model.Message{{ID: 7, Text: "hi", WaitsForAgent: true}}, nil)
	if got, err := w.Messages(ctx, 1); err != nil || len(got) != 1 || got[0].ID != 7 || !got[0].WaitsForAgent {
		t.Fatalf("messages: %+v, %v", got, err)
	}

	// The page is told of what changed, and of nothing else.
	told := func(want ...string) {
		t.Helper()
		select {
		case raw := <-e.stream:
			got := string(raw)
			if want == nil || !strings.Contains(got, `"messages.given"`) || !strings.Contains(got, `"taskId":"`+monoflake.ID(1).String()+`"`) || !strings.Contains(got, `"messageIds":`+want[0]) {
				t.Fatalf("told %s, want %v", got, want)
			}
		default:
			if want != nil {
				t.Fatal("the page was not told")
			}
		}
	}
	e.repo.EXPECT().AgentHasMessages(ctx, int64(1), []int64{7}).Return(int64(1), nil)
	if err := w.Given(ctx, 1, []int64{7}); err != nil {
		t.Fatal(err)
	}
	told(`["` + monoflake.ID(7).String() + `"]`)
	w.Read(1, []int64{7}) // nothing is written
	told(`["` + monoflake.ID(7).String() + `"]`)
	e.repo.EXPECT().AgentHasMessages(ctx, int64(1), []int64{7}).Return(int64(0), down)
	if err := w.Given(ctx, 1, []int64{7}); !errors.Is(err, down) {
		t.Fatalf("got %v", err)
	}
	told()
	// A hold sends the page the task, its messages marked.
	sent := func(want bool) {
		t.Helper()
		select {
		case raw := <-e.stream:
			if got := string(raw); !want || !strings.Contains(got, `"task.updated"`) || !strings.Contains(got, `"notDelivered":true`) {
				t.Fatalf("told %s, want a task: %v", got, want)
			}
		default:
			if want {
				t.Fatal("the page was not sent the task")
			}
		}
	}
	held := model.Task{ID: 1, WorkspaceID: memParent, Messages: []model.Message{{ID: 7, TaskID: 1, Sender: "human", NotDelivered: true}}}
	e.repo.EXPECT().HoldWaitingMessages(ctx, int64(1)).Return(int64(1), nil)
	e.repo.EXPECT().GetTask(ctx, int64(memParent), int64(1), gomock.Any()).Return(held, nil)
	if err := w.Hold(ctx, 1); err != nil {
		t.Fatal(err)
	}
	sent(true)
	e.repo.EXPECT().HoldWaitingMessages(ctx, int64(1)).Return(int64(0), nil)
	if err := w.Hold(ctx, 1); err != nil {
		t.Fatal(err)
	}
	sent(false) // nothing waited
	e.repo.EXPECT().HoldWaitingMessages(ctx, int64(1)).Return(int64(0), down)
	if err := w.Hold(ctx, 1); !errors.Is(err, down) {
		t.Fatalf("got %v", err)
	}
	e.repo.EXPECT().HoldWaitingMessages(ctx, int64(1)).Return(int64(1), nil)
	e.repo.EXPECT().GetTask(ctx, int64(memParent), int64(1), gomock.Any()).Return(model.Task{}, down)
	if err := w.Hold(ctx, 1); !errors.Is(err, down) {
		t.Fatalf("got %v", err)
	}
	sent(false)
}
