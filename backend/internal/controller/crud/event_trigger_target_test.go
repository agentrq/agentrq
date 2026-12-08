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
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

func isTeamErr(err error, kind entity.TeamErrorKind, want string) bool {
	var te *entity.TeamError
	return errors.As(err, &te) && te.Kind == kind && strings.Contains(te.Message, want)
}

func TestCreateEventTriggerIntoAProject(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).projectsEnabled = true
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.idgen.EXPECT().NextID().Return(int64(500))
	var saved model.EventTrigger
	e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.EventTrigger) (model.EventTrigger, error) {
		saved = m
		return m, nil
	})

	resp, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID: 100, ProjectID: 700, Title: "Deploy {{EVENT_SUBJECT}}", Body: "{{EVENT_PAYLOAD}}",
		Assignee: "agent", CronSchedule: "0 * * * *", AllowAllCommands: true, UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	// What only a task takes is not stored; no workspace is checked.
	if saved.ProjectID != 700 || saved.WorkspaceID != 0 || saved.Assignee != "" || saved.CronSchedule != "" || saved.AllowAllCommands ||
		saved.UserID != testUserID || saved.Title != "Deploy {{EVENT_SUBJECT}}" {
		t.Errorf("saved %+v", saved)
	}
	if resp.EventTrigger.ProjectID != 700 {
		t.Errorf("answered %+v", resp.EventTrigger)
	}
}

func TestCreateEventTriggerIntoAProjectRefusals(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		rq   entity.CreateEventTriggerRequest
		off  bool
		kind entity.TeamErrorKind
		want string
	}{
		{"both", entity.CreateEventTriggerRequest{EventID: 100, ProjectID: 700, WorkspaceID: 1, Title: "T", UserID: testUserIDStr}, false, entity.TeamInvalid, "name one"},
		{"neither", entity.CreateEventTriggerRequest{EventID: 100, Title: "T", UserID: testUserIDStr}, false, entity.TeamInvalid, "name one"},
		{"projects off", entity.CreateEventTriggerRequest{EventID: 100, ProjectID: 700, Title: "T", UserID: testUserIDStr}, true, entity.TeamForbidden, "turned off"},
		{"emits", entity.CreateEventTriggerRequest{EventID: 100, ProjectID: 700, Title: "T", EmitEventID: 9, UserID: testUserIDStr}, false, entity.TeamInvalid, "emits no event"},
	} {
		e := newTestController(t)
		e.controller.(*controller).projectsEnabled = !c.off
		e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
		if _, err := e.controller.CreateEventTrigger(ctx, c.rq); !isTeamErr(err, c.kind, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// The repository's refusals: a project the user cannot see is not
	// found, an archived one a conflict.
	for _, c := range []struct {
		in    error
		check func(error) bool
	}{
		{base.ErrNotFound, func(err error) bool { return errors.Is(err, entity.ErrNotFound) }},
		{projectrepo.ErrProjectArchived, func(err error) bool { return isTeamErr(err, entity.TeamConflict, "archived") }},
	} {
		e := newTestController(t)
		e.controller.(*controller).projectsEnabled = true
		e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
		e.idgen.EXPECT().NextID().Return(int64(500))
		e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).Return(model.EventTrigger{}, c.in)
		if _, err := e.controller.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{EventID: 100, ProjectID: 700, Title: "T", UserID: testUserIDStr}); !c.check(err) {
			t.Errorf("the repository's %v became %v", c.in, err)
		}
	}
}

func TestUpdateEventTriggerIntoAProject(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).projectsEnabled = true
	var saved model.EventTrigger
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger) (model.EventTrigger, error) {
			saved = m
			return m, nil
		})
	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, ProjectID: 700, Title: "T", Assignee: "agent", AllowAllCommands: true, UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ProjectID != 700 || saved.WorkspaceID != 0 || saved.Assignee != "" || saved.AllowAllCommands {
		t.Errorf("saved %+v", saved)
	}

	// A move between a workspace and a project names only one of them.
	e = newTestController(t)
	e.controller.(*controller).projectsEnabled = true
	if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, ProjectID: 700, WorkspaceID: 1, Title: "T", UserID: testUserIDStr,
	}); !isTeamErr(err, entity.TeamInvalid, "name one") {
		t.Errorf("both: %v", err)
	}

	e = newTestController(t)
	e.controller.(*controller).projectsEnabled = true
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any()).Return(model.EventTrigger{}, projectrepo.ErrProjectArchived)
	if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 500, ProjectID: 700, Title: "T", UserID: testUserIDStr,
	}); !isTeamErr(err, entity.TeamConflict, "archived") {
		t.Errorf("archived: %v", err)
	}
}

func TestProjectTriggerKeepsAWorkspaceTriggerAsItWas(t *testing.T) {
	in := model.EventTrigger{WorkspaceID: 1, Assignee: "human", CronSchedule: "0 * * * *", AllowAllCommands: true}
	if got := projectTrigger(in); got != in {
		t.Errorf("a workspace trigger became %+v", got)
	}
	other := errors.New("other")
	if got := fromTriggerProjectErr(other); got != other {
		t.Errorf("another error became %v", got)
	}
}

func TestNewKeepsProjectsEnabled(t *testing.T) {
	if c := New(Params{ProjectsEnabled: true}).(*controller); !c.projectsEnabled {
		t.Error("New dropped ProjectsEnabled")
	}
}
