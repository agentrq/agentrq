// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

const supervisorFork = int64(902)

// forkedSupervisorCrud is an account whose supervisor has a fork.
type forkedSupervisorCrud struct {
	mockPanoCrud
	getErr error
}

func (c *forkedSupervisorCrud) GetWorkspace(_ context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	if c.getErr != nil {
		return nil, c.getErr
	}
	return &entity.GetWorkspaceResponse{Workspace: entity.Workspace{ID: req.ID, Name: "supervisor-fork", ForkOfID: supervisorID}}, nil
}

// fromTheFork is a call whose launch token names the supervisor's fork.
func fromTheFork() context.Context {
	return entity.WithCallingSupervisor(authedContext(), supervisorFork)
}

// What a supervisor's fork does over an add-on's tool is its own, on its
// parent's content.
func TestAsSupervisor_AForkCallsAsItself(t *testing.T) {
	c := &forkedSupervisorCrud{}
	s := &WorkspaceServer{crud: c, addOns: boardsAddOns(), agents: fakePresence{clients: map[int64]string{supervisorFork: "claude-code"}, models: map[int64]string{supervisorFork: "opus"}}}
	got, call, err := s.asSupervisor(fromTheFork(), &mcp.CallToolRequest{Session: &mcp.ServerSession{}})
	if err != nil || bare(t, call) != fmt.Sprintf("%+v", addon.ToolCall{UserID: parseID(testUserID), WorkspaceID: supervisorFork, ContentID: supervisorID}) ||
		attribution.Workspace(got) != supervisorFork {
		t.Errorf("the fork's call: %+v, %v", call, err)
	}
	if attribution.AgentOf(got).ID != 77 {
		t.Errorf("the agent is %+v, want the one connected to the fork", entity.GetTaskAgent(got))
	}

	c.getErr = errors.New("database unavailable")
	if _, _, err := s.asSupervisor(fromTheFork(), nil); !errors.Is(err, c.getErr) {
		t.Errorf("err = %v, want the lookup's", err)
	}
}

// As on the workspace server: the parent is the doc's author, and the doc is
// linked to the fork's own task.
func TestPano_ASupervisorsForkWritesAsItsParent(t *testing.T) {
	c := &forkedSupervisorCrud{}
	s := &WorkspaceServer{crud: c, pano: c}
	args := mcpevent.PanoParams{Action: "delete", Payload: map[string]any{"id": base62(7)}}
	textOf(t, toolResult(s.handlePano(fromTheFork(), nil, args)))
	if c.deleted == nil || c.deleted.WorkspaceID != supervisorID || c.agent != supervisorFork {
		t.Errorf("deleted %+v as the agent of %d, want by %d as the agent of %d", c.deleted, c.agent, supervisorID, supervisorFork)
	}
}

// Merging stops the fork's agent before it merges, so the agent asking for its
// own would be cut off half way.
func TestMergeFork_RefusesTheCallingFork(t *testing.T) {
	m := &fakeMerger{}
	s := &WorkspaceServer{forks: m}
	r := toolResult(s.handleMergeFork(fromTheFork(), nil, MergeForkParams{WorkspaceID: b62(supervisorFork)}))
	if !r.isError || r.text != errMergeSelf.Error() || m.req.WorkspaceID != 0 {
		t.Errorf("its own fork: %+v, merged %+v", r, m.req)
	}
	// Another workspace's fork is merged as ever.
	if r := toolResult(s.handleMergeFork(fromTheFork(), nil, MergeForkParams{WorkspaceID: b62(forkID)})); r.isError || m.req.WorkspaceID != forkID {
		t.Errorf("another fork: %+v, merged %+v", r, m.req)
	}
	// A call that names no workspace reaches the merge, which refuses it.
	m.err = entity.NewForkError(entity.ErrForkOfFork, "no such fork")
	if r := toolResult(s.handleMergeFork(authedContext(), nil, MergeForkParams{})); !strings.Contains(r.text, "no such fork") {
		t.Errorf("no workspace: %+v", r)
	}
}

// watchedCrud answers whether the listening workspace is still a supervisor.
type watchedCrud struct {
	crud.Controller
	asked atomic.Int32
	gone  atomic.Bool
	down  atomic.Bool
}

func (c *watchedCrud) IsSupervisorWorkspace(_ context.Context, id int64, userID string) (bool, error) {
	c.asked.Add(1)
	if c.down.Load() {
		return false, errors.New("database unavailable")
	}
	return id == supervisorFork && userID == testUserID && !c.gone.Load(), nil
}

// A listen is one call, checked once as it opens, so it is checked again while
// it is open: it ends with its fork, and outlives a database that is away.
func TestListen_EndsWithTheWorkspaceItsTokenNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &watchedCrud{}
		s := &WorkspaceServer{crud: c, listeners: NewTaskListeners()}
		var ended atomic.Bool
		go func() {
			_, _ = s.listen(fromTheFork(), "subscriptions/listen", &mcp.SubscriptionsListenRequest{}, waitForTheEnd)
			ended.Store(true)
		}()
		after := func(d time.Duration, asked int32, open bool) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			if c.asked.Load() != asked || ended.Load() == open {
				t.Fatalf("asked %d times, ended %v; want %d, open %v", c.asked.Load(), ended.Load(), asked, open)
			}
		}
		after(listenCheckEvery+time.Second, 1, true)
		c.down.Store(true)
		after(listenCheckEvery, 2, true)
		c.down.Store(false)
		c.gone.Store(true)
		after(listenCheckEvery, 3, false)
	})
}

// waitForTheEnd serves a listen until it is ended.
func waitForTheEnd(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
	<-ctx.Done()
	return nil, nil
}

// The check ends with the listen, and one whose token names no workspace,
// which ends with that token, has none.
func TestListen_TheCheckEndsWithTheListen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &watchedCrud{}
		s := &WorkspaceServer{crud: c, listeners: NewTaskListeners()}
		for _, from := range []context.Context{fromTheFork(), authedContext()} {
			ctx, end := context.WithTimeout(from, listenCheckEvery/2)
			_, _ = s.listen(ctx, "subscriptions/listen", &mcp.SubscriptionsListenRequest{}, waitForTheEnd)
			end()
			time.Sleep(2 * listenCheckEvery)
		}
		if n := c.asked.Load(); n != 0 {
			t.Errorf("asked %d times after the listens ended", n)
		}
	})
}
