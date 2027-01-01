// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

const (
	memUser   = int64(482467435371298817)
	memParent = int64(10)
	memFork   = int64(20)
)

var errRepo = errors.New("database unavailable")

type env struct {
	c      Controller
	repo   *mock_repository.MockRepository
	ids    *mock_idgen.MockService
	stream chan []byte
	// events are the CRUD events published, in order.
	events *[]entity.CRUDEvent
}

// actions are the actions of the CRUD events published, in order.
func (e env) actions() []entity.Action {
	var got []entity.Action
	for _, ev := range *e.events {
		got = append(got, ev.Action)
	}
	return got
}

func newEnv(t *testing.T, started model.Workspace) env {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	ids := mock_idgen.NewMockService(ctrl)
	ps := mock_pubsub.NewMockService(ctrl)
	events := &[]entity.CRUDEvent{}
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		if req.PubSubID != entity.PubSubTopicCRUD {
			t.Errorf("published on topic %d", req.PubSubID)
		}
		*events = append(*events, req.Event.(entity.CRUDEvent))
		return &pubsub.PublishResponse{}, nil
	})
	bus := eventbus.New()
	owner := monoflake.ID(memUser).String()
	return env{
		c:      New(Deps{Repo: repo, PubSub: ps, Bus: bus, IDs: ids}, memParent, owner, started),
		repo:   repo,
		ids:    ids,
		stream: bus.Subscribe(memParent, owner, owner),
		events: events,
	}
}

func assertNothingStreamed(t *testing.T, stream chan []byte) {
	t.Helper()
	select {
	case line := <-stream:
		t.Fatalf("unexpected event: %s", line)
	default:
	}
}

func equalActions(got, want []entity.Action) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func agentEvent(action entity.Action, resource entity.ResourceType, id int64) entity.CRUDEvent {
	return entity.CRUDEvent{Action: action, WorkspaceID: memParent, UserID: memUser, ResourceType: resource, ResourceID: id, Actor: entity.ActorAgent, Origin: entity.OriginMCP}
}

// A task an agent creates skips the CRUD controller, so it gets the
// workspace's defaults here, from the workspace as it is now, not as it was
// when the server started. Its body is stored as given: the notes go with the
// task only when the agent is handed it.
func TestCreateTaskReadsTheWorkspaceFresh(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent})
	ctx := context.Background()
	e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(model.Workspace{
		ID: memParent, SelfLearningLoopNote: "Save what you learned.", AllowAllCommands: true, ClearContextDefault: true,
	}, nil)
	e.repo.EXPECT().CreateTask(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
		if m.Body != "Do it." || m.Assignee != "agent" || m.AgentID != 3 || string(m.Attachments) != `[{"id":"a1","filename":"a.txt","mimeType":"text/plain","data":""}]` {
			t.Errorf("stored %+v, want the task as given", m)
		}
		if !m.AllowAllCommands || !m.ClearContext {
			t.Errorf("stored allowAll=%v clearContext=%v, want the workspace's current defaults", m.AllowAllCommands, m.ClearContext)
		}
		m.ID = 101
		return m, nil
	})

	got, err := e.c.CreateTask(ctx, entity.Task{Assignee: "agent", Body: "Do it.", ChosenAgentID: 3,
		Attachments: []entity.Attachment{{ID: "a1", Filename: "a.txt", MimeType: "text/plain"}}})
	if err != nil || got.ID != 101 || got.Body != "Do it." || got.ChosenAgentID != 3 || len(got.Attachments) != 1 {
		t.Fatalf("created %+v, %v", got, err)
	}
	if want := []entity.CRUDEvent{agentEvent(entity.ActionTaskCreate, entity.ResourceTask, 101)}; len(*e.events) != 1 || (*e.events)[0] != want[0] {
		t.Errorf("published %+v, want %+v", *e.events, want)
	}
}

// A failed read is no reason to refuse the task: the copy read when the server
// started is used instead, and an explicit clean-context request is kept.
func TestCreateTaskFallsBackWhenTheWorkspaceCannotBeRead(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent, AllowAllCommands: true})
	ctx := context.Background()
	e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(model.Workspace{}, errRepo)
	e.repo.EXPECT().CreateTask(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
		if !m.AllowAllCommands || !m.ClearContext {
			t.Errorf("stored allowAll=%v clearContext=%v, want the startup copy's and the explicit request", m.AllowAllCommands, m.ClearContext)
		}
		return m, nil
	})
	if _, err := e.c.CreateTask(ctx, entity.Task{Assignee: "agent", Body: "Do it.", ClearContext: true}); err != nil {
		t.Fatal(err)
	}
}

func TestCreateTaskAnnouncesNothingItDidNotStore(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent})
	ctx := context.Background()
	e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(model.Workspace{ID: memParent}, nil)
	e.repo.EXPECT().CreateTask(ctx, gomock.Any()).Return(model.Task{}, errRepo)
	e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(0), memUser).Return(base.ErrNotFound)
	if _, err := e.c.CreateTask(ctx, entity.Task{Assignee: "agent", Body: "Do it."}); err != errRepo {
		t.Errorf("err = %v, want %v", err, errRepo)
	}
	if len(*e.events) != 0 {
		t.Errorf("published %+v, want nothing", *e.events)
	}
}

// A task the agent reads, and the next one it is handed, are the workspace
// owner's, with their threads.
func TestGetTaskAndNextTask(t *testing.T) {
	e := newEnv(t, model.Workspace{})
	ctx := context.Background()
	stored := model.Task{ID: 101, AgentID: 3, Messages: []model.Message{{ID: 7, Text: "hi"}}}
	gomock.InOrder(
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(stored, nil),
		e.repo.EXPECT().GetTask(ctx, memParent, int64(102), memUser).Return(model.Task{}, errRepo),
		e.repo.EXPECT().GetNextTask(ctx, memParent, memUser, []int64{0}).Return(stored, nil),
		e.repo.EXPECT().GetNextTask(ctx, memParent, memUser, []int64{0}).Return(model.Task{}, base.ErrNotFound),
	)
	if got, err := e.c.GetTask(ctx, 101); err != nil || got.ID != 101 || got.ChosenAgentID != 3 || len(got.Messages) != 1 || got.Messages[0].Text != "hi" {
		t.Errorf("got %+v, %v", got, err)
	}
	e.repo.EXPECT().GetTaskRow(ctx, memParent, int64(101), memUser).Return(model.Task{ID: 101, AllowAllCommands: true}, nil)
	if got, err := e.c.GetTaskRow(ctx, 101); err != nil || got.ID != 101 || !got.AllowAllCommands {
		t.Errorf("GetTaskRow = %+v, %v", got, err)
	}
	if _, err := e.c.GetTask(ctx, 102); err != errRepo {
		t.Errorf("err = %v, want %v", err, errRepo)
	}
	if got, err := e.c.NextTask(ctx, nil); err != nil || got.ID != 101 || len(got.Messages) != 1 {
		t.Errorf("next %+v, %v", got, err)
	}
	if _, err := e.c.NextTask(ctx, nil); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
}

// The server's task listing and count are the workspace owner's, filtered
// as it asks: the lanes count only the agents' tasks.
func TestListAndCountTasksAsTheServerAsks(t *testing.T) {
	e := newEnv(t, model.Workspace{})
	ctx := context.Background()
	asked := base.TaskFilter{WorkspaceID: memParent, Status: []string{"ongoing"}, Assignee: "agent", Limit: 2}
	filter := entity.AgentTaskFilter{Status: []string{"ongoing"}, Assignee: "agent", Limit: 2}
	gomock.InOrder(
		e.repo.EXPECT().ListTasks(ctx, asked, memUser).Return([]model.Task{{ID: 9, AgentID: 3}}, nil),
		e.repo.EXPECT().ListTasks(ctx, asked, memUser).Return(nil, errRepo),
		e.repo.EXPECT().CountTasks(ctx, asked, memUser).Return(int64(4), nil),
	)
	got, err := e.c.ListTasks(ctx, filter)
	if err != nil || len(got) != 1 || got[0].ID != 9 || got[0].ChosenAgentID != 3 {
		t.Errorf("listed %+v, %v; want task 9, on agent 3", got, err)
	}
	if got, err := e.c.ListTasks(ctx, filter); got != nil || err != errRepo {
		t.Errorf("a failed listing gave %+v, %v; want none and the error", got, err)
	}
	if n, err := e.c.CountTasks(ctx, filter); n != 4 || err != nil {
		t.Errorf("counted %d, %v; want 4", n, err)
	}
}

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

// The database only checks that a task exists, so this read is what stops one
// workspace's agent writing into a task that belongs to another workspace, or
// to somebody else.
func TestTaskRefusesATaskFromElsewhere(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}); err != nil {
		t.Fatal(err)
	}
	const otherUser = memUser + 1
	for _, task := range []model.Task{
		{ID: 101, WorkspaceID: memParent, UserID: memUser, Title: "mine", Status: "ongoing"},
		{ID: 102, WorkspaceID: memFork, UserID: memUser, Title: "my other workspace", Status: "ongoing"},
		{ID: 103, WorkspaceID: memParent, UserID: otherUser, Title: "somebody else's", Status: "ongoing"},
	} {
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	c := New(Deps{Repo: base.New(sqliteConn{db: db})}, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	ctx := context.Background()

	got, err := c.task(ctx, 101)
	if err != nil || got.Title != "mine" {
		t.Fatalf("own task: %+v, %v", got, err)
	}
	for _, id := range []int64{102, 103, 999} {
		_, err := c.task(ctx, id)
		want := "task " + monoflake.ID(id).String() + " is not in this workspace"
		if err == nil || err.Error() != want {
			t.Errorf("task %d: err = %v, want %q", id, err, want)
		}
	}
}

func TestTaskReportsStorageFailures(t *testing.T) {
	e := newEnv(t, model.Workspace{})
	e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(model.Task{}, errRepo)
	if _, err := e.c.task(context.Background(), 101); err != errRepo {
		t.Errorf("err = %v, want %v", err, errRepo)
	}
}

// An agent's status change reads and saves the task row only, and announces
// the change; a completion is announced as one too.
func TestSetStatus(t *testing.T) {
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing", AgentID: 3}

	for _, tc := range []struct {
		status string
		want   []entity.Action
	}{
		{"completed", []entity.Action{entity.ActionTaskComplete, entity.ActionTaskUpdate}},
		{"blocked", []entity.Action{entity.ActionTaskUpdate}},
	} {
		t.Run(tc.status, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
			e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
				// The change is put down to the agent's workspace.
				if by := entity.GetAgentWorkspace(ctx); by != memParent {
					t.Errorf("changed as workspace %d, want %d", by, memParent)
				}
				m.StatusChanged = true
				return m, nil
			})
			got, err := e.c.SetStatus(context.Background(), 101, tc.status)
			if err != nil || got.Status != tc.status || got.ChosenAgentID != 3 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if !equalActions(e.actions(), tc.want) {
				t.Errorf("published %v, want %v", e.actions(), tc.want)
			}
			for _, ev := range *e.events {
				want := agentEvent(ev.Action, entity.ResourceTask, 101)
				want.StatusChanged = true
				if ev != want {
					t.Errorf("published %+v, want it put down to the agent, the status changed", ev)
				}
			}
		})
	}

	t.Run("says which permission cards it closed", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
		e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			m.ClosedCards = []int64{7, 8}
			return m, nil
		})
		if _, err := e.c.SetStatus(context.Background(), 101, "completed"); err != nil {
			t.Fatal(err)
		}
		want := []entity.CRUDEvent{agentEvent(entity.ActionMessageUpdate, entity.ResourceMessage, 7), agentEvent(entity.ActionMessageUpdate, entity.ResourceMessage, 8)}
		if got := (*e.events)[len(*e.events)-2:]; !slices.Equal(got, want) {
			t.Errorf("published %+v, want %+v last", got, want)
		}
	})

	t.Run("unchanged", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
		got, err := e.c.SetStatus(context.Background(), 101, "ongoing")
		if err != nil || got.ID != 101 || len(*e.events) != 0 {
			t.Fatalf("got %+v, %v, published %v", got, err, e.actions())
		}
	})

	t.Run("not read", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(model.Task{}, errRepo)
		if _, err := e.c.SetStatus(context.Background(), 101, "completed"); err != errRepo {
			t.Errorf("err = %v, want %v", err, errRepo)
		}
	})

	t.Run("not saved", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
		e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, errRepo)
		if _, err := e.c.SetStatus(context.Background(), 101, "completed"); err != errRepo || len(*e.events) != 0 {
			t.Errorf("err = %v, published %v; want %v and nothing", err, e.actions(), errRepo)
		}
	})
}

// An agent replaces a not started task's body, and that alone: the row's
// other fields are saved untouched and the change is put down to the agent.
// A started task, or one from elsewhere, keeps its body.
func TestUpdateBody(t *testing.T) {
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "notstarted", Title: "Release", Body: "old"}

	t.Run("not started", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
		e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Body").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
			if by := entity.GetAgentWorkspace(ctx); by != memParent {
				t.Errorf("changed as workspace %d, want %d", by, memParent)
			}
			return m, nil
		})
		got, err := e.c.UpdateBody(context.Background(), 101, "new")
		if err != nil || got.Body != "new" || got.Title != "Release" || got.Status != "notstarted" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if len(*e.events) != 1 || (*e.events)[0] != agentEvent(entity.ActionTaskUpdate, entity.ResourceTask, 101) {
			t.Errorf("published %+v, want one task update put down to the agent", *e.events)
		}
	})

	for _, status := range []string{"ongoing", "blocked", "completed", "rejected", "cron"} {
		t.Run(status, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			started := row
			started.Status = status
			e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(started, nil)
			_, err := e.c.UpdateBody(context.Background(), 101, "new")
			want := "only a not started task's body can be changed; this one is " + status
			if !errors.Is(err, entity.ErrTaskStarted) || err.Error() != want || len(*e.events) != 0 {
				t.Errorf("err = %v, published %v; want %q and nothing", err, e.actions(), want)
			}
		})
	}

	t.Run("elsewhere", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		other := row
		other.WorkspaceID = memFork
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(other, nil)
		_, err := e.c.UpdateBody(context.Background(), 101, "new")
		if want := "task " + monoflake.ID(101).String() + " is not in this workspace"; err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	})

	t.Run("not saved", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
		e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Body").Return(model.Task{}, errRepo)
		if _, err := e.c.UpdateBody(context.Background(), 101, "new"); err != errRepo || len(*e.events) != 0 {
			t.Errorf("err = %v, published %v; want %v and nothing", err, e.actions(), errRepo)
		}
	})
}

type fakeWriters struct {
	named map[int64]entity.TaskAgent
	err   error
}

func (f fakeWriters) MessageWriters(context.Context, []model.Message) (map[int64]entity.TaskAgent, error) {
	return f.named, f.err
}

// Each reply's view is named for what wrote it; a failed lookup, or none to
// ask, leaves the names out.
func TestNameMessages(t *testing.T) {
	ctx := context.Background()
	msgs := []model.Message{{ID: 1}, {ID: 2}}
	fresh := func() []view.Message { return []view.Message{{ID: "1"}, {ID: "2"}} }

	views := fresh()
	NameMessages(ctx, fakeWriters{named: map[int64]entity.TaskAgent{2: {Name: "claude-code", Model: "opus", Effort: "high"}}}, msgs, views)
	if views[0].Agent != "" || views[1].Agent != "claude-code" || views[1].AgentModel != "opus" || views[1].AgentEffort != "high" {
		t.Errorf("named %+v", views)
	}
	for _, w := range []Writers{nil, fakeWriters{err: errRepo}} {
		views := fresh()
		NameMessages(ctx, w, msgs, views)
		if views[0].Agent != "" || views[1].Agent != "" {
			t.Errorf("with %v named %+v, want nothing", w, views)
		}
	}
}

func TestInHand(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent})
	asked, back := time.Now(), time.Now().Add(-time.Hour)
	since := asked.Add(-time.Minute)
	row := base.TaskInHand{ID: 1, WorkspaceID: 2, AgentID: 3, Status: "blocked", Assignee: "agent", AllowAllCommands: true, UpdatedAt: since, GivenBackAt: &back, TakenUp: true, StartedSince: true}
	e.repo.EXPECT().ListTasksInHand(gomock.Any(), e.c.workspaceID, e.c.uid(), []int64{3}, since, asked).Return([]base.TaskInHand{row}, nil)
	want := entity.TaskInHand{TakenUp: true, StartedSince: true, Task: entity.Task{ID: 1, WorkspaceID: 2, ChosenAgentID: 3, Status: "blocked", Assignee: "agent", AllowAllCommands: true, UpdatedAt: since, GivenBackAt: &back}}
	if got, err := e.c.InHand(context.Background(), []int64{3}, since, asked); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("in hand %+v, %v; want %+v", got, err, want)
	}
	e.repo.EXPECT().ListTasksInHand(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errRepo)
	if _, err := e.c.InHand(context.Background(), nil, since, asked); !errors.Is(err, errRepo) {
		t.Errorf("err %v, want the repository's", err)
	}
}

func TestClosings(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent})
	at := time.Now()
	rows := []model.TaskStateTransition{{ToState: model.TaskStateOngoing, CreatedAt: at}, {ToState: model.TaskStateCompleted, CreatedAt: at}, {ToState: model.TaskStateOngoing, CreatedAt: at.Add(time.Minute)}, {ToState: model.TaskStateRejected, CreatedAt: at.Add(time.Hour)}}
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(7)).Return(rows, nil).Times(2)
	if n, err := e.c.Closings(context.Background(), 7, at); n != 1 || err != nil {
		t.Fatalf("closed %d times since, %v, want 1", n, err)
	}
	if n, err := e.c.Closings(context.Background(), 7, time.Time{}); n != 2 || err != nil {
		t.Fatalf("closed %d times, %v, want 2", n, err)
	}
}

// An agent's status change takes only the states a task can hold, as written,
// and never one off a scheduled task; each is refused in the web's words.
func TestSetStatusRefusesWhatTheWebRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		from, to string
		want     error
		says     string
	}{
		// The refusal says what to send instead.
		"another word":   {"ongoing", "in_progress", entity.ErrInvalidTaskStatus, "invalid task status: in_progress. Use ongoing, blocked, completed, rejected or notstarted"},
		"done":           {"ongoing", "done", entity.ErrInvalidTaskStatus, "invalid task status: done. Use ongoing, blocked, completed, rejected or notstarted"},
		"unknown as is":  {"banana", "banana", entity.ErrInvalidTaskStatus, "invalid task status: banana. Use ongoing, blocked, completed, rejected or notstarted"},
		"scheduled":      {"cron", "completed", entity.ErrTaskScheduled, "cannot update status of a chronic task template; it must remain in 'cron' state"},
		"to scheduled":   {"ongoing", "cron", entity.ErrInvalidTaskStatus, "invalid task status: cron. Use ongoing, blocked, completed, rejected or notstarted"},
		"scheduled cron": {"cron", "cron", entity.ErrTaskScheduled, "cannot update status of a chronic task template; it must remain in 'cron' state"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).
				Return(model.Task{ID: 101, Status: tc.from}, nil)
			_, err := e.c.SetStatus(context.Background(), 101, tc.to)
			if !errors.Is(err, tc.want) || err.Error() != tc.says {
				t.Errorf("got %v, want %q", err, tc.says)
			}
			if len(*e.events) != 0 {
				t.Errorf("announced %v", e.actions())
			}
		})
	}
}

// A status that differs only in capitals is plain: it is stored as the status
// it names.
func TestSetStatusTakesAStatusInAnyCase(t *testing.T) {
	for sent, stored := range map[string]string{"Completed": "completed", "ONGOING": "ongoing", "NotStarted": "notstarted"} {
		e := newEnv(t, model.Workspace{})
		e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(model.Task{ID: 101, Status: "blocked"}, nil)
		e.repo.EXPECT().UpdateTaskByAgent(gomock.Any(), gomock.Any(), "Status").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			return m, nil
		})
		if got, err := e.c.SetStatus(context.Background(), 101, sent); err != nil || got.Status != stored {
			t.Errorf("%s: %q, %v", sent, got.Status, err)
		}
	}
	// The status it has, in capitals, is no change.
	e := newEnv(t, model.Workspace{})
	e.repo.EXPECT().GetTaskRow(gomock.Any(), memParent, int64(101), memUser).Return(model.Task{ID: 101, Status: "ongoing"}, nil)
	if got, err := e.c.SetStatus(context.Background(), 101, "Ongoing"); err != nil || got.Status != "ongoing" {
		t.Errorf("unchanged: %q, %v", got.Status, err)
	}
}

// A task is for the agent or the human; nobody else is taken.
func TestCreateTaskChecksWhoItIsFor(t *testing.T) {
	for _, assignee := range []string{"", "bob", "Human", "AGENT"} {
		e := newEnv(t, model.Workspace{})
		_, err := e.c.CreateTask(context.Background(), entity.Task{ID: 101, Assignee: assignee})
		if !errors.Is(err, entity.ErrInvalidAssignee) {
			t.Errorf("%q: %v", assignee, err)
		}
	}
}

// A create that failed may have stored the row all the same: the caller is
// told which, so it keeps the files the row names.
func TestCreateTaskSaysWhenTheTaskMayBeThere(t *testing.T) {
	for name, tc := range map[string]struct {
		lookup error
		maybe  bool
	}{
		"not there": {base.ErrNotFound, false},
		"there":     {nil, true},
		"unknown":   {errRepo, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, model.Workspace{})
			e.repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(model.Workspace{}, nil)
			e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(model.Task{}, errRepo)
			e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(101), memUser).Return(tc.lookup)
			_, err := e.c.CreateTask(context.Background(), entity.Task{ID: 101, Assignee: "agent"})
			if !errors.Is(err, errRepo) || errors.As(err, &entity.MayBeStoredError{}) != tc.maybe {
				t.Errorf("got %v", err)
			}
		})
	}
}

// A task blocked after a denial is announced as the agent's change; one that
// was not to be blocked is not.
func TestBlockAfterDeny(t *testing.T) {
	ctx := context.Background()
	since := time.Now()
	e := newEnv(t, model.Workspace{ID: memParent})
	row := model.Task{ID: 5, WorkspaceID: memParent, Status: "blocked", StatusChanged: true}
	gomock.InOrder(
		e.repo.EXPECT().BlockUntouchedTask(gomock.Any(), memParent, int64(5), memUser, since, []int64{7}).Return(row, true, nil),
		e.repo.EXPECT().BlockUntouchedTask(gomock.Any(), memParent, int64(5), memUser, since, []int64{7}).Return(model.Task{}, false, errRepo),
	)
	if blocked, err := e.c.BlockAfterDeny(ctx, 5, since, []int64{7}); !blocked || err != nil {
		t.Fatalf("blocked %v, %v", blocked, err)
	}
	if blocked, err := e.c.BlockAfterDeny(ctx, 5, since, []int64{7}); blocked || !errors.Is(err, errRepo) {
		t.Fatalf("blocked %v, %v", blocked, err)
	}
	if got := e.actions(); !equalActions(got, []entity.Action{entity.ActionTaskUpdate}) {
		t.Errorf("announced %v", got)
	}
}

func TestEmptyMessageFieldIsTheWorkspaces(t *testing.T) {
	e := newEnv(t, model.Workspace{ID: memParent})
	e.repo.EXPECT().EmptyMessageField(gomock.Any(), memParent, int64(5), memUser, int64(7), "deniedCommand").Return(errRepo)
	if err := e.c.EmptyMessageField(context.Background(), 5, 7, "deniedCommand"); !errors.Is(err, errRepo) {
		t.Fatalf("err = %v", err)
	}
}

// The note of a turn ended on a denial starts nothing: its task may have been
// handed to another agent meanwhile, which is still to be offered it.
func TestADenialNoteStartsNothing(t *testing.T) {
	ctx := context.Background()
	repo := newEnv(t, model.Workspace{ID: memParent})
	row := model.Task{ID: 5, WorkspaceID: memParent, UserID: memUser, Status: "notstarted", Assignee: "agent"}
	repo.repo.EXPECT().SystemGetTask(gomock.Any(), int64(5)).Return(row, nil)
	repo.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(5), memUser).Return(row, nil).AnyTimes()
	repo.ids.EXPECT().NextID().Return(int64(9)).AnyTimes()
	repo.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	repo.repo.EXPECT().SystemGetWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{ID: memParent}, nil).AnyTimes()
	if _, err := repo.c.Reply(ctx, monoflake.ID(5).String(), "note", nil, map[string]any{"deniedCommand": "rm"}); err != nil {
		t.Fatal(err)
	}
}
