// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/clusternotify"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

const (
	testCRUDWorkspace = int64(31)
	testCRUDTask      = int64(41)
	testCRUDMessage   = int64(51)
	testCRUDDelegator = int64(61)
)

// fakeListens is the supervisor's listens, always on.
type fakeListens struct {
	mu      sync.Mutex
	changed [][3]int64
}

func (l *fakeListens) Listening() bool { return true }

func (l *fakeListens) TaskChanged(workspaceID, taskID, delegatedBy int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.changed = append(l.changed, [3]int64{workspaceID, taskID, delegatedBy})
}

func (l *fakeListens) all() [][3]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([][3]int64(nil), l.changed...)
}

// fakeAllower is the MCP manager's allow-all.
type fakeAllower struct {
	allowed atomic.Int32
	ended   atomic.Int32
	noCardsHeld
}

// noCardsHeld is servers with no request waiting on a card.
type noCardsHeld struct{}

func (noCardsHeld) HoldsCard(int64) bool                             { return false }
func (noCardsHeld) RefuseCardRequest(context.Context, int64, []byte) {}
func (noCardsHeld) RefuseTaskRequests(context.Context, int64)        {}
func (noCardsHeld) Delete(int64)                                     {}

func (a *fakeAllower) RecheckRequests(context.Context, int64, int64) {}

func (a *fakeAllower) AllowOutstandingRequests(_ context.Context, workspaceID, taskID int64) int {
	if workspaceID == testCRUDWorkspace && taskID == testCRUDTask {
		a.allowed.Add(1)
	}
	return 1
}

func (a *fakeAllower) EndTurn(_ context.Context, workspaceID int64, _ string, taskID int64) {
	if workspaceID == testCRUDWorkspace && taskID == testCRUDTask {
		a.ended.Add(1)
	}
}

func testCRUDAccount() int64 {
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	return account
}

// In a cluster-mode app, a CRUD event made for an account owned elsewhere
// reaches the notifier from the topic; on a database that is no Postgres it
// cannot be sent, and is counted.
func TestClusterModeSendsCRUDEventsFromTheTopic(t *testing.T) {
	a, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	if _, err := a.pubsub.Publish(context.Background(), pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionTaskUpdate, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask,
	}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the notification", func() bool {
		return noticeCount(a, entity.ClusterNoticeCRUD, clusternotify.DroppedFailed) == 1
	})
}

func testClients(t *testing.T) *clientip.Resolver {
	t.Helper()
	clients, err := clientip.New("", "")
	if err != nil {
		t.Fatal(err)
	}
	return clients
}

// The consumers that hold state in memory, as the owner runs them for a
// CRUD event another instance sent: a task's allow-all switched, and a
// message in it, tell the supervisor's listens of the task both times, and
// the allow-all answers the task once.
func TestCRUDInMemoryRunsTheListensAndAllowAll(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetTask(gomock.Any(), testCRUDTask).Return(model.Task{ID: testCRUDTask, WorkspaceID: testCRUDWorkspace, CreatedByWorkspaceID: testCRUDDelegator}, nil).AnyTimes()
	repo.EXPECT().SystemGetMessage(gomock.Any(), testCRUDMessage).Return(model.Message{ID: testCRUDMessage, TaskID: testCRUDTask}, nil).AnyTimes()
	listens, allower := &fakeListens{}, &fakeAllower{}
	apply := crudInMemory(repo, listens, allower, nil, nil)
	apply(context.Background(), entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	apply(context.Background(), entity.CRUDEvent{Action: entity.ActionMessageCreate, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceMessage, ResourceID: testCRUDMessage})
	want := [3]int64{testCRUDWorkspace, testCRUDTask, testCRUDDelegator}
	if got := listens.all(); len(got) != 2 || got[0] != want || got[1] != want {
		t.Errorf("the listens were told %v", got)
	}
	if allower.allowed.Load() != 1 {
		t.Errorf("allow-all answered %d times", allower.allowed.Load())
	}
}

// A status changed on another instance ends the turn on the task here, and an
// update that left it alone does not.
func TestCRUDInMemoryEndsTheTurnOfAStatusChange(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetTask(gomock.Any(), testCRUDTask).Return(model.Task{ID: testCRUDTask, WorkspaceID: testCRUDWorkspace}, nil).AnyTimes()
	servers := &fakeAllower{}
	apply := crudInMemory(repo, &fakeListens{}, servers, nil, nil)
	update := entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask}
	apply(context.Background(), update)
	if n := servers.ended.Load(); n != 0 {
		t.Errorf("ended %d turns for an update that left the status", n)
	}
	update.StatusChanged = true
	apply(context.Background(), update)
	if n := servers.ended.Load(); n != 1 {
		t.Errorf("ended %d turns for a changed status, want 1", n)
	}
}

func TestClusterRevocationDropsOnlyTheNamedMachine(t *testing.T) {
	r := machine.NewRegistry("old-owner")
	apply := crudInMemory(nil, nil, nil, r, nil)
	r.Add(8, quietConn{})
	for _, action := range []entity.Action{entity.ActionMachineDisable, entity.ActionMachineRemove} {
		r.Add(7, quietConn{})
		apply(t.Context(), entity.CRUDEvent{Action: action, ResourceType: entity.ResourceMachine, ResourceID: 7})
		if _, err := r.Get(8); err != nil || r.Count() != 1 {
			t.Fatalf("action %v left %v", action, r.Machines())
		}
	}
}
