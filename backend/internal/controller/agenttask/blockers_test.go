// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const oneTime, repeating = "0 9 1 1 *", "0 9 * * *"

func id62(id int64) string { return monoflake.ID(id).String() }

// refusedWith wants a *entity.TaskBlockerError whose message holds says.
func refusedWith(t *testing.T, err error, says string, conflict bool) {
	t.Helper()
	var refused *entity.TaskBlockerError
	if !errors.As(err, &refused) || !strings.Contains(refused.Error(), says) || refused.Conflict != conflict {
		t.Errorf("got %v (%+v), want a refusal saying %q, conflict %v", err, refused, says, conflict)
	}
}

func TestCheckBlockers(t *testing.T) {
	const here, there = int64(100), int64(200)
	rows := []model.Task{
		{ID: 1, WorkspaceID: here, Status: "ongoing"},
		{ID: 2, WorkspaceID: there, Status: "paused"},
		{ID: 3, WorkspaceID: here, Status: "cron", CronSchedule: oneTime},
		{ID: 4, WorkspaceID: here, Status: "cron", CronSchedule: repeating},
	}
	many := make([]int64, MaxBlockers+1)
	for i := range many {
		many[i] = int64(i + 1)
	}
	for _, tc := range []struct {
		name     string
		task     entity.Task
		from     int64
		ids      []int64
		want     []int64
		says     string
		conflict bool
	}{
		{name: "none", task: entity.Task{Status: "ongoing"}},
		{name: "each once, in any workspace", task: entity.Task{Status: "notstarted"}, ids: []int64{1, 2, 1, 3}, want: []int64{1, 2, 3}},
		{name: "for a paused task", task: entity.Task{Status: "paused"}, ids: []int64{1}, want: []int64{1}},
		{name: "for a one-time schedule", task: entity.Task{Status: "cron", CronSchedule: oneTime}, ids: []int64{1}, want: []int64{1}},
		{name: "for a repeating one", task: entity.Task{Status: "cron", CronSchedule: repeating}, ids: []int64{1}, says: "a repeating scheduled task cannot wait"},
		{name: "for a started task", task: entity.Task{Status: "ongoing"}, ids: []int64{1}, says: "this one is ongoing", conflict: true},
		{name: "a repeating blocker", task: entity.Task{Status: "notstarted"}, ids: []int64{1, 4}, says: id62(4) + " is a repeating scheduled task"},
		{name: "too many", task: entity.Task{Status: "notstarted"}, ids: many, says: "at most 20"},
		{name: "an agent's own", task: entity.Task{Status: "notstarted"}, from: here, ids: []int64{1, 3}, want: []int64{1, 3}},
		{name: "an agent's, elsewhere", task: entity.Task{Status: "notstarted"}, from: here, ids: []int64{2}, says: id62(2) + " is not in this workspace"},
		{name: "an agent's, nowhere", task: entity.Task{Status: "notstarted"}, from: here, ids: []int64{9}, says: id62(9) + " is not in this workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			tc.task.UserID = memUser
			e.repo.EXPECT().ListTaskRows(gomock.Any(), memUser, gomock.Any()).Return(rows, nil).MaxTimes(1)
			got, err := CheckBlockers(context.Background(), e.repo, tc.task, tc.from, tc.ids)
			if tc.says != "" {
				refusedWith(t, err, tc.says, tc.conflict)
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}

	e := newEnv(t, model.Workspace{})
	e.repo.EXPECT().ListTaskRows(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	if _, err := CheckBlockers(context.Background(), e.repo, entity.Task{Status: "notstarted"}, 0, []int64{9}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("a person's, not theirs: %v, want ErrNotFound", err)
	}
	boom := errors.New("boom")
	e.repo.EXPECT().ListTaskRows(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)
	if _, err := CheckBlockers(context.Background(), e.repo, entity.Task{Status: "notstarted"}, 0, []int64{9}); !errors.Is(err, boom) {
		t.Errorf("unread: %v, want its error", err)
	}
}

func TestChangeBlockers(t *testing.T) {
	boom := errors.New("boom")
	task := entity.Task{ID: 101, UserID: memUser, WorkspaceID: memParent, Status: "notstarted"}
	for _, tc := range []struct {
		name        string
		task        entity.Task
		add, remove []int64
		stored      error // what the repository answers, when it is asked
		asked       bool
		says        string
		conflict    bool
	}{
		{name: "both", task: task, add: []int64{1}, remove: []int64{2}, asked: true},
		{name: "neither", task: task, says: "addTaskIds or removeTaskIds is required"},
		{name: "one in both", task: task, add: []int64{1}, remove: []int64{1}, says: id62(1) + " is in both"},
		{name: "one that is not there", task: task, add: []int64{9}, says: "is not in this workspace"},
		{name: "a started task's", task: entity.Task{Status: "blocked"}, remove: []int64{1}, says: "this one is blocked", conflict: true},
		{name: "itself", task: task, add: []int64{1}, asked: true, stored: &dataerr.BlockerLoop{Path: []int64{101, 101}}, says: "cannot wait on itself", conflict: true},
		{name: "a loop", task: task, add: []int64{1}, asked: true, stored: &dataerr.BlockerLoop{Path: []int64{101, 1, 101}}, says: id62(101) + " → " + id62(1) + " → " + id62(101), conflict: true},
		{name: "too many in all", task: task, add: []int64{1}, asked: true, stored: dataerr.ErrTooManyBlockers, says: "at most 20"},
		{name: "started meanwhile", task: task, add: []int64{1}, asked: true, stored: dataerr.ErrVersionConflict, says: "changed meanwhile", conflict: true},
		{name: "not stored", task: task, add: []int64{1}, asked: true, stored: boom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			e.repo.EXPECT().ListTaskRows(gomock.Any(), gomock.Any(), gomock.Any()).Return([]model.Task{{ID: 1, WorkspaceID: memParent}}, nil).MaxTimes(1)
			if tc.asked {
				e.repo.EXPECT().ChangeTaskBlockers(gomock.Any(), gomock.Any(), tc.add, tc.remove, int64(MaxBlockers)).DoAndReturn(func(_ context.Context, m model.Task, _, _ []int64, _ int64) error {
					if m.ID != tc.task.ID || m.UserID != memUser || m.WorkspaceID != memParent || m.IfStatus != "notstarted" {
						t.Errorf("changed %+v, want the task, if it is still not started", m)
					}
					return tc.stored
				})
			}
			err := ChangeBlockers(context.Background(), e.repo, tc.task, memParent, tc.add, tc.remove)
			switch {
			case tc.says != "":
				refusedWith(t, err, tc.says, tc.conflict)
			case !errors.Is(err, tc.stored):
				t.Errorf("got %v, want %v", err, tc.stored)
			}
		})
	}
}

func TestCheckRepeats(t *testing.T) {
	boom := errors.New("boom")
	other := []model.Task{{ID: 2}}
	for _, tc := range []struct {
		name              string
		blockedBy, blocks []model.Task
		err               error
		says              string
	}{
		{name: "linked to none"},
		{name: "waits", blockedBy: other, says: "remove its blockers first"},
		{name: "waited on", blocks: other, says: "it would never complete"},
		{name: "unread", err: boom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			e.repo.EXPECT().ListTaskBlockers(gomock.Any(), memUser, int64(101)).Return(tc.blockedBy, tc.blocks, tc.err)
			err := CheckRepeats(context.Background(), e.repo, entity.Task{ID: 101, UserID: memUser})
			if tc.says != "" {
				refusedWith(t, err, tc.says, true)
			} else if !errors.Is(err, tc.err) {
				t.Errorf("got %v, want %v", err, tc.err)
			}
		})
	}
}

func TestIsHeldAndTheReadyList(t *testing.T) {
	e := newEnv(t, model.Workspace{})
	ctx, boom := context.Background(), errors.New("boom")
	for _, tc := range []struct {
		open map[int64]int
		err  error
		held bool
	}{{open: map[int64]int{7: 2}, held: true}, {open: map[int64]int{}}, {err: boom}} {
		e.repo.EXPECT().CountOpenBlockers(ctx, []int64{7}).Return(tc.open, tc.err)
		if held, err := e.c.IsHeld(ctx, 7); held != tc.held || !errors.Is(err, tc.err) {
			t.Errorf("open %v, %v: held %v, %v", tc.open, tc.err, held, err)
		}
	}
	if !e.c.filter(entity.AgentTaskFilter{Ready: true}).Ready || e.c.filter(entity.AgentTaskFilter{}).Ready {
		t.Error("the queue's Ready is not the repository's")
	}
}

func TestAnAgentsBlockers(t *testing.T) {
	ctx, boom := context.Background(), errors.New("boom")
	task := model.Task{ID: 101, UserID: memUser, WorkspaceID: memParent, Status: "notstarted"}
	mine := []model.Task{{ID: 1, WorkspaceID: memParent, Status: "ongoing"}}

	t.Run("changed", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(task, nil)
		e.repo.EXPECT().ListTaskRows(gomock.Any(), memUser, []int64{1}).Return(mine, nil)
		e.repo.EXPECT().ChangeTaskBlockers(gomock.Any(), gomock.Any(), []int64{1}, []int64{2}, int64(MaxBlockers)).Return(nil)
		e.repo.EXPECT().ListTaskBlockers(gomock.Any(), memUser, int64(101)).Return(mine, nil, nil)
		got, err := e.c.UpdateBlockerTaskIDs(ctx, 101, []int64{1}, []int64{2})
		if err != nil || len(got) != 1 || got[0].TaskID != 1 || got[0].Status != "ongoing" {
			t.Errorf("answered %+v, %v", got, err)
		}
		if ev := *e.events; len(ev) != 1 || ev[0].Action != entity.ActionTaskBlockersUpdate || ev[0].ResourceID != 101 || ev[0].WorkspaceID != memParent || ev[0].Actor != entity.ActorAgent || ev[0].Origin != entity.OriginMCP {
			t.Errorf("published %+v", ev)
		}
	})
	t.Run("another workspace's task", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		other := task
		other.WorkspaceID++
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(other, nil)
		if _, err := e.c.UpdateBlockerTaskIDs(ctx, 101, []int64{1}, nil); err == nil || !strings.Contains(err.Error(), "is not in this workspace") {
			t.Errorf("answered %v", err)
		}
	})
	t.Run("another workspace's blocker", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(task, nil)
		e.repo.EXPECT().ListTaskRows(gomock.Any(), memUser, []int64{1}).Return([]model.Task{{ID: 1, WorkspaceID: memParent + 1}}, nil)
		_, err := e.c.UpdateBlockerTaskIDs(ctx, 101, []int64{1}, nil)
		refusedWith(t, err, "is not in this workspace", false)
		if len(*e.events) != 0 {
			t.Errorf("a refusal published %+v", *e.events)
		}
	})
	t.Run("on a create", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{}, nil)
		e.repo.EXPECT().ListTaskRows(gomock.Any(), memUser, []int64{1}).Return(mine, nil)
		e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
			if !slices.Equal(m.BlockerTaskIDs, []int64{1}) {
				t.Errorf("stored waiting on %v, want 1 once", m.BlockerTaskIDs)
			}
			return m, nil
		})
		if _, err := e.c.CreateTask(ctx, entity.Task{ID: 102, Assignee: "agent", UserID: memUser, WorkspaceID: memParent, Status: "notstarted", BlockerTaskIDs: []int64{1, 1}}); err != nil {
			t.Fatal(err)
		}
		if ev := *e.events; len(ev) != 2 || ev[0].Action != entity.ActionTaskCreate || ev[1].Action != entity.ActionTaskBlockersUpdate || ev[1].ResourceID != 102 {
			t.Errorf("published %+v", ev)
		}
	})
	t.Run("a create that is refused", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().ListTaskRows(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)
		if _, err := e.c.CreateTask(ctx, entity.Task{ID: 102, Assignee: "agent", UserID: memUser, Status: "notstarted", BlockerTaskIDs: []int64{1}}); !errors.Is(err, boom) || errors.As(err, &entity.MayBeStoredError{}) {
			t.Errorf("answered %v, want an error that says nothing was stored", err)
		}
	})
}
