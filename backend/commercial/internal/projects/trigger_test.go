// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projects

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/controller/event"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// The repository's transactions run the projects' hooks, as in the app.
func init() { base.SetHooks(projectrepo.Hooks()) }

type e2eConn struct{ db *gorm.DB }

func (c e2eConn) Conn(context.Context) *gorm.DB { return c.db }
func (c e2eConn) Close(context.Context)         {}

type e2eIDs struct{ n atomic.Int64 }

func (s *e2eIDs) NextID() int64 { return 5000 + s.n.Add(1) }

// e2eEvents hands the consumer the events sent on its channel.
type e2eEvents struct {
	pubsub.Service
	events chan any
}

func (e *e2eEvents) Publish(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	return &pubsub.PublishResponse{}, nil
}

func (e *e2eEvents) Subscribe(context.Context, pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error) {
	return &pubsub.SubscribeResponse{Events: e.events}, nil
}

func count(t *testing.T, q *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := q.Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// waitFor waits for the query to count n rows, and fails when it never does.
func waitFor(t *testing.T, q func() *gorm.DB, n int64, what string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if count(t, q()) == n {
			return
		}
	}
	t.Fatalf("%s: %d rows, want %d", what, count(t, q()), n)
}

// An event published to a trigger into a project goes through core's
// consumer, the projects' target, a real issues controller and a real
// repository: an issue is created, the consumer's restart keeps the
// trigger, an archived project gets none, and a deleted project takes its
// trigger with it.
func TestProjectTriggerEndToEnd(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "p.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(append([]any{&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{},
		&model.TeamWorkspace{}, &model.Task{}, &model.Agent{}, &model.EventTrigger{}, &model.WorkflowStep{}}, Models()...)...); err != nil {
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
	conn := e2eConn{db}
	repo := repos{base.New(conn), projectrepo.New(conn)}
	ids := &e2eIDs{}
	ps := &e2eEvents{events: make(chan any)}
	issues := issue.New(issue.Params{Repository: repo, IDGen: ids, PubSub: ps,
		Caps: issue.Caps{Enabled: true, MaxIssuesPerProject: 100}})
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	if _, err := repo.CreateEventTrigger(ctx, model.EventTrigger{ID: 9, EventID: 42, UserID: alice, ProjectID: project,
		Title: "Deploy {{EVENT_SUBJECT}} failed", Body: "{{EVENT_PAYLOAD}}"}); err != nil {
		t.Fatal(err)
	}

	// The consumer's start sweeps orphaned triggers; this one stays.
	if err := event.New(event.Params{Repository: repo, PubSub: ps, IDGen: ids, Targets: triggeredIssues{issues}}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db.Model(&model.EventTrigger{}).Where("id = 9")); n != 1 {
		t.Fatal("the consumer's start deleted the trigger into a project")
	}
	issuesQ := func() *gorm.DB { return db.Model(&projectmodel.Issue{}) }

	ps.events <- entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.2", Payload: "disk full"}
	waitFor(t, issuesQ, 1, "the first event")
	var made projectmodel.Issue
	if err := db.First(&made).Error; err != nil {
		t.Fatal(err)
	}
	if made.Title != "Deploy v1.2 failed" || made.Description != "disk full" || made.TriggerID != 42 ||
		made.Status != projectmodel.IssueStatusNotStarted || made.CreatorUserID != alice || made.ProjectID != project || made.Number != 1 {
		t.Fatalf("the event created %+v", made)
	}

	// A hook's subject with a control character still makes its issue, its
	// title on one line: the issue's title check would refuse it otherwise.
	ps.events <- entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v2\x1bbeta"}
	waitFor(t, issuesQ, 2, "a subject with a control character")
	var second projectmodel.Issue
	if err := db.Where("number = 2").First(&second).Error; err != nil || second.Title != "Deploy v2 beta failed" {
		t.Fatalf("a subject with a control character made %+v (%v)", second, err)
	}

	// An archived project gets none, and keeps its trigger.
	if err := db.Model(&projectmodel.Project{}).Where("id = ?", project).Update("status", projectmodel.ProjectStatusArchived).Error; err != nil {
		t.Fatal(err)
	}
	ps.events <- entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.3"}
	time.Sleep(100 * time.Millisecond)
	if n := count(t, issuesQ()); n != 2 {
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
