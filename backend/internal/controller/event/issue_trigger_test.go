// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// fakeIssues records the issues the consumer asked for.
type fakeIssues struct {
	got []projectentity.TriggeredIssueRequest
	err error
}

func (f *fakeIssues) CreateTriggeredIssue(_ context.Context, req projectentity.TriggeredIssueRequest) (projectentity.Issue, error) {
	f.got = append(f.got, req)
	return projectentity.Issue{ID: 1}, f.err
}

func TestProcessEvent_ProjectTriggerCreatesAnIssue(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
	issues := &fakeIssues{}
	c.issues = issues

	// One trigger into a workspace and one into a project: the task is
	// created as before, the issue through the issues, and nothing of the
	// workspace's path (the workspace read, an id, a task) runs for it.
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 1, EventID: 42, WorkspaceID: 10, Title: "Task", Assignee: "agent"},
		{ID: 2, EventID: 42, ProjectID: 500, UserID: 7, Title: "Deploy {{EVENT_SUBJECT}}", Body: "Log:\n{{EVENT_PAYLOAD}}\n{{EVENT_FAQ}}", EmitEventID: 9},
	}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 7}, nil)
	mockIDGen.EXPECT().NextID().Return(int64(999))
	mockRepo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(model.Task{ID: 999}, nil)
	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.2", Payload: "boom",
		FAQ: []entity.EventFAQ{{Q: "why", A: "disk"}}})

	if len(issues.got) != 1 {
		t.Fatalf("asked for %d issues", len(issues.got))
	}
	want := projectentity.TriggeredIssueRequest{UserID: 7, ProjectID: 500, TriggerID: 42, Title: "Deploy v1.2", Description: "Log:\nboom\nQ: why\nA: disk"}
	if issues.got[0] != want {
		t.Errorf("asked for %+v, want %+v", issues.got[0], want)
	}
}

func TestProcessEvent_ProjectTriggerSkips(t *testing.T) {
	ev := entity.EventPublishedPayload{EventID: 42, Name: "deploy"}
	trigger := model.EventTrigger{ID: 2, EventID: 42, ProjectID: 500, UserID: 7, Title: "Deploy"}

	// A title left blank creates nothing.
	c, mockRepo, _, _ := newTestController(t)
	issues := &fakeIssues{}
	c.issues = issues
	blank := trigger
	blank.Title = "   "
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{blank}, nil)
	c.processEvent(context.Background(), ev)
	if len(issues.got) != 0 {
		t.Errorf("a blank title asked for %+v", issues.got)
	}

	// Without the issues wired, the trigger is skipped.
	c, mockRepo, _, _ = newTestController(t)
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger}, nil)
	c.processEvent(context.Background(), ev)

	// A refusal (an archived project, an owner who left) is logged and the
	// next trigger still runs.
	c, mockRepo, _, _ = newTestController(t)
	issues = &fakeIssues{err: errors.New("the project is archived")}
	c.issues = issues
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger, trigger}, nil)
	c.processEvent(context.Background(), ev)
	if len(issues.got) != 2 {
		t.Errorf("asked for %d issues, want both triggers tried", len(issues.got))
	}
}

func TestIssueTitle(t *testing.T) {
	long := strings.Repeat("é", maxTitleLength+5)
	for in, want := range map[string]string{
		"Deploy\tfailed":    "Deploy failed",
		"  a\nb\x1b[0m c  ": "a b [0m c",
		"plain":             "plain",
		"\x00\x07":          "",
		long:                strings.Repeat("é", maxTitleLength-1) + "…",
	} {
		if got := issueTitle(in); got != want {
			t.Errorf("issueTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNew_WiresIssues(t *testing.T) {
	issues := &fakeIssues{}
	if got := New(Params{Issues: issues}).(*controller); got.issues != issues {
		t.Errorf("New dropped the issues: %+v", got)
	}
}

// ── End to end, on a real database ───────────────────────────────────────────

type e2eConn struct{ db *gorm.DB }

func (c e2eConn) Conn(context.Context) *gorm.DB { return c.db }
func (c e2eConn) Close(context.Context)         {}

type e2eIDs struct{ n atomic.Int64 }

func (s *e2eIDs) NextID() int64 { return 5000 + s.n.Add(1) }

type e2eEvents struct{ n atomic.Int64 }

func (e *e2eEvents) Publish(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	e.n.Add(1)
	return &pubsub.PublishResponse{}, nil
}

// TestProjectTriggerEndToEnd publishes an event to a trigger into a project
// through the consumer, a real issues controller and a real repository: an
// issue is created, the consumer's restart keeps the trigger, an archived
// project gets none, and a deleted project takes its trigger with it.
func TestProjectTriggerEndToEnd(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{},
		&model.TeamWorkspace{}, &model.Task{}, &model.Agent{}, &projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{},
		&projectmodel.ProjectWorkspace{}, &projectmodel.Issue{}, &projectmodel.IssueActivity{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{}, &projectmodel.TeamIssueCounter{}, &model.EventTrigger{},
		&model.WorkflowStep{}); err != nil {
		t.Fatal(err)
	}
	const alice, project = int64(1), int64(500)
	for _, row := range []any{
		&model.User{ID: alice, Email: "a@x.io", Name: "Alice"},
		&model.Team{ID: 1, Name: "core", Version: 1, IssueKey: "ENG"},
		&model.TeamMember{ID: 1, TeamID: 1, UserID: alice},
		&projectmodel.Project{ID: project, TeamID: 1, Name: "P", Status: projectmodel.ProjectStatusOngoing, Version: 1, CreatedByUserID: alice},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(e2eConn{db})
	ids := &e2eIDs{}
	issues := issue.New(issue.Params{Repository: repo, IDGen: ids, PubSub: &e2eEvents{},
		Caps: issue.Caps{Enabled: true, MaxIssuesPerProject: 100}})
	ctx := context.Background()
	if _, err := repo.CreateEventTrigger(ctx, model.EventTrigger{ID: 9, EventID: 42, UserID: alice, ProjectID: project,
		Title: "Deploy {{EVENT_SUBJECT}} failed", Body: "{{EVENT_PAYLOAD}}"}); err != nil {
		t.Fatal(err)
	}

	// A restart of the consumer sweeps orphaned triggers; this one stays.
	ctrl := gomock.NewController(t)
	ps := mock_pubsub.NewMockService(ctrl)
	ps.EXPECT().Subscribe(gomock.Any(), gomock.Any()).Return(&pubsub.SubscribeResponse{Events: make(chan any)}, nil)
	c := New(Params{Repository: repo, PubSub: ps, IDGen: ids, Issues: issues}).(*controller)
	runCtx, stop := context.WithCancel(ctx)
	if err := c.Start(runCtx); err != nil {
		t.Fatal(err)
	}
	stop()
	waitConsumerDone(t)
	if n := count(t, db.Model(&model.EventTrigger{}).Where("id = 9")); n != 1 {
		t.Fatal("the consumer's restart deleted the trigger into a project")
	}

	c.processEvent(ctx, entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.2", Payload: "disk full"})
	var made []projectmodel.Issue
	if err := db.Find(&made).Error; err != nil {
		t.Fatal(err)
	}
	if len(made) != 1 || made[0].Title != "Deploy v1.2 failed" || made[0].Description != "disk full" || made[0].TriggerID != 42 ||
		made[0].Status != projectmodel.IssueStatusNotStarted || made[0].CreatorUserID != alice || made[0].ProjectID != project || made[0].Number != 1 {
		t.Fatalf("the event created %+v", made)
	}

	// A hook's subject with a control character still makes its issue, its
	// title on one line: the issue's title check would refuse it otherwise.
	c.processEvent(ctx, entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v2\x1bbeta"})
	var second projectmodel.Issue
	if err := db.Where("number = 2").First(&second).Error; err != nil || second.Title != "Deploy v2 beta failed" {
		t.Fatalf("a subject with a control character made %+v (%v)", second, err)
	}

	// An archived project gets none, and keeps its trigger.
	if err := db.Model(&projectmodel.Project{}).Where("id = ?", project).Update("status", projectmodel.ProjectStatusArchived).Error; err != nil {
		t.Fatal(err)
	}
	c.processEvent(ctx, entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.3"})
	if n := count(t, db.Model(&projectmodel.Issue{})); n != 2 {
		t.Errorf("an archived project got an issue: %d issues", n)
	}
	if n, err := repo.SystemDeleteOrphanedEventRouting(ctx); err != nil || n != 0 {
		t.Errorf("the sweep deleted %d rows (%v) for an archived project", n, err)
	}

	// The project deleted, its trigger goes with it.
	if err := repo.DeleteProject(ctx, projectrepo.ProjectChange{TeamID: 1, UserID: alice, ProjectID: project, Version: 1, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db.Model(&model.EventTrigger{})); n != 0 {
		t.Errorf("%d triggers outlived their project", n)
	}
}

func count(t *testing.T, q *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := q.Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
