// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// allowAllDoor is one of the ways the account-wide server sets allow-all in
// workspace 1: reads are the lookups before the check, written the writes
// after it, and call asks for it on or off.
type allowAllDoor struct {
	reads   func(e *testEnv)
	written func(e *testEnv, on bool)
	call    func(ctx context.Context, e *testEnv, on bool) error
}

func allowAllDoors(t *testing.T) map[string]allowAllDoor {
	workspace := func(e *testEnv) {
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	}
	stored := func(got, want bool) {
		t.Helper()
		if got != want {
			t.Errorf("stored allow-all %v, want %v", got, want)
		}
	}
	trigger := func(prev model.EventTrigger) allowAllDoor {
		return allowAllDoor{
			reads: func(e *testEnv) {
				e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(prev, nil)
				workspace(e)
			},
			written: func(e *testEnv, on bool) {
				e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ context.Context, _, _ int64, m model.EventTrigger, _ ...string) (model.EventTrigger, error) {
						stored(m.AllowAllCommands, on)
						return m, nil
					})
			},
			call: func(ctx context.Context, e *testEnv, on bool) error {
				_, err := e.controller.UpdateEventTrigger(ctx, entity.UpdateEventTriggerRequest{ID: 500, WorkspaceID: 1, Title: "t", Assignee: "agent", AllowAllCommands: on, UserID: testUserIDStr})
				return err
			},
		}
	}
	create := func(cron string) allowAllDoor {
		return allowAllDoor{
			reads: workspace,
			written: func(e *testEnv, on bool) {
				e.idgen.EXPECT().NextID().Return(int64(10))
				e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
					stored(m.AllowAllCommands, on)
					return m, nil
				})
			},
			call: func(ctx context.Context, e *testEnv, on bool) error {
				_, err := e.controller.CreateTask(ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{
					WorkspaceID: 1, CreatedBy: "agent", Assignee: "agent", Title: "t", CronSchedule: cron, AllowAllCommands: on,
				}})
				return err
			},
		}
	}
	return map[string]allowAllDoor{
		"task create":            create(""),
		"task create, scheduled": create("0 9 * * *"),
		"task updateAllowAll": {
			reads: func(e *testEnv) {
				workspace(e)
				e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
			},
			written: func(e *testEnv, on bool) {
				e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
					stored(m.AllowAllCommands, on)
					return m, nil
				})
			},
			call: func(ctx context.Context, e *testEnv, on bool) error {
				_, err := e.controller.UpdateTaskAllowAllCommands(ctx, entity.UpdateTaskAllowAllCommandsRequest{WorkspaceID: 1, TaskID: 10, AllowAllCommands: on, UserID: testUserIDStr})
				return err
			},
		},
		"events createTrigger": {
			reads: func(e *testEnv) {
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
				workspace(e)
			},
			written: func(e *testEnv, on bool) {
				e.idgen.EXPECT().NextID().Return(int64(500))
				e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.EventTrigger) (model.EventTrigger, error) {
					stored(m.AllowAllCommands, on)
					return m, nil
				})
			},
			call: func(ctx context.Context, e *testEnv, on bool) error {
				_, err := e.controller.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{EventID: 100, WorkspaceID: 1, Title: "t", Assignee: "agent", AllowAllCommands: on, UserID: testUserIDStr})
				return err
			},
		},
		"events updateTrigger, switched on":   trigger(model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 1, Title: "t", Assignee: "agent"}),
		"events updateTrigger, moved into it": trigger(model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 2, Title: "t", Assignee: "agent", AllowAllCommands: true}),
		"workflows createStep": {
			reads: func(e *testEnv) {
				e.repo.EXPECT().GetWorkflow(gomock.Any(), int64(5), testUserID).Return(model.Workflow{ID: 5}, nil)
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
				workspace(e)
			},
			written: func(e *testEnv, on bool) {
				e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return(nil, nil)
				e.idgen.EXPECT().NextID().Return(int64(300))
				e.repo.EXPECT().CreateWorkflowStep(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.WorkflowStep) (model.WorkflowStep, error) {
					stored(m.AllowAllCommands, on)
					return m, nil
				})
			},
			call: func(ctx context.Context, e *testEnv, on bool) error {
				_, err := e.controller.CreateWorkflowStep(ctx, entity.CreateWorkflowStepRequest{WorkflowID: 5, EventID: 100, WorkspaceID: 1, Title: "t", Assignee: "agent", AllowAllCommands: on, UserID: testUserIDStr})
				return err
			},
		},
	}
}

// Through the account-wide server, allow-all is not turned on where only the
// person does; nothing is written then. Elsewhere, for a person, and off, it
// is as asked, and only turning it on there asks whose workspace it is.
func TestAllowAll_ThroughTheAccountServerIsThePersonsWhereTheSupervisorWorks(t *testing.T) {
	server := entity.WithAccountServer(context.Background())
	boom := errors.New("database unavailable")
	for name, door := range allowAllDoors(t) {
		for _, tc := range []struct {
			name    string
			ctx     context.Context
			on      bool
			asked   bool
			refused bool
			err     error
			want    error
		}{
			{"on, the supervisor's", server, true, true, true, nil, entity.ErrPersonSetsAllowAll},
			{"on, another workspace's", server, true, true, false, nil, nil},
			{"on, not known whose", server, true, true, false, boom, boom},
			{"off", server, false, false, false, nil, nil},
			{"on, by a person", context.Background(), true, false, false, nil, nil},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				e := newTestController(t)
				door.reads(e)
				if tc.asked {
					e.repo.EXPECT().PersonSetsAllowAll(gomock.Any(), int64(1), testUserID).Return(tc.refused, tc.err)
				}
				if tc.want == nil {
					door.written(e, tc.on)
				}
				if err := door.call(tc.ctx, e, tc.on); !errors.Is(err, tc.want) {
					t.Errorf("got %v, want %v", err, tc.want)
				}
			})
		}
	}
}

// The person's allow-all on a trigger stays through an edit of the rest of it.
func TestUpdateEventTrigger_KeepsThePersonsAllowAll(t *testing.T) {
	e := newTestController(t)
	prev := model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: 1, Title: "old", Assignee: "agent", AllowAllCommands: true}
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(prev, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), "Title").Return(prev, nil)
	if _, err := e.controller.UpdateEventTrigger(entity.WithAccountServer(context.Background()), entity.UpdateEventTriggerRequest{
		ID: 500, WorkspaceID: 1, Title: "new", Assignee: "agent", AllowAllCommands: true, UserID: testUserIDStr,
	}); err != nil {
		t.Fatal(err)
	}
}

// Allow-all given for one task is not made every run's; a schedule that
// repeats already, one that runs once, and none, are changed as asked.
func TestUpdateScheduledTask_AllowAllForOneTaskIsNotMadeEveryRuns(t *testing.T) {
	const once, daily, hourly = "30 14 25 4 *", "0 9 * * *", "0 * * * *"
	server := entity.WithAccountServer(context.Background())
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		from, to string
		allowAll bool
		persons  bool
		asked    bool
		want     error
	}{
		{"no schedule to a repeating one", server, "", hourly, true, true, true, entity.ErrPersonSetsAllowAll},
		{"once to a repeating one", server, once, daily, true, true, true, entity.ErrPersonSetsAllowAll},
		{"in another workspace", server, "", hourly, true, false, true, nil},
		{"by a person", context.Background(), "", hourly, true, true, false, nil},
		{"without allow-all", server, "", hourly, false, true, false, nil},
		{"a repeating one changed", server, daily, hourly, true, true, false, nil},
		{"to once", server, "", once, true, true, false, nil},
		{"to none", server, daily, "", true, true, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			status := "notstarted"
			if tc.from != "" {
				status = "cron"
			}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: status, CronSchedule: tc.from, AllowAllCommands: tc.allowAll}, nil)
			if tc.asked {
				e.repo.EXPECT().PersonSetsAllowAll(gomock.Any(), int64(1), testUserID).Return(tc.persons, nil)
			}
			if tc.want == nil {
				e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) { return m, nil })
			}
			_, err := e.controller.UpdateScheduledTask(tc.ctx, entity.UpdateScheduledTaskRequest{
				UserID: testUserIDStr, WorkspaceID: 1, TaskID: 10, Title: "t", Body: "b", CronSchedule: tc.to, KeepRunSettings: true,
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// A repeating task the person gave allow-all keeps its schedule through an edit
// that leaves it out, which could not be put back there; only what was sent is
// written, and a schedule finer than hourly, the person's, is not refused.
func TestUpdateScheduledTask_WritesOnlyWhatWasSent(t *testing.T) {
	const kept = "*/5 * * * *"
	all := entity.KeptSchedule{Title: true, Body: true, CronSchedule: true}
	for name, tc := range map[string]struct {
		req     entity.UpdateScheduledTaskRequest
		keep    func(k *entity.KeptSchedule)
		columns []any
		want    model.Task
	}{
		"the title":            {entity.UpdateScheduledTaskRequest{Title: "new"}, func(k *entity.KeptSchedule) { k.Title = false }, []any{"Title"}, model.Task{Title: "new", Body: "b", Status: "cron", CronSchedule: kept}},
		"the body":             {entity.UpdateScheduledTaskRequest{Body: "new"}, func(k *entity.KeptSchedule) { k.Body = false }, []any{"Body"}, model.Task{Title: "t", Body: "new", Status: "cron", CronSchedule: kept}},
		"the schedule":         {entity.UpdateScheduledTaskRequest{CronSchedule: "0 9 * * *"}, func(k *entity.KeptSchedule) { k.CronSchedule = false }, []any{"Status", "CronSchedule", "CronDueAt"}, model.Task{Title: "t", Body: "b", Status: "cron", CronSchedule: "0 9 * * *"}},
		"the schedule removed": {entity.UpdateScheduledTaskRequest{}, func(k *entity.KeptSchedule) { k.CronSchedule = false }, []any{"Status", "CronSchedule", "CronDueAt"}, model.Task{Title: "t", Body: "b", Status: "notstarted"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).
				Return(model.Task{ID: 10, WorkspaceID: 1, Title: "t", Body: "b", Status: "cron", CronSchedule: kept, AllowAllCommands: true}, nil)
			var got model.Task
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), tc.columns...).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
				got = m
				return m, nil
			})
			tc.req.UserID, tc.req.WorkspaceID, tc.req.TaskID, tc.req.KeepRunSettings, tc.req.Keep = testUserIDStr, 1, 10, true, all
			tc.keep(&tc.req.Keep)
			if _, err := e.controller.UpdateScheduledTask(entity.WithAccountServer(context.Background()), tc.req); err != nil {
				t.Fatal(err)
			}
			if got.Title != tc.want.Title || got.Body != tc.want.Body || got.Status != tc.want.Status || got.CronSchedule != tc.want.CronSchedule || !got.AllowAllCommands {
				t.Errorf("stored %+v, want %+v with allow-all", got, tc.want)
			}
		})
	}
}

// Nor is a workspace made with the supervisor's name there; a person's is.
func TestCreateWorkspace_TheSupervisorsNameIsThePersons(t *testing.T) {
	server := entity.WithAccountServer(context.Background())
	for _, tc := range []struct {
		name string
		ctx  context.Context
		as   string
		want error
	}{
		{"the supervisor's", server, model.SupervisorWorkspaceName, entity.ErrPersonNamesSupervisor},
		{"another", server, "ops", nil},
		{"the supervisor's, by a person", context.Background(), model.SupervisorWorkspaceName, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.idgen.EXPECT().NextID().Return(int64(7))
			if tc.want == nil {
				e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Workspace) (model.Workspace, error) { return m, nil })
			}
			if _, err := e.controller.CreateWorkspace(tc.ctx, entity.CreateWorkspaceRequest{UserID: testUserIDStr, Workspace: entity.Workspace{Name: tc.as}}); !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// A task created without allow-all takes the workspace's default there too,
// which only the person sets.
func TestCreateTask_ThroughTheAccountServerTakesTheWorkspacesDefault(t *testing.T) {
	e := newTestController(t)
	w := activeWorkspace()
	w.AllowAllCommands = true
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(w, nil)
	e.idgen.EXPECT().NextID().Return(int64(10))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) { return m, nil })
	res, err := e.controller.CreateTask(entity.WithAccountServer(context.Background()), entity.CreateTaskRequest{
		UserID: testUserIDStr, Task: entity.Task{WorkspaceID: 1, CreatedBy: "agent", Assignee: "agent", Title: "t"},
	})
	if err != nil || !res.Task.AllowAllCommands {
		t.Errorf("got %+v, %v; want the workspace's allow-all", res, err)
	}
}

// The name is what makes a workspace the supervisor: through the account-wide
// server it is neither taken away nor given.
func TestUpdateWorkspace_TheSupervisorsNameIsThePersons(t *testing.T) {
	server := entity.WithAccountServer(context.Background())
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		from, to string
		want     error
	}{
		{"taken away", server, model.SupervisorWorkspaceName, "ops", entity.ErrPersonNamesSupervisor},
		{"given", server, "ops", model.SupervisorWorkspaceName, entity.ErrPersonNamesSupervisor},
		{"kept", server, model.SupervisorWorkspaceName, model.SupervisorWorkspaceName, nil},
		{"another's", server, "ops", "api", nil},
		{"taken away by a person", context.Background(), model.SupervisorWorkspaceName, "ops", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			w := activeWorkspace()
			w.Name = tc.from
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(w, nil)
			if tc.want == nil {
				e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ context.Context, m model.Workspace, _ ...string) (model.Workspace, error) { return m, nil })
				e.repo.EXPECT().ListForks(gomock.Any(), int64(1), testUserID).Return(nil, nil)
			}
			_, err := e.controller.UpdateWorkspace(tc.ctx, entity.UpdateWorkspaceRequest{
				UserID: testUserIDStr, Workspace: entity.Workspace{ID: 1, Name: tc.to, Description: "d"},
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// Who switched it is told by the event and by the audit line: a person, or an
// agent through the account-wide server.
func TestUpdateTaskAllowAll_SaysWhoSwitchedIt(t *testing.T) {
	for _, tc := range []struct {
		ctx    context.Context
		client audit.Client
		want   entity.Actor
	}{
		{entity.WithAccountServer(context.Background()), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceCoreMCP}, entity.ActorAgent},
		{context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI}, entity.ActorHuman},
	} {
		lines := auditLines(t)
		e := newMachineTelemetryEnv(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
		e.repo.EXPECT().PersonSetsAllowAll(gomock.Any(), int64(1), testUserID).Return(false, nil).AnyTimes()
		e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) { return m, nil })
		if _, err := e.controller.UpdateTaskAllowAllCommands(audit.ContextWithClient(tc.ctx, tc.client), entity.UpdateTaskAllowAllCommandsRequest{
			WorkspaceID: 1, TaskID: 10, AllowAllCommands: true, UserID: testUserIDStr,
		}); err != nil {
			t.Fatal(err)
		}
		if got := e.only(t).Actor; got != tc.want {
			t.Errorf("the event's actor is %v, want %v", got, tc.want)
		}
		if l := lines(); len(l) != 1 || l[0]["actor"] != tc.client.Actor || l[0]["request_source"] != tc.client.RequestSource || l[0]["allow_all"] != true {
			t.Errorf("audited %v, want one line by %s from %s", l, tc.client.Actor, tc.client.RequestSource)
		}
	}
}
