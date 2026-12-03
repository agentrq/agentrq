// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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
