// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

type sessionsFake struct {
	rows []model.Session
	err  error
}

func (f sessionsFake) ActiveSessionsForWorkspace(context.Context, int64, int64) ([]model.Session, error) {
	return f.rows, f.err
}

// /clear goes to Claude Code's own terminal, never to an agent running
// beside it, even a newer one.
func TestClaudeCodeSession(t *testing.T) {
	t.Run("finds Claude Code past a newer agent", func(t *testing.T) {
		got, err := claudeCodeSession(context.Background(), sessionsFake{rows: []model.Session{
			{ID: 2, Kind: "acp-gateway", Agent: "codex-acp"},
			{ID: 1, Kind: "claude-code", Agent: "claude-code"},
		}}, 7, 9)
		if err != nil || got.ID != 1 {
			t.Fatalf("got %+v, %v; want session 1", got, err)
		}
	})

	t.Run("says there is none when only other agents run", func(t *testing.T) {
		_, err := claudeCodeSession(context.Background(), sessionsFake{rows: []model.Session{{ID: 2, Kind: "acp-gateway"}}}, 7, 9)
		if !errors.Is(err, errNoClaudeCode) {
			t.Fatalf("err = %v, want errNoClaudeCode", err)
		}
	})

	t.Run("passes a failed read on", func(t *testing.T) {
		down := errors.New("database unavailable")
		_, err := claudeCodeSession(context.Background(), sessionsFake{err: down}, 7, 9)
		if !errors.Is(err, down) {
			t.Fatalf("err = %v, want the read's error", err)
		}
	})
}

type typed struct {
	machine int64
	session uint64
	data    string
	err     error
}

func (t *typed) SendInput(machineID int64, sessionID uint64, data []byte) error {
	t.machine, t.session, t.data = machineID, sessionID, string(data)
	return t.err
}

// /clear is typed into Claude Code's running terminal and nowhere else.
func TestClearClaudeCode(t *testing.T) {
	ctx := context.Background()
	running := []model.Session{
		{ID: 2, MachineID: 5, Kind: "acp-gateway", Agent: "codex-acp", Status: "running"},
		{ID: 1, MachineID: 5, Kind: "claude-code", Agent: "claude-code", Status: "running"},
	}

	in := &typed{}
	if err := (claudeClear{sessionsFake{rows: running}, in, 7, 9}).clear(ctx); err != nil {
		t.Fatal(err)
	}
	if in.machine != 5 || in.session != 1 || in.data != clearCommand {
		t.Errorf("typed %+v, want /clear into session 1 on machine 5", in)
	}

	in = &typed{}
	if err := (claudeClear{sessionsFake{rows: running[:1]}, in, 7, 9}).clear(ctx); !errors.Is(err, errNoClaudeCode) || in.data != "" {
		t.Errorf("err %v, typed %q: nothing goes to another agent", err, in.data)
	}

	in = &typed{}
	starting := []model.Session{{ID: 1, Kind: "claude-code", Status: "starting"}}
	if err := (claudeClear{sessionsFake{rows: starting}, in, 7, 9}).clear(ctx); err == nil || in.data != "" {
		t.Errorf("err %v, typed %q: a starting terminal is not typed into", err, in.data)
	}
}

// switches records what the launch was asked to type, refusing as told.
type switches struct {
	asked []agentlaunch.ClaudeOptionRequest
	err   error
}

func (s *switches) SetClaudeOption(_ context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error) {
	s.asked = append(s.asked, rq)
	return nil, s.err
}

// Before a task, Claude Code's terminal gets /clear, then /model, then
// /effort, each only when the task asks and Claude Code is not on it already.
func TestPrepareClaudeCode(t *testing.T) {
	ctx := context.Background()
	running := []model.Session{{ID: 1, MachineID: 5, Kind: "claude-code", Status: "running", Effort: "high"}}
	terminal := func(rows []model.Session, in *typed, sw *switches) claudeTerminal {
		return claudeTerminal{claudeClear{sessionsFake{rows: rows}, in, 7, 9}, func() claudeOptions {
			if sw == nil {
				return nil
			}
			return sw
		}}
	}
	ids := agentlaunch.ClaudeOptionRequest{UserID: monoflake.ID(9).String(), WorkspaceID: monoflake.ID(7).String()}
	with := func(model, effort string) agentlaunch.ClaudeOptionRequest {
		rq := ids
		rq.Model, rq.Effort = model, effort
		return rq
	}

	t.Run("clears, then switches what differs", func(t *testing.T) {
		in, sw := &typed{}, &switches{}
		err := terminal(running, in, sw).prepare(ctx, mcp.TerminalPrep{Clear: true, Model: "opus", Effort: "max"})
		if err != nil || in.data != clearCommand {
			t.Fatalf("err %v, typed %q: want /clear first", err, in.data)
		}
		if want := []agentlaunch.ClaudeOptionRequest{with("opus", ""), with("", "max")}; !reflect.DeepEqual(sw.asked, want) {
			t.Errorf("asked %+v, want %+v", sw.asked, want)
		}
	})

	t.Run("types nothing Claude Code is already on", func(t *testing.T) {
		sw := &switches{}
		if err := terminal(running, &typed{}, sw).prepare(ctx, mcp.TerminalPrep{Model: "default", Effort: "high"}); err != nil || len(sw.asked) != 0 {
			t.Errorf("err %v, asked %+v: the session runs the default model on high", err, sw.asked)
		}
	})

	t.Run("a clear alone is the clear", func(t *testing.T) {
		in := &typed{}
		if err := terminal(running, in, nil).prepare(ctx, mcp.TerminalPrep{Clear: true}); err != nil || in.data != clearCommand {
			t.Errorf("err %v, typed %q", err, in.data)
		}
	})

	t.Run("a failed clear switches nothing", func(t *testing.T) {
		sw := &switches{}
		if err := terminal(nil, &typed{}, sw).prepare(ctx, mcp.TerminalPrep{Clear: true, Model: "opus"}); !errors.Is(err, errNoClaudeCode) || len(sw.asked) != 0 {
			t.Errorf("err %v, asked %+v", err, sw.asked)
		}
	})

	t.Run("with nothing typed a failure is tried again", func(t *testing.T) {
		refused := errors.New("Claude Code is waiting for an answer")
		if err := terminal(running, &typed{}, &switches{err: refused}).prepare(ctx, mcp.TerminalPrep{Model: "opus"}); !errors.Is(err, refused) {
			t.Errorf("err = %v, want the refusal", err)
		}
		if err := terminal(nil, &typed{}, &switches{}).prepare(ctx, mcp.TerminalPrep{Model: "opus"}); !errors.Is(err, errNoClaudeCode) {
			t.Errorf("err = %v, want errNoClaudeCode", err)
		}
		if err := terminal(running, &typed{}, nil).prepare(ctx, mcp.TerminalPrep{Effort: "max"}); err == nil {
			t.Error("no launch yet, nothing typed: want an error")
		}
	})

	t.Run("once something is typed a failure is let go", func(t *testing.T) {
		sw := &switches{err: errors.New("that machine is not connected")}
		if err := terminal(running, &typed{}, sw).prepare(ctx, mcp.TerminalPrep{Clear: true, Model: "opus", Effort: "max"}); err != nil || len(sw.asked) != 2 {
			t.Errorf("err %v, asked %d: a second try would clear again", err, len(sw.asked))
		}
		if err := terminal(running, &typed{}, nil).prepare(ctx, mcp.TerminalPrep{Clear: true, Model: "opus"}); err != nil {
			t.Errorf("err = %v: the clear went out with no launch to switch", err)
		}
		if err := terminal(nil, &typed{}, sw).prepare(ctx, mcp.TerminalPrep{Clear: true, Model: "opus"}); !errors.Is(err, errNoClaudeCode) {
			t.Errorf("err = %v: the clear itself failed", err)
		}
	})
}

// The launch is read once it is built, never as a typed nil before.
func TestLaunchOptions(t *testing.T) {
	var l *agentlaunch.Launcher
	opts := launchOptions(&l)
	if opts() != nil {
		t.Error("no launch yet: want nil")
	}
	l = &agentlaunch.Launcher{}
	if opts() != l {
		t.Error("want the launch once built")
	}
}
