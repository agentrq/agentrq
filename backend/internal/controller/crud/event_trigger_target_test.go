// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func isTeamErr(err error, kind entity.TeamErrorKind, want string) bool {
	var te *entity.TeamError
	return errors.As(err, &te) && te.Kind == kind && strings.Contains(te.Message, want)
}

// otherTarget is an edition's other target for triggers: it records what
// it checked, refuses with refuse, and names a save's error saveErr.
type otherTarget struct {
	checked []model.EventTrigger
	refuse  error
	saveErr error
}

func (o *otherTarget) Check(_ context.Context, t model.EventTrigger) error {
	o.checked = append(o.checked, t)
	return o.refuse
}

func (o *otherTarget) Err(err error) error {
	if o.saveErr != nil {
		return o.saveErr
	}
	return err
}

func withTarget(e *testEnv, o *otherTarget) { e.controller.(*controller).triggers = o }

// With another target, a trigger into it is the edition's to check, and is
// stored without what only a task takes; no workspace is checked.
func TestCreateEventTriggerIntoTheOtherTarget(t *testing.T) {
	e := newTestController(t)
	o := &otherTarget{}
	withTarget(e, o)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(9), testUserID).Return(model.Event{ID: 9}, nil).AnyTimes()
	e.idgen.EXPECT().NextID().Return(int64(500))
	var saved model.EventTrigger
	e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.EventTrigger) (model.EventTrigger, error) {
		saved = m
		return m, nil
	})
	resp, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID: 100, ProjectID: 700, Title: "Deploy {{EVENT_SUBJECT}}", Body: "{{EVENT_PAYLOAD}}",
		Assignee: "agent", CronSchedule: "0 * * * *", AllowAllCommands: true, EmitEventID: 9, UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(o.checked) != 1 || o.checked[0].ProjectID != 700 || o.checked[0].EmitEventID != 9 || o.checked[0].UserID != testUserID {
		t.Errorf("checked %+v", o.checked)
	}
	if saved.ProjectID != 700 || saved.WorkspaceID != 0 || saved.Assignee != "" || saved.CronSchedule != "" || saved.AllowAllCommands ||
		saved.UserID != testUserID || saved.Title != "Deploy {{EVENT_SUBJECT}}" || resp.EventTrigger.ProjectID != 700 {
		t.Errorf("saved %+v, answered %+v", saved, resp.EventTrigger)
	}
}

// The edition's refusal of a trigger, and its answer to the repository's
// error saving one, are the creation's and the update's.
func TestTheOtherTargetsRefusals(t *testing.T) {
	ctx := context.Background()
	refused := errors.New("refused")
	e := newTestController(t)
	withTarget(e, &otherTarget{refuse: refused})
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	if _, err := e.controller.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{EventID: 100, Title: "T", UserID: testUserIDStr}); err != refused {
		t.Errorf("a trigger naming neither: %v", err)
	}

	named := errors.New("named")
	e = newTestController(t)
	withTarget(e, &otherTarget{saveErr: named})
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.idgen.EXPECT().NextID().Return(int64(500))
	e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).Return(model.EventTrigger{}, errors.New("db"))
	if _, err := e.controller.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{EventID: 100, ProjectID: 700, Title: "T", UserID: testUserIDStr}); err != named {
		t.Errorf("a refused save: %v", err)
	}

	e = newTestController(t)
	withTarget(e, &otherTarget{saveErr: named})
	var saved model.EventTrigger
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger) (model.EventTrigger, error) {
			saved = m
			return model.EventTrigger{}, errors.New("db")
		})
	if _, err := e.controller.UpdateEventTrigger(ctx, entity.UpdateEventTriggerRequest{
		ID: 500, ProjectID: 700, Title: "T", Assignee: "agent", AllowAllCommands: true, UserID: testUserIDStr,
	}); err != named || saved.Assignee != "" || saved.AllowAllCommands {
		t.Errorf("an update: %v, saved %+v", err, saved)
	}
}

// Without another target, a trigger names a workspace: one that names
// none, or names another target, is refused, and the repository's error is
// answered as it came.
func TestWithoutAnotherTargetATriggerNamesAWorkspace(t *testing.T) {
	ctx := context.Background()
	for name, rq := range map[string]entity.CreateEventTriggerRequest{
		"neither":      {EventID: 100, Title: "T", UserID: testUserIDStr},
		"a project":    {EventID: 100, ProjectID: 700, Title: "T", UserID: testUserIDStr},
		"both of them": {EventID: 100, ProjectID: 700, WorkspaceID: 1, Title: "T", UserID: testUserIDStr},
	} {
		e := newTestController(t)
		e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
		if _, err := e.controller.CreateEventTrigger(ctx, rq); !isTeamErr(err, entity.TeamInvalid, "name it") {
			t.Errorf("%s: %v", name, err)
		}
	}
	other := errors.New("other")
	if got := (&controller{}).fromTriggerSaveErr(other); got != other {
		t.Errorf("the repository's error became %v", got)
	}
	in := model.EventTrigger{WorkspaceID: 1, Assignee: "human", CronSchedule: "0 * * * *", AllowAllCommands: true}
	if got := targetTrigger(in); got != in {
		t.Errorf("a workspace trigger became %+v", got)
	}
}

// Without another target, a trigger into one is neither listed nor, as its
// edition is gone, offered to anyone; with one, every trigger is listed.
func TestListedTriggers(t *testing.T) {
	ts := []model.EventTrigger{{ID: 1, WorkspaceID: 5}, {ID: 2, ProjectID: 700}}
	if got := (&controller{}).listedTriggers(ts); len(got) != 1 || got[0].ID != 1 {
		t.Errorf("without another target, listed %+v", got)
	}
	if got := (&controller{triggers: &otherTarget{}}).listedTriggers(ts); len(got) != 2 {
		t.Errorf("with one, listed %+v", got)
	}
}

func TestNewKeepsTheEditionsHooks(t *testing.T) {
	o, f := &otherTarget{}, &following{}
	if c := New(Params{Triggers: o, Follower: f}).(*controller); c.triggers != o || c.follower != f {
		t.Error("New dropped a hook")
	}
}
