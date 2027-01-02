// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_storage "github.com/agentrq/agentrq/backend/internal/service/mocks/storage"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
)

// overtaken is a repository where another change of the task gets in right
// after it is read, once.
type overtaken struct {
	base.Repository
	db   *gorm.DB
	with string
	once *sync.Once
}

func (o overtaken) GetTaskRow(ctx context.Context, workspaceID, taskID, userID int64) (model.Task, error) {
	m, err := o.Repository.GetTaskRow(ctx, workspaceID, taskID, userID)
	if o.with != "" {
		o.once.Do(func() { o.db.Model(&model.Task{}).Where("id = ?", taskID).Update("status", o.with) })
	}
	return m, err
}

// statusController is a controller over a real database holding a task, 10, of
// each status given and on from there; another change to "with" overtakes the
// first read.
func statusController(t *testing.T, with string, statuses ...string) (Controller, func(id int64) string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "agentrq.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.TaskBlocker{}, &model.Message{}, &model.ToolCall{}, &model.TaskStateTransition{}, &model.TaskLatency{}); err != nil {
		t.Fatal(err)
	}
	w := activeWorkspace()
	err = db.Create(&w).Error
	for i, s := range statuses {
		err = errors.Join(err, db.Create(&model.Task{ID: 10 + int64(i), WorkspaceID: 1, UserID: testUserID, Status: s, Assignee: "agent"}).Error)
	}
	if err != nil {
		t.Fatal(err)
	}
	mocks := gomock.NewController(t)
	ps := mock_pubsub.NewMockService(mocks)
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	ids := mock_idgen.NewMockService(mocks)
	next := int64(1000)
	ids.EXPECT().NextID().DoAndReturn(func() int64 { next++; return next }).AnyTimes()
	repo := overtaken{Repository: base.New(gormConn{db: db}), db: db, with: with, once: &sync.Once{}}
	return New(Params{Repository: repo, PubSub: ps, IDGen: ids}), func(id int64) string {
		var m model.Task
		if err := db.Where("id = ?", id).Take(&m).Error; err != nil {
			t.Fatal(err)
		}
		return m.Status
	}
}

// Each change counts from the status it was decided on. One overtaken by
// another reads the task again, and does what it would have done coming after.
func TestAnOvertakenChangeIsDecidedAgain(t *testing.T) {
	ctx := context.Background()
	set := func(to string) func(Controller) error {
		return func(c Controller) error {
			_, err := c.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, Status: to, UserID: testUserIDStr})
			return err
		}
	}
	edit := func(cron string, keep bool) func(Controller) error {
		return func(c Controller) error {
			_, err := c.UpdateScheduledTask(ctx, entity.UpdateScheduledTaskRequest{WorkspaceID: 1, TaskID: 10, Title: "so", CronSchedule: cron, Keep: entity.KeptSchedule{CronSchedule: keep}, KeepRunSettings: true, UserID: testUserIDStr})
			return err
		}
	}
	// A reply that puts a completed task back says so.
	reopens := func(c Controller) error {
		res, err := c.ReplyToTask(ctx, entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "so", UserID: testUserIDStr})
		if err == nil && !res.Reopened {
			return errors.New("not said to be reopened")
		}
		return err
	}
	respond := func(action string) func(Controller) error {
		return func(c Controller) error {
			_, err := c.RespondToTask(ctx, entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: action, Text: "so", UserID: testUserIDStr})
			return err
		}
	}
	reply := func(c Controller) error {
		_, err := c.ReplyToTask(ctx, entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "so", UserID: testUserIDStr})
		return err
	}
	followUp := func(c Controller) error {
		_, err := c.FollowUpTask(ctx, entity.FollowUpTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "so", UserID: testUserIDStr})
		return err
	}
	closed := func(status string) func(error) bool {
		return func(err error) bool {
			var c *entity.TaskClosedError
			return errors.As(err, &c) && c.Status == status
		}
	}
	taken := func(err error) bool { return err == nil }
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }

	for name, tc := range map[string]struct {
		from, meanwhile string
		change          func(Controller) error
		answers         func(error) bool
		stored          string
	}{
		"a status change":                       {"blocked", "rejected", set("completed"), taken, "completed"},
		"one of a task now scheduled":           {"blocked", "cron", set("completed"), is(entity.ErrTaskScheduled), "cron"},
		"an approval of a rejected task":        {"notstarted", "rejected", respond("allow"), closed("rejected"), "rejected"},
		"an approval of a blocked one":          {"notstarted", "blocked", respond("allow"), taken, "ongoing"},
		"a rejection of a completed task":       {"notstarted", "completed", respond("reject"), closed("completed"), "completed"},
		"words, the task blocked since":         {"ongoing", "blocked", respond("text"), taken, "ongoing"},
		"a reply, the task blocked since":       {"ongoing", "blocked", reply, taken, "ongoing"},
		"a follow-up, the task taken up":        {"completed", "ongoing", followUp, taken, "ongoing"},
		"a follow-up, the task scheduled":       {"completed", "cron", followUp, is(errFollowUpCron), "cron"},
		"a follow-up of one since blocked":      {"completed", "blocked", followUp, taken, "notstarted"},
		"a reply, the task completed since":     {"ongoing", "completed", reopens, taken, "ongoing"},
		"a schedule edit of a task taken up":    {"notstarted", "ongoing", edit("", false), is(entity.ErrTaskNotEditable), "ongoing"},
		"a new schedule for a task taken up":    {"notstarted", "ongoing", edit("0 9 * * *", false), is(entity.ErrTaskNotEditable), "ongoing"},
		"a new title for a task finished since": {"notstarted", "completed", edit("", true), is(entity.ErrTaskNotEditable), "completed"},
	} {
		t.Run(name, func(t *testing.T) {
			c, status := statusController(t, tc.meanwhile, tc.from)
			if err := tc.change(c); !tc.answers(err) {
				t.Errorf("answered %v", err)
			}
			if got := status(10); got != tc.stored {
				t.Errorf("stored %q, want %q", got, tc.stored)
			}
		})
	}
}

// Another task started meanwhile is found by the write itself.
func TestOfTwoTasksStartedAtOnceOneIsTaken(t *testing.T) {
	for round := range 20 {
		c, status := statusController(t, "", "notstarted", "notstarted")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = c.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10 + int64(i), Status: "ongoing", UserID: testUserIDStr})
			})
		}
		wg.Wait()
		ongoing := 0
		for i, err := range errs {
			if status(10+int64(i)) == "ongoing" {
				ongoing++
			} else if !errors.Is(err, entity.ErrAnotherTaskOngoing) {
				t.Fatalf("round %d: the other was answered %v", round, err)
			}
		}
		if ongoing != 1 {
			t.Fatalf("round %d: %d ongoing", round, ongoing)
		}
	}
}

// startedElsewhere starts another task right after the ongoing ones are listed.
type startedElsewhere struct {
	overtaken
}

func (s startedElsewhere) ListTasks(ctx context.Context, f base.TaskFilter, userID int64) ([]model.Task, error) {
	rows, err := s.overtaken.ListTasks(ctx, f, userID)
	s.db.Model(&model.Task{}).Where("id = ?", 11).Update("status", "ongoing")
	return rows, err
}

// An approval refused as it is written stored no message, so it keeps no file.
func TestARefusedApprovalKeepsNoFile(t *testing.T) {
	for name, tc := range map[string]struct {
		meanwhile string
		another   bool
	}{
		"the task settled meanwhile":     {meanwhile: "rejected"},
		"the task paused meanwhile":      {meanwhile: "paused"},
		"another task started meanwhile": {another: true},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := statusController(t, tc.meanwhile, "notstarted", "notstarted")
			files := mock_storage.NewMockService(gomock.NewController(t))
			files.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			files.EXPECT().Delete(gomock.Any()).Return(nil)
			ct := c.(*controller)
			ct.storage = files
			if tc.another {
				ct.repository = startedElsewhere{ct.repository.(overtaken)}
			}
			_, err := c.RespondToTask(context.Background(), entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: "allow", UserID: testUserIDStr,
				Attachments: []entity.Attachment{{Filename: "a.txt", MimeType: "text/plain", Data: "aGk="}}})
			if err == nil {
				t.Fatal("approved")
			}
		})
	}
}
