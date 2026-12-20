// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// captureAudit sends zlog to a buffer and reads back its audit lines.
func captureAudit(t *testing.T) func() []map[string]any {
	t.Helper()
	return captureLines(t, func(l map[string]any) bool { return l["audit"] == float64(1) })
}

// captureRuns reads back the lines a run writes: a step run, a trigger fired.
// They are ordinary lines, not audit ones.
func captureRuns(t *testing.T) func() []map[string]any {
	t.Helper()
	return captureLines(t, func(l map[string]any) bool {
		return l["message"] == "[event-consumer] workflow step ran" || l["message"] == "[event-consumer] event trigger fired"
	})
}

func captureLines(t *testing.T, keep func(map[string]any) bool) func() []map[string]any {
	t.Helper()
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	var buf bytes.Buffer
	zlog.Logger = zerolog.New(&buf)
	return func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && keep(l) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}
}

func b62(id int64) string { return monoflake.ID(id).String() }

func checkLine(t *testing.T, l map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if l[k] != v {
			t.Errorf("%s = %v, want %v in %v", k, l[k], v, l)
		}
	}
}

// A trigger firing and a workflow step running are the server's work for the
// owner, set off by an event: each writes one line naming the trigger or step,
// the event and the task it made, and the task's own writes are attributed
// the same way. A run is not audited: each is an ordinary line, so a delivery
// can be followed. Nothing of the event's payload reaches the log.
func TestFiringIsLogged(t *testing.T) {
	lines := captureRuns(t)
	c, repo, ps, ids := newTestController(t)
	repo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).Return([]model.WorkflowStep{
		{ID: 1, WorkflowID: 7, EventID: 42, UserID: 100, WorkspaceID: 10, Title: "step", Assignee: "agent"},
	}, nil)
	repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 2, EventID: 42, UserID: 100, WorkspaceID: 20, Title: "trigger", Assignee: "agent"},
	}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{ID: 20, UserID: 100}, nil)
	ids.EXPECT().NextID().Return(int64(111))
	ids.EXPECT().NextID().Return(int64(222))
	sources := map[string]audit.Client{}
	repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, task model.Task) (model.Task, error) {
		sources[task.Title], _ = audit.ClientFromContext(ctx)
		return task, nil
	}).Times(2)
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).Times(2)

	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, Payload: "secret payload", WorkflowID: 7})

	owner := b62(100)
	if s := sources["step"]; s != (audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceWorkflowStep, UserID: owner}) {
		t.Errorf("step task written by %+v", s)
	}
	if s := sources["trigger"]; s != (audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceEvent, UserID: owner}) {
		t.Errorf("trigger task written by %+v", s)
	}
	got := lines()
	if len(got) != 2 {
		t.Fatalf("lines %v", got)
	}
	checkLine(t, got[0], map[string]any{"audit": nil, "level": "debug",
		"user_id": owner, "workflow_id": b62(7), "workflow_step_id": b62(1), "event_id": b62(42), "workspace_id": b62(10), "task_id": b62(111)})
	checkLine(t, got[1], map[string]any{"audit": nil, "level": "debug",
		"user_id": owner, "event_trigger_id": b62(2), "event_id": b62(42), "workspace_id": b62(20), "task_id": b62(222), "delivery_id": nil})
	for _, l := range got {
		for _, v := range l {
			if v == "secret payload" {
				t.Errorf("the payload reached the log: %v", l)
			}
		}
	}
}

// A task that is not made writes no line.
func TestAFailedFiringIsNotAudited(t *testing.T) {
	lines := captureAudit(t)
	c, repo, _, ids := newTestController(t)
	repo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).Return([]model.WorkflowStep{
		{ID: 1, WorkflowID: 7, EventID: 42, UserID: 100, WorkspaceID: 10, Title: "step"},
	}, nil)
	repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 2, EventID: 42, UserID: 100, WorkspaceID: 10, Title: "trigger"},
	}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil).Times(2)
	ids.EXPECT().NextID().Return(int64(111)).Times(2)
	repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(model.Task{}, errors.New("db down")).Times(2)

	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, WorkflowID: 7})
	if got := lines(); len(got) != 0 {
		t.Errorf("lines %v", got)
	}
}

// An add-on's target fires as the trigger's owner, from an event, so what the
// add-on writes is attributed; the firing is logged when it made something.
func TestFiringATargetIsLogged(t *testing.T) {
	lines := captureRuns(t)
	c, repo, _, _ := newTestController(t)
	var clients []audit.Client
	c.targets = []*addon.TriggerTarget{{Kind: "box", Fire: func(ctx context.Context, tr addon.Trigger, _, _ string) error {
		cl, _ := audit.ClientFromContext(ctx)
		clients = append(clients, cl)
		if tr.TargetID == 8 {
			return errors.New("that box is gone")
		}
		return nil
	}}}
	repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 1, EventID: 42, UserID: 5, TargetKind: "box", TargetID: 7, Title: "made"},
		{ID: 2, EventID: 42, UserID: 5, TargetKind: "box", TargetID: 8, Title: "refused"},
	}, nil)

	// Published by a hook's delivery, which the line names.
	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, DeliveryID: 9})

	want := audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceEvent, UserID: b62(5)}
	if len(clients) != 2 || clients[0] != want || clients[1] != want {
		t.Errorf("fired as %+v", clients)
	}
	got := lines()
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	checkLine(t, got[0], map[string]any{"audit": nil, "user_id": b62(5),
		"event_trigger_id": b62(1), "event_id": b62(42), "target_kind": "box", "target_id": b62(7), "delivery_id": b62(9)})
}
