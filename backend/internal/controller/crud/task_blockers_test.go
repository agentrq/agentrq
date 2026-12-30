// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// unreadLinks is a repository whose reads of links fail with err, when set.
type unreadLinks struct {
	base.Repository
	err error
}

func (r *unreadLinks) CountOpenBlockers(ctx context.Context, ids []int64) (map[int64]int, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.Repository.CountOpenBlockers(ctx, ids)
}

func (r *unreadLinks) ListTaskBlockers(ctx context.Context, userID, taskID int64) ([]model.Task, []model.Task, error) {
	if r.err != nil {
		return nil, nil, r.err
	}
	return r.Repository.ListTaskBlockers(ctx, userID, taskID)
}

func (r *unreadLinks) ListWaitingTasks(ctx context.Context, blockerID int64) ([]model.Task, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.Repository.ListWaitingTasks(ctx, blockerID)
}

type blockerEnv struct {
	c      Controller
	db     *gorm.DB
	repo   *unreadLinks
	events []entity.CRUDEvent
}

// newBlockerEnv is a controller over a real database: workspace 1 has tasks
// 10, ongoing, and 11, not started; workspace 2 has 20, ongoing.
func newBlockerEnv(t *testing.T) *blockerEnv {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "agentrq.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	other := activeWorkspace()
	other.ID = 2
	mine := activeWorkspace()
	err = errors.Join(db.AutoMigrate(model.Migrated()...), db.Create(&mine).Error, db.Create(&other).Error)
	for _, m := range []model.Task{
		{ID: 10, WorkspaceID: 1, Status: "ongoing", Title: "ten"},
		{ID: 11, WorkspaceID: 1, Status: "notstarted", Title: "eleven"},
		{ID: 20, WorkspaceID: 2, Status: "ongoing", Title: "twenty"},
	} {
		m.UserID, m.Assignee = testUserID, "agent"
		err = errors.Join(err, db.Create(&m).Error)
	}
	if err != nil {
		t.Fatal(err)
	}
	e := &blockerEnv{db: db, repo: &unreadLinks{Repository: base.New(gormConn{db: db})}}
	mocks := gomock.NewController(t)
	ps := mock_pubsub.NewMockService(mocks)
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, rq pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		if ev, ok := rq.Event.(entity.CRUDEvent); ok {
			e.events = append(e.events, ev)
		}
		return &pubsub.PublishResponse{}, nil
	}).AnyTimes()
	ids := mock_idgen.NewMockService(mocks)
	next := int64(1000)
	ids.EXPECT().NextID().DoAndReturn(func() int64 { next++; return next }).AnyTimes()
	e.c = New(Params{Repository: e.repo, PubSub: ps, IDGen: ids})
	return e
}

func (e *blockerEnv) create(t *testing.T, task entity.Task) (*entity.CreateTaskResponse, error) {
	t.Helper()
	task.WorkspaceID, task.CreatedBy, task.Assignee, task.Title = 1, "human", "agent", "new"
	return e.c.CreateTask(context.Background(), entity.CreateTaskRequest{Task: task, UserID: testUserIDStr})
}

func (e *blockerEnv) update(add, remove []int64) (*entity.UpdateBlockerTaskIDsResponse, error) {
	return e.c.UpdateBlockerTaskIDs(context.Background(), entity.UpdateBlockerTaskIDsRequest{WorkspaceID: 1, TaskID: 11, UserID: testUserIDStr, AddTaskIDs: add, RemoveTaskIDs: remove})
}

func (e *blockerEnv) blockerEvents() (tasks []int64) {
	for _, ev := range e.events {
		if ev.Action == entity.ActionTaskBlockersUpdate {
			tasks = append(tasks, ev.ResourceID)
		}
	}
	return tasks
}

func waitingOn(t entity.Task) int {
	if t.WaitingOn == nil {
		return -1
	}
	return *t.WaitingOn
}

func blockerIDs(bs []entity.TaskBlocker) []int64 {
	ids := []int64{}
	for _, b := range bs {
		ids = append(ids, b.TaskID)
	}
	return ids
}

func TestATaskIsCreatedWaitingOnOthers(t *testing.T) {
	e := newBlockerEnv(t)
	rs, err := e.create(t, entity.Task{BlockerTaskIDs: []int64{10, 20, 10}})
	if err != nil || waitingOn(rs.Task) != 2 {
		t.Fatalf("created %+v, %v; want it waiting on 2", rs, err)
	}
	if got := e.blockerEvents(); !slices.Equal(got, []int64{rs.Task.ID}) {
		t.Errorf("counted for tasks %v, want the new one, once", got)
	}
	got, err := e.c.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: rs.Task.ID, UserID: testUserIDStr})
	if err != nil || waitingOn(got.Task) != 2 || !slices.Equal(blockerIDs(got.BlockedBy), []int64{10, 20}) || len(got.Blocks) != 0 {
		t.Errorf("read %+v, %v", got, err)
	}
	if b := got.BlockedBy[1]; b != (entity.TaskBlocker{TaskID: 20, WorkspaceID: 2, Title: "twenty", Status: "ongoing"}) {
		t.Errorf("a blocker reads %+v", b)
	}
	if got, err := e.c.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err != nil || !slices.Equal(blockerIDs(got.Blocks), []int64{rs.Task.ID}) {
		t.Errorf("the blocker blocks %+v, %v", got, err)
	}

	// Only a task not started is counted: nothing holds another.
	list, err := e.c.ListTasks(context.Background(), entity.ListTasksRequest{WorkspaceID: 1, UserID: testUserIDStr})
	counts := map[int64]int{}
	for _, task := range list.Tasks {
		counts[task.ID] = waitingOn(task)
	}
	if err != nil || counts[rs.Task.ID] != 2 || counts[11] != 0 || counts[10] != -1 {
		t.Errorf("listed waiting on %v, %v; want 2, 0 and not counted", counts, err)
	}

	if rs, err := e.create(t, entity.Task{}); err != nil || waitingOn(rs.Task) != 0 || len(e.blockerEvents()) != 1 {
		t.Errorf("one that waits on none: %+v, %v", rs, err)
	}
}

func TestATaskIsNotCreatedWaitingOnWhatItCannot(t *testing.T) {
	e := newBlockerEnv(t)
	for name, task := range map[string]entity.Task{
		"an unknown task": {BlockerTaskIDs: []int64{99}},
		"as ongoing":      {Status: "ongoing", BlockerTaskIDs: []int64{10}},
		"repeating":       {CronSchedule: "0 9 * * *", BlockerTaskIDs: []int64{10}},
	} {
		if rs, err := e.create(t, task); err == nil {
			t.Errorf("%s: created %+v", name, rs)
		}
	}
	var n int64
	if err := e.db.Model(&model.Task{}).Count(&n).Error; err != nil || n != 3 || len(e.events) != 0 {
		t.Errorf("%d tasks, %v, and events %v; want nothing made", n, err, e.events)
	}
}

// The task is made: that its count could not be read does not fail it.
func TestACreateWhoseCountFailsSaysAllHoldIt(t *testing.T) {
	e := newBlockerEnv(t)
	e.repo.err = errors.New("boom")
	if rs, err := e.create(t, entity.Task{BlockerTaskIDs: []int64{10, 20}}); err != nil || waitingOn(rs.Task) != 2 {
		t.Errorf("created %+v, %v; want it waiting on 2", rs, err)
	}
}

func TestUpdateBlockerTaskIDs(t *testing.T) {
	e := newBlockerEnv(t)
	rs, err := e.update([]int64{10, 20}, nil)
	if err != nil || waitingOn(rs.Task) != 2 || !slices.Equal(blockerIDs(rs.BlockedBy), []int64{10, 20}) {
		t.Fatalf("added: %+v, %v", rs, err)
	}
	if ev := e.events; len(ev) != 1 || ev[0].Action != entity.ActionTaskBlockersUpdate || ev[0].ResourceID != 11 || ev[0].WorkspaceID != 1 || ev[0].Actor != entity.ActorHuman {
		t.Errorf("published %+v, want one task_blockers_update of task 11", ev)
	}
	if err := e.db.Model(&model.Task{}).Where("id = ?", 20).Update("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	rs, err = e.update(nil, []int64{10})
	if err != nil || waitingOn(rs.Task) != 0 || !slices.Equal(blockerIDs(rs.BlockedBy), []int64{20}) {
		t.Errorf("removed: %+v, %v; want it waiting on the completed 20 alone", rs, err)
	}

	for name, rq := range map[string]entity.UpdateBlockerTaskIDsRequest{
		"another workspace's task": {WorkspaceID: 2, TaskID: 11, UserID: testUserIDStr, AddTaskIDs: []int64{10}},
		"no such workspace":        {WorkspaceID: 9, TaskID: 11, UserID: testUserIDStr, AddTaskIDs: []int64{10}},
		"another account's":        {WorkspaceID: 1, TaskID: 11, UserID: monoflake.ID(7).String(), AddTaskIDs: []int64{10}},
	} {
		if _, err := e.c.UpdateBlockerTaskIDs(context.Background(), rq); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	var refused *entity.TaskBlockerError
	if _, err := e.update([]int64{11}, nil); !errors.As(err, &refused) || !refused.Conflict {
		t.Errorf("itself: %v, want a conflict", err)
	}
	if len(e.events) != 2 {
		t.Errorf("a refused change published: %+v", e.events)
	}
}

func TestUnreadLinksFailTheRead(t *testing.T) {
	e := newBlockerEnv(t)
	boom := errors.New("boom")
	e.repo.err = boom
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"get": func() error {
			_, err := e.c.GetTask(ctx, entity.GetTaskRequest{WorkspaceID: 1, TaskID: 11, UserID: testUserIDStr})
			return err
		},
		"list": func() error {
			_, err := e.c.ListTasks(ctx, entity.ListTasksRequest{WorkspaceID: 1, UserID: testUserIDStr})
			return err
		},
		"edit": func() error { _, err := e.update([]int64{10}, nil); return err },
	} {
		if err := call(); !errors.Is(err, boom) {
			t.Errorf("%s: %v, want its error", name, err)
		}
	}
}

// Each run of a repeating task is a task of its own, which would have none of
// the links.
func TestALinkedTaskIsNotMadeARepeatingOne(t *testing.T) {
	e := newBlockerEnv(t)
	schedule := func(cron string) error {
		_, err := e.c.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{WorkspaceID: 1, TaskID: 11, UserID: testUserIDStr,
			CronSchedule: cron, Keep: entity.KeptSchedule{Title: true, Body: true}, KeepRunSettings: true})
		return err
	}
	if _, err := e.update([]int64{10}, nil); err != nil {
		t.Fatal(err)
	}
	if err := schedule("0 9 * * *"); err == nil || !strings.Contains(err.Error(), "cannot repeat") {
		t.Errorf("repeating: %v, want it refused", err)
	}
	if err := schedule("0 9 1 1 *"); err != nil {
		t.Errorf("once: %v, want it allowed", err)
	}
	if _, err := e.update(nil, []int64{10}); err != nil {
		t.Errorf("the links of a one-time schedule: %v, want them changed", err)
	}
	if err := schedule("0 9 * * *"); err != nil {
		t.Errorf("with no link left: %v, want it allowed", err)
	}
}

// Started again, a paused task says what it still waits on.
func TestStartedPausedTasksSayWhatTheyWaitOn(t *testing.T) {
	for _, unread := range []error{nil, errors.New("boom")} {
		e := newBlockerEnv(t)
		if _, err := e.update([]int64{10}, nil); err != nil {
			t.Fatal(err)
		}
		if err := e.db.Model(&model.Task{}).Where("id = ?", 11).Update("status", "paused").Error; err != nil {
			t.Fatal(err)
		}
		e.repo.err = unread
		rs, err := e.c.StartPausedTasks(context.Background(), entity.StartPausedTasksRequest{TaskIDs: []int64{11}, UserID: testUserIDStr, PersonID: testUserIDStr})
		if err != nil || len(rs.Tasks) != 1 {
			t.Fatalf("started %+v, %v", rs, err)
		}
		if got := rs.Tasks[0]; got.Held() != (unread == nil) {
			t.Errorf("unread %v: waiting on %d", unread, waitingOn(got))
		}
	}
}

// A deleted task holds nothing, and open pages hear of each that waited on it.
func TestDeletingABlockerTellsOfTheTasksThatWaitedOnIt(t *testing.T) {
	for _, unread := range []error{nil, errors.New("boom")} {
		e := newBlockerEnv(t)
		if _, err := e.update([]int64{10}, nil); err != nil {
			t.Fatal(err)
		}
		e.events, e.repo.err = nil, unread
		if _, err := e.c.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err != nil {
			t.Fatal(err)
		}
		var told []int64
		for _, ev := range e.events {
			if ev.Action == entity.ActionTaskUpdate && !ev.StatusChanged && ev.WorkspaceID == 1 && ev.UserID == testUserID {
				told = append(told, ev.ResourceID)
			}
		}
		if want := unread == nil; slices.Equal(told, []int64{11}) != want {
			t.Errorf("unread %v: told of %v, want task 11: %v", unread, told, want)
		}
		e.repo.err = nil
		if got, err := e.c.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 11, UserID: testUserIDStr}); err != nil || got.Task.Held() || len(got.BlockedBy) != 0 {
			t.Errorf("task 11 reads %+v, %v; want nothing holding it", got, err)
		}
	}
}
