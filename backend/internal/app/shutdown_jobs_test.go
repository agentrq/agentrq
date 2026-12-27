// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"gorm.io/gorm"
)

// appOnItsDatabase is an app on a database the test opened, and so one that
// is still there once the app has stopped.
func appOnItsDatabase(t *testing.T, prepare func(*gorm.DB)) (*App, *gorm.DB) {
	t.Helper()
	cfg := testConfig(t)
	db, err := openMigratedDatabase(cfg.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	cfg.DB = db
	conn := db.Conn(context.Background())
	if prepare != nil {
		prepare(conn)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	return a, conn
}

// stopping tells a to stop, and answers once it has.
func stopping(a *App) <-chan error {
	stopped := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		stopped <- a.Shutdown(ctx)
	}()
	return stopped
}

// A job running when the server is told to stop is done before the server says
// it has stopped, while there is still a database to finish on.
func TestShutdownWaitsForTheRunningJob(t *testing.T) {
	for name, reads := range map[string]func(*gorm.Statement) bool{
		"the scheduler":                    func(s *gorm.Statement) bool { return slices.Contains(s.Vars, any("cron")) },
		"the sweep of links left in Slack": func(s *gorm.Statement) bool { return s.Table == "slack_workspace_links" },
	} {
		t.Run(name, func(t *testing.T) { shutdownWaitsForTheJobThat(t, reads) })
	}
}

func shutdownWaitsForTheJobThat(t *testing.T, reads func(*gorm.Statement) bool) {
	reading, release := make(chan struct{}), make(chan struct{})
	var held sync.Once
	a, _ := appOnItsDatabase(t, func(db *gorm.DB) {
		err := db.Callback().Query().After("gorm:query").Register("test:hold_the_job", func(tx *gorm.DB) {
			if reads(tx.Statement) {
				held.Do(func() {
					close(reading)
					<-release
				})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("the job read nothing")
	}

	stopped := stopping(a)
	select {
	case <-stopped:
		close(release)
		t.Fatal("the server said it had stopped while the job was still at work")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
}

// An event being handled, and one waiting its turn, when the server is told to
// stop are both handled before it says it has stopped.
func TestShutdownHandlesWhatWasPublished(t *testing.T) {
	const task, workspace = int64(4712), int64(4711)
	reading, release := make(chan struct{}), make(chan struct{})
	var held sync.Once
	var reads atomic.Int32
	a, db := appOnItsDatabase(t, func(db *gorm.DB) {
		err := db.Callback().Query().After("gorm:query").Register("test:hold_a_consumer", func(tx *gorm.DB) {
			if tx.Statement.Table == "tasks" && slices.Contains(tx.Statement.Vars, any(task)) {
				reads.Add(1)
				held.Do(func() {
					close(reading)
					<-release
				})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	publish := func() {
		if _, err := a.pubsub.Publish(t.Context(), pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionTaskUpdate, ResourceType: entity.ResourceTask, ResourceID: task, WorkspaceID: workspace, UserID: 1,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("no consumer read the event's task")
	}
	publish()

	stopped := stopping(a)
	select {
	case <-stopped:
		close(release)
		t.Fatal("the server said it had stopped while an event was being handled")
	case <-time.After(500 * time.Millisecond):
	}
	before := reads.Load()
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
	if reads.Load() <= before {
		t.Error("the event waiting its turn was not handled")
	}

	var counted int64
	if err := db.Model(&model.Telemetry{}).Where("workspace_id = ?", workspace).Count(&counted).Error; err != nil {
		t.Fatal(err)
	}
	if counted != 2 {
		t.Errorf("%d of 2 events were counted", counted)
	}
}

type stuckEvents struct{ pubsub.Service }

func (stuckEvents) Close(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// A job or an event that never ends holds shutdown up only for its time.
func TestShutdownGivesUpOnWorkThatNeverEnds(t *testing.T) {
	jobs, events := jobStopTimeout, eventStopTimeout
	jobStopTimeout, eventStopTimeout = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { jobStopTimeout, eventStopTimeout = jobs, events })

	told := false
	a := &App{server: &stubServer{}, cancel: func() {}, stopJobs: func() { told = true },
		jobs: []<-chan struct{}{make(chan struct{})}, pubsub: stuckEvents{}}
	select {
	case err := <-stopping(a):
		if err != nil {
			t.Fatalf("Shutdown returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Shutdown waited past its time")
	}
	if !told {
		t.Error("the jobs were not told to end")
	}
}

// The waits for jobs and events have time of their own: what comes after them,
// sending what is queued among it, still has what was left for it.
func TestShutdownKeepsTimeForWhatComesAfterTheWaits(t *testing.T) {
	jobs := jobStopTimeout
	jobStopTimeout = 300 * time.Millisecond
	t.Cleanup(func() { jobStopTimeout = jobs })

	var after error
	a := &App{server: &stubServer{}, cancel: func() {}, jobs: []<-chan struct{}{make(chan struct{})},
		addOns: []builtAddOn{{name: "later", parts: addon.Parts{Stop: func(ctx context.Context) error {
			after = ctx.Err()
			return nil
		}}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
	if after != nil {
		t.Errorf("the step after the waits had no time: %v", after)
	}
}

// A caller that gave up is heard by the steps after the waits.
func TestShutdownPassesOnThatItsCallerGaveUp(t *testing.T) {
	var after error
	a := &App{server: &stubServer{}, cancel: func() {},
		addOns: []builtAddOn{{name: "later", parts: addon.Parts{Stop: func(ctx context.Context) error {
			after = ctx.Err()
			return nil
		}}}}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
	if after == nil {
		t.Error("the step after the waits was not told")
	}
}

// The forwarder publishes while it handles an event, so it is ended, and has
// handled its last, before those that hear it are: here one standing in for
// Slack.
func TestShutdownEndsTheForwarderFirst(t *testing.T) {
	const workspace = int64(4721)
	reading, release := make(chan struct{}), make(chan struct{})
	var held sync.Once
	a, _ := appOnItsDatabase(t, func(db *gorm.DB) {
		err := db.Callback().Query().After("gorm:query").Register("test:hold_the_forwarder", func(tx *gorm.DB) {
			if slices.Contains(tx.Statement.Vars, any(workspace)) && bytes.Contains(debug.Stack(), []byte("livestream.ForwardCRUDEvent(")) {
				held.Do(func() {
					close(reading)
					<-release
				})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	hearer, err := a.pubsub.Subscribe(t.Context(), pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD, Tells: 1})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer hearer.Done()
		defer close(ended)
		for range hearer.Events {
		}
	}()
	if _, err := a.pubsub.Publish(t.Context(), pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionTaskUpdate, ResourceType: entity.ResourceTask, ResourceID: 4722, WorkspaceID: workspace, UserID: 1,
	}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("the forwarder did not read the event's workspace")
	}

	stopped := stopping(a)
	select {
	case <-ended:
		t.Error("a subscriber that hears the forwarder was ended while it was still handling an event")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
	<-ended
}

// A Slack request is answered before it is handled, and Slack does not send it
// again: one answered when the server is told to stop is handled, and what it
// published with it, before the server says it has stopped.
func TestShutdownHandlesAnAnsweredSlackRequest(t *testing.T) {
	const thread = "1700000000.000100"
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	reading, release := make(chan struct{}), make(chan struct{})
	var held sync.Once
	cfg := testConfig(t)
	slackOn(&cfg)
	db, err := openMigratedDatabase(cfg.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	cfg.DB = db
	seedSlack(t, db)
	conn := db.Conn(context.Background())
	for _, row := range []any{
		&model.Task{ID: 4731, WorkspaceID: testSlackWorkspace, UserID: account, Title: "Done", Status: "completed", Assignee: "agent", CreatedBy: "human"},
		&model.SlackTaskThread{TaskID: 4731, WorkspaceID: testSlackWorkspace, SlackChannelID: testSlackChannel, ThreadTS: thread},
	} {
		if err := conn.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Callback().Query().After("gorm:query").Register("test:hold_slack", func(tx *gorm.DB) {
		if slices.Contains(tx.Statement.Vars, any(thread)) {
			held.Do(func() {
				close(reading)
				<-release
			})
		}
	}); err != nil {
		t.Fatal(err)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if code := slackMention(a, thread, "one more thing"); code != http.StatusOK {
		t.Fatalf("the mention was answered %d", code)
	}
	select {
	case <-reading:
	case <-time.After(10 * time.Second):
		t.Fatal("the mention was not handled")
	}
	stopped := stopping(a)
	select {
	case <-stopped:
		close(release)
		t.Fatal("the server said it had stopped while a Slack request was being handled")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}

	var replies, counted int64
	if err := conn.Model(&model.Message{}).Where("task_id = ? AND text = ?", 4731, "one more thing").Count(&replies).Error; err != nil {
		t.Fatal(err)
	}
	if replies != 1 {
		t.Errorf("the task has the reply %d times", replies)
	}
	if err := conn.Model(&model.Telemetry{}).Where("workspace_id = ?", testSlackWorkspace).Count(&counted).Error; err != nil {
		t.Fatal(err)
	}
	if counted == 0 {
		t.Error("nothing the reply published was handled")
	}
}
