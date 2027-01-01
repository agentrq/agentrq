// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// boxes is an add-on's trigger target, kind box, which holds box 7 alone.
type boxes struct {
	checked []addon.Trigger
	made    error
}

func (b *boxes) target() *addon.TriggerTarget {
	return &addon.TriggerTarget{Kind: "box",
		Check: func(_ context.Context, t addon.Trigger) error {
			b.checked = append(b.checked, t)
			switch t.TargetID {
			case 7:
				return nil
			case 8:
				return addon.ErrNotFound
			}
			return errors.New("that box is full")
		},
		Fire: func(context.Context, addon.Trigger, string, string) error { return nil },
		Made: func(_ context.Context, userID, eventID int64) (any, error) {
			return []int64{userID, eventID}, b.made
		},
		Key: "boxes",
	}
}

// withAddOns is the test controller running the add-ons' parts.
func withAddOns(e *testEnv, a AddOns) {
	e.controller.(*controller).addOns = a
}

// A trigger into an add-on's target is the add-on's to check, and keeps
// nothing only a task takes.
func TestCreateEventTrigger_IntoATarget(t *testing.T) {
	e := newTestController(t)
	b := &boxes{}
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{b.target()}})
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.idgen.EXPECT().NextID().Return(int64(500))
	e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.EventTrigger) (model.EventTrigger, error) {
		if m.ID != 500 || m.TargetKind != "box" || m.TargetID != 7 || m.WorkspaceID != 0 || m.Assignee != "" || m.CronSchedule != "" || m.AllowAllCommands {
			t.Errorf("stored %+v", m)
		}
		return m, nil
	})
	resp, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID: 100, UserID: testUserIDStr, Title: "Ship", Body: "it", TargetKind: "box", TargetID: 7,
		Assignee: "human", CronSchedule: "not a schedule", AllowAllCommands: true,
	})
	if err != nil || resp.EventTrigger.TargetKind != "box" || resp.EventTrigger.TargetID != 7 {
		t.Fatalf("created %+v, %v", resp, err)
	}
	if len(b.checked) != 1 || b.checked[0] != (addon.Trigger{UserID: testUserID, EventID: 100, TargetID: 7, Title: "Ship", Body: "it"}) {
		t.Errorf("checked %+v", b.checked)
	}
}

// An update is checked by the add-on with the stored trigger's event.
func TestUpdateEventTrigger_IntoATarget(t *testing.T) {
	e := newTestController(t)
	b := &boxes{}
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{b.target()}})
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 1}, nil)
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger, _ ...string) (model.EventTrigger, error) {
		if m.TargetKind != "box" || m.TargetID != 7 || m.Assignee != "" {
			t.Errorf("stored %+v", m)
		}
		return m, nil
	})
	if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, UserID: testUserIDStr, Title: "Ship", TargetKind: "box", TargetID: 7, Assignee: "agent",
	}); err != nil {
		t.Fatal(err)
	}
	// Checked with the event it belongs to.
	if len(b.checked) != 1 || b.checked[0] != (addon.Trigger{ID: 500, UserID: testUserID, EventID: 100, TargetID: 7, Title: "Ship"}) {
		t.Errorf("checked %+v", b.checked)
	}
}

// An update that names only a title leaves the rest as stored.
func TestUpdateEventTrigger_KeepsWhatItLeavesOut(t *testing.T) {
	e := newTestController(t)
	prev := model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 1, Title: "old", Body: "b", Assignee: "agent", CronSchedule: "0 9 * * *", AllowAllCommands: true}
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(prev, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), "Title").DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger, _ ...string) (model.EventTrigger, error) {
		if m.Title != "new" || m.Body != "b" || m.WorkspaceID != 1 || m.CronSchedule != "0 9 * * *" || !m.AllowAllCommands {
			t.Errorf("stored %+v", m)
		}
		return m, nil
	})
	if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, UserID: testUserIDStr, Title: "new",
		Keep: entity.KeptTriggerFields{Place: true, Body: true, Assignee: true, CronSchedule: true, EmitEventID: true, AllowAllCommands: true},
	}); err != nil {
		t.Fatal(err)
	}
}

// Only a task emits an event, so a move into a target does not carry one over
// from an update that left it out.
func TestUpdateEventTrigger_MovedIntoATargetDropsItsEmit(t *testing.T) {
	e := newTestController(t)
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{(&boxes{}).target()}})
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 1, Title: "Ship", EmitEventID: 3}, nil)
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger, _ ...string) (model.EventTrigger, error) {
		if m.TargetKind != "box" || m.EmitEventID != 0 || m.Title != "Ship" {
			t.Errorf("stored %+v", m)
		}
		return m, nil
	})
	if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, UserID: testUserIDStr, TargetKind: "box", TargetID: 7,
		Keep: entity.KeptTriggerFields{Title: true, Body: true, Assignee: true, CronSchedule: true, EmitEventID: true, AllowAllCommands: true},
	}); err != nil {
		t.Fatal(err)
	}
}

// What a trigger names is refused unless it is one workspace or one target
// an add-on that is on has and takes.
func TestCheckTriggerTarget(t *testing.T) {
	e := newTestController(t)
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{(&boxes{}).target()}})
	c := e.controller.(*controller)
	ctx := context.Background()
	var triggerErr *entity.TriggerError
	for name, tc := range map[string]struct {
		t    model.EventTrigger
		want string
	}{
		"nothing":        {model.EventTrigger{}, "a trigger names the workspace it creates a task in, or a targetKind and targetId"},
		"both":           {model.EventTrigger{WorkspaceID: 1, TargetKind: "box", TargetID: 7}, "a trigger names a workspace or a target, not both"},
		"unknown kind":   {model.EventTrigger{TargetKind: "crate", TargetID: 7}, `there is no trigger target "crate"`},
		"no target id":   {model.EventTrigger{TargetKind: "box"}, "a trigger into a target names its targetId"},
		"an emit":        {model.EventTrigger{TargetKind: "box", TargetID: 7, EmitEventID: 3}, "a trigger into a target takes no emitEventId: only a task emits one"},
		"add-on refuses": {model.EventTrigger{TargetKind: "box", TargetID: 9}, "that box is full"},
	} {
		err := c.checkTriggerTarget(ctx, tc.t)
		if !errors.As(err, &triggerErr) || err.Error() != tc.want {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	if err := c.checkTriggerTarget(ctx, model.EventTrigger{TargetKind: "box", TargetID: 8}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("a target the add-on does not have: %v", err)
	}
	down := errors.New("down")
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, down)
	if err := c.checkTriggerTarget(ctx, model.EventTrigger{WorkspaceID: 1, UserID: testUserID}); !errors.Is(err, down) {
		t.Errorf("an access check that fails: %v", err)
	}
}

// The triggers listed are those the server fires.
func TestListEventTriggers_HidesATargetNoAddOnHas(t *testing.T) {
	e := newTestController(t)
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{(&boxes{}).target()}})
	e.repo.EXPECT().ListEventTriggersByEvent(gomock.Any(), int64(100), testUserID).Return([]model.EventTrigger{
		{ID: 1, WorkspaceID: 1}, {ID: 2, TargetKind: "box", TargetID: 7}, {ID: 3, TargetKind: "crate", TargetID: 7},
	}, nil)
	resp, err := e.controller.ListEventTriggers(context.Background(), entity.ListEventTriggersRequest{EventID: 100, UserID: testUserIDStr})
	if err != nil || len(resp.EventTriggers) != 2 || resp.EventTriggers[0].ID != 1 || resp.EventTriggers[1].ID != 2 {
		t.Errorf("listed %+v, %v", resp, err)
	}
}

// An event's tasks come with what the add-ons' triggers made of it.
func TestListTasksFromEvent_Made(t *testing.T) {
	e := newTestController(t)
	b := &boxes{}
	quiet := &addon.TriggerTarget{Kind: "crate"}
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{quiet, b.target()}})
	e.repo.EXPECT().ListTasksByTriggerID(gomock.Any(), int64(10), testUserID).Return(nil, nil)
	resp, err := e.controller.ListTasksFromEvent(context.Background(), entity.ListTasksFromEventRequest{EventID: 10, UserID: testUserIDStr})
	if made, _ := resp.Made["boxes"].([]int64); err != nil || len(resp.Made) != 1 || len(made) != 2 || made[0] != testUserID || made[1] != 10 {
		t.Errorf("made %+v, %v", resp, err)
	}
	// One that fails is left out, and the event's tasks still list.
	failing := &boxes{made: errors.New("down")}
	target := failing.target()
	target.Key = "failing"
	withAddOns(e, AddOns{Triggers: []*addon.TriggerTarget{target, b.target()}})
	e.repo.EXPECT().ListTasksByTriggerID(gomock.Any(), int64(10), testUserID).Return([]model.Task{{ID: 3}}, nil)
	resp, err = e.controller.ListTasksFromEvent(context.Background(), entity.ListTasksFromEventRequest{EventID: 10, UserID: testUserIDStr})
	if _, ok := resp.Made["boxes"]; err != nil || len(resp.Tasks) != 1 || len(resp.Made) != 1 || !ok {
		t.Errorf("with a Made that fails: %+v, %v", resp, err)
	}
}

// The add-ons hear a card the person changed in place, and only a card on
// the task.
func TestUpdateMessageMetadata_HeardWhenACard(t *testing.T) {
	e := newTestController(t)
	var heard []addon.Message
	withAddOns(e, AddOns{Messages: func(_ context.Context, m addon.Message) { heard = append(heard, m) }})
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, UserID: testUserID, WorkspaceID: 1}, nil).Times(4)
	for _, id := range []int64{500, 501, 502} {
		e.repo.EXPECT().UpdateMessageMetadata(gomock.Any(), int64(10), id, gomock.Any()).Return(nil)
	}
	e.repo.EXPECT().UpdateMessageMetadata(gomock.Any(), int64(10), int64(500), gomock.Any()).Return(nil)
	e.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(500)).Return(model.Message{ID: 500, TaskID: 10}, nil)
	// Another task's, which the update scoped to this one left as it was.
	e.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(501)).Return(model.Message{ID: 501, TaskID: 11}, nil)
	e.repo.EXPECT().SystemGetMessage(gomock.Any(), int64(502)).Return(model.Message{}, errors.New("down"))
	card := map[string]string{"type": "a2ui", "surfaceId": "s"}
	for _, u := range []struct {
		id   int64
		meta any
	}{{500, card}, {501, card}, {502, card}, {500, map[string]string{"type": "plan"}}} {
		if err := e.controller.UpdateMessageMetadata(context.Background(), entity.UpdateMessageMetadataRequest{WorkspaceID: 1, TaskID: 10, MessageID: u.id, Metadata: u.meta, UserID: testUserIDStr}); err != nil {
			t.Fatal(err)
		}
	}
	if len(heard) != 1 || heard[0].ID != 500 || heard[0].TaskID != 10 || heard[0].WorkspaceID != 1 || heard[0].Sender != "human" || string(heard[0].Card) != `{"surfaceId":"s","type":"a2ui"}` {
		t.Errorf("heard %+v", heard)
	}
	// With no add-on, none is told.
	withAddOns(e, AddOns{})
	e.controller.(*controller).heardMessage(context.Background(), model.Task{}, model.Message{})
}

// A task created with a store is written by the repository with it, and
// audited there: an add-on creates its tasks this way, past CreateTask.
func TestCreateTaskStoring(t *testing.T) {
	lines := auditLines(t)
	e := newTestController(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(42))
	var stored int64
	e.repo.EXPECT().CreateTaskStoring(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task, store func(*gorm.DB, model.Task) error) (model.Task, error) {
		return m, store(nil, m)
	})
	resp, err := e.controller.CreateTaskStoring(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t"}},
		func(_ *gorm.DB, m model.Task) error { stored = m.ID; return nil })
	if err != nil || resp.Task.ID != 42 || stored != 42 {
		t.Errorf("created %+v, %v; stored %d", resp, err, stored)
	}
	// A task is work: created without allow-all, it writes no audit line.
	if l := lines(); len(l) != 0 {
		t.Errorf("a task's creation was audited: %v", l)
	}
}
