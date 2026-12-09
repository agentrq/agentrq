// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// fakeSnapshotRepo answers each read with its row, or err.
type fakeSnapshotRepo struct {
	err   error
	reads []string
	user  int64
}

func (f *fakeSnapshotRepo) SystemGetTask(_ context.Context, id int64) (model.Task, error) {
	f.reads = append(f.reads, "task")
	return model.Task{ID: id, WorkspaceID: 5, Title: "t"}, f.err
}

func (f *fakeSnapshotRepo) SystemGetMessage(_ context.Context, id int64) (model.Message, error) {
	f.reads = append(f.reads, "message")
	return model.Message{ID: id, TaskID: 3, Text: "hi"}, f.err
}

func (f *fakeSnapshotRepo) SystemGetWorkspace(_ context.Context, id int64) (model.Workspace, error) {
	f.reads = append(f.reads, "workspace")
	return model.Workspace{ID: id, UserID: 7, Name: "fork", Icon: "data:x"}, f.err
}

func (f *fakeSnapshotRepo) GetPanoDoc(_ context.Context, userID, id int64, _ time.Time) (model.PanoDoc, error) {
	f.reads, f.user = append(f.reads, "pano"), userID
	return model.PanoDoc{ID: id, UserID: userID, Title: "doc", Markdown: "# body"}, f.err
}

func (f *fakeSnapshotRepo) GetSession(_ context.Context, id, userID int64) (model.Session, error) {
	f.reads, f.user = append(f.reads, "session"), userID
	return model.Session{ID: id, MachineID: 4}, f.err
}

func TestWebhookSnapshots(t *testing.T) {
	ctx := context.Background()
	ws := model.Workspace{ID: 5, UserID: 7, Name: "ws", Icon: "data:icon"}
	ev := func(rt entity.ResourceType, id int64) entity.CRUDEvent {
		return entity.CRUDEvent{ResourceType: rt, ResourceID: id, UserID: 7, WorkspaceID: 5}
	}

	repo := &fakeSnapshotRepo{}
	s := webhookSnapshots{repo: repo}

	key, v, err := s.Snapshot(ctx, ev(entity.ResourceTask, 3), ws)
	if tv, ok := v.(view.Task); err != nil || key != "task" || !ok || tv.ID != monoflake.ID(3).String() || tv.Title != "t" {
		t.Errorf("task = %q, %+v, %v", key, v, err)
	}
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceMessage, 8), ws)
	if mv, ok := v.(view.Message); err != nil || key != "message" || !ok || mv.ID != monoflake.ID(8).String() || mv.Text != "hi" {
		t.Errorf("message = %q, %+v, %v", key, v, err)
	}

	// The event's own workspace is the one given, read no more.
	repo.reads = nil
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceWorkspace, 5), ws)
	if wv, ok := v.(view.Workspace); err != nil || key != "workspace" || !ok || wv.Name != "ws" || wv.Icon != "" || len(repo.reads) != 0 {
		t.Errorf("own workspace = %q, %+v, %v, reads %v", key, v, err, repo.reads)
	}
	// A fork's is read.
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceWorkspace, 6), ws)
	if wv, ok := v.(view.Workspace); err != nil || key != "workspace" || !ok || wv.Name != "fork" || wv.Icon != "" || len(repo.reads) != 1 {
		t.Errorf("fork = %q, %+v, %v, reads %v", key, v, err, repo.reads)
	}
	// A deleted workspace, which has no user, has no snapshot.
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceWorkspace, 5), model.Workspace{ID: 5})
	if err != nil || key != "" || v != nil {
		t.Errorf("deleted workspace = %q, %+v, %v", key, v, err)
	}

	key, v, err = s.Snapshot(ctx, ev(entity.ResourcePano, 9), ws)
	if pv, ok := v.(view.PanoDoc); err != nil || key != "panoDoc" || !ok || pv.Title != "doc" || pv.Markdown != "" || repo.user != 7 {
		t.Errorf("pano = %q, %+v, %v", key, v, err)
	}
	repo.user = 0
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceSession, 10), ws)
	if sv, ok := v.(entity.SessionView); err != nil || key != "session" || !ok || sv.ID != monoflake.ID(10).String() || repo.user != 7 {
		t.Errorf("session = %q, %+v, %v", key, v, err)
	}

	// A resource no event is sent about has no snapshot.
	key, v, err = s.Snapshot(ctx, ev(entity.ResourceMachine, 1), ws)
	if err != nil || key != "" || v != nil {
		t.Errorf("machine = %q, %+v, %v", key, v, err)
	}
}

func TestWebhookSnapshotsOfWhatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	ws := model.Workspace{ID: 5, UserID: 7}
	failing := errors.New("db down")
	for _, rt := range []entity.ResourceType{entity.ResourceTask, entity.ResourceMessage, entity.ResourceWorkspace, entity.ResourcePano, entity.ResourceSession} {
		ev := entity.CRUDEvent{ResourceType: rt, ResourceID: 6, UserID: 7}

		// Gone by now: no snapshot, and no error.
		s := webhookSnapshots{repo: &fakeSnapshotRepo{err: entity.ErrNotFound}}
		if key, v, err := s.Snapshot(ctx, ev, ws); err != nil || key != "" || v != nil {
			t.Errorf("resource %d gone = %q, %+v, %v", rt, key, v, err)
		}
		s = webhookSnapshots{repo: &fakeSnapshotRepo{err: failing}}
		if key, v, err := s.Snapshot(ctx, ev, ws); !errors.Is(err, failing) || key != "" || v != nil {
			t.Errorf("resource %d failing = %q, %+v, %v", rt, key, v, err)
		}
	}
}

func TestWebhookQueue(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	q, err := newWebhookQueue(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Push(ctx, 1, []byte("job")); err != nil {
		t.Fatal(err)
	}
	q.Close(ctx)
	if fi, err := os.Stat(filepath.Join(dir, queueDir, webhookQueueDir)); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("queue dir: %v, %v", fi, err)
	}
	q, err = newWebhookQueue(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(ctx)
	if got, err := q.Pop(ctx, 1); err != nil || string(got) != "job" {
		t.Fatalf("after a reopen: %q, %v", got, err)
	}

	// The storage directory is a file.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newWebhookQueue(file); err == nil {
		t.Error("a storage directory that is a file")
	}
}

func TestNewFailsWithoutTheWebhooksQueue(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, queueDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, queueDir, webhookQueueDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newTestAppIn(t, dir); err == nil || !strings.Contains(err.Error(), "webhook queue") {
		t.Fatalf("New = %v, want a webhook queue error", err)
	}
}

// A v0.22.10 delivery log, which kept each message, is dropped on start: a
// delivery is now its status alone.
func TestMigrateDropsTheOldDeliveryLog(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "agentrq.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE webhook_deliveries (id integer PRIMARY KEY, webhook_id integer, event_type text, payload blob, status integer, created_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO webhook_deliveries VALUES (1, 1, 'task.created', '{}', 1, CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasColumn(&model.WebhookDelivery{}, "payload") {
		t.Error("the old log is still there")
	}
	var n int64
	db.Model(&model.WebhookDelivery{}).Count(&n)
	if n != 0 {
		t.Errorf("%d old deliveries left", n)
	}
	// The new log is kept on the next start.
	_ = db.Create(&model.WebhookDelivery{ID: 2, WebhookID: 1, EventType: 1, Status: 200, CreatedAt: time.Now()}).Error
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	if db.Model(&model.WebhookDelivery{}).Count(&n); n != 1 {
		t.Errorf("a restart dropped the log: %d", n)
	}
}
