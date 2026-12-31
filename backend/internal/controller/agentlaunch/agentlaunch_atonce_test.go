// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
)

// rowsCrud counts a machine's sessions from the rows written, as the database
// does, with a pause between a count and what is done with it.
type rowsCrud struct {
	*fakeCrud
	mu    sync.Mutex
	limit int
	rows  int
}

func (f *rowsCrud) GetWorkspace(_ context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	return &entity.GetWorkspaceResponse{Workspace: entity.Workspace{ID: req.ID, Name: "api", WorkingDirectory: "/srv/app"}}, nil
}

func (f *rowsCrud) ActiveSessionsForWorkspace(context.Context, entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error) {
	return &entity.ActiveSessionsResponse{}, nil
}

func (f *rowsCrud) ActiveSessionForWorkspace(context.Context, entity.ActiveSessionRequest) (*entity.SessionView, error) {
	return nil, nil
}

func (f *rowsCrud) GetMachine(context.Context, entity.GetMachineRequest) (*entity.GetMachineResponse, error) {
	f.mu.Lock()
	m := entity.MachineView{ID: machine5, Enabled: true, Version: wire.MinForkVersion, Sessions: f.rows, SessionLimit: f.limit}
	f.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	return &entity.GetMachineResponse{Machine: m}, nil
}

func (f *rowsCrud) CreateSession(_ context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows++
	return &entity.CreateSessionResponse{Session: entity.SessionView{ID: monoflake.ID(1000 + f.rows).String(), Kind: req.Kind, MachineID: req.MachineID}}, nil
}

func (f *rowsCrud) RecordTelemetry(context.Context, entity.RecordTelemetryRequest) error { return nil }
func (f *rowsCrud) RecordSessionOptions(context.Context, entity.RecordSessionOptionsRequest) error {
	return nil
}

// Launches at once in different workspaces of one machine stop at its limit,
// and every place under it is used: a launch counts the ones before it.
func TestLaunch_AtOnceStopAtTheMachinesLimit(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityClaudeOptions)
	rows := &rowsCrud{fakeCrud: crud, limit: 20, rows: 14}
	l.Crud = rows
	l.Machines.Remove(5, c)
	l.Machines.Add(5, &lockedConn{conn: c})

	errs := make([]error, 12)
	var wg sync.WaitGroup
	for i := range errs {
		rq := request("claude-code")
		rq.WorkspaceID = monoflake.ID(100 + i).String()
		wg.Go(func() { _, errs[i] = l.Launch(context.Background(), rq) })
	}
	wg.Wait()

	started := 0
	for _, err := range errs {
		if err == nil {
			started++
			continue
		}
		if !errors.Is(err, entity.ErrLaunchBusy) || !strings.Contains(err.Error(), "the limit is 20") {
			t.Errorf("a refused launch: %v, want busy naming the limit of 20", err)
		}
	}
	if started != 6 || rows.rows != 20 {
		t.Errorf("%d of 12 launches at once started, %d sessions; want 6 more, to the limit of 20", started, rows.rows)
	}
}

// A launch that is refused, or whose caller has gone, leaves its machine free
// for the next one, and another machine's launch never waits.
func TestLaunch_ATurnIsGivenBack(t *testing.T) {
	l, crud, _ := launcher(wire.CapabilityClaudeOptions)
	crud.machine.Sessions, crud.machine.SessionLimit = 2, 2
	if _, err := l.Launch(context.Background(), request("claude-code")); !errors.Is(err, entity.ErrLaunchBusy) {
		t.Fatalf("a launch at the limit: %v, want busy", err)
	}
	if len(l.turns) != 0 {
		t.Fatalf("a refused launch kept its turn: %v", l.turns)
	}

	done, err := l.takeTurn(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	other, err := l.takeTurn(context.Background(), 6)
	if err != nil {
		t.Fatalf("another machine's turn: %v", err)
	}
	other()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	crud.machine.Sessions = 0
	if _, err := l.Launch(gone, request("claude-code")); !errors.Is(err, context.Canceled) {
		t.Fatalf("a launch whose caller left while it waited: %v, want canceled", err)
	}
	if len(crud.created) != 0 {
		t.Errorf("it wrote a session: %v", crud.created)
	}
	done()
	done()
	if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
		t.Fatalf("a launch once the turn is free: %v", err)
	}
	if len(l.turns) != 0 {
		t.Errorf("turns left behind: %v", l.turns)
	}
}

// lockedConn is conn for launches at once.
type lockedConn struct {
	mu sync.Mutex
	*conn
}

func (c *lockedConn) Send(f wire.Frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn.Send(f)
}
