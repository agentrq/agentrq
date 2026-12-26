// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const (
	// Longer than a launch the machine never heard of holds its workspace
	// (machine.StartGrace), as one does that a stopping server left behind.
	startAgainWait = 90 * time.Second
	startAgainPoll = 2 * time.Second
)

// StartAgain launches a session that has ended once more, on its machine and
// with what it was launched with, so the agent gets a new token. A launch is
// refused while the ended agent's connection is still being taken down, so a
// busy answer is asked again for up to startAgainWait. If the workspace has the
// agent running by then, somebody else started it, and that is as good.
func (l *Launcher) StartAgain(ctx context.Context, userID string, s entity.SessionView) error {
	rq := Request{
		UserID: userID, WorkspaceID: s.WorkspaceID, MachineID: s.MachineID, Kind: s.Kind,
		Model: s.Model, Effort: s.Effort, Autocompact: s.Autocompact, Mode: s.Mode, AllowUnverified: s.AllowUnverified,
		Cols: uint16(s.Cols), Rows: uint16(s.Rows),
	}
	if s.Kind == "acp-gateway" {
		rq.Agent = s.Agent // Claude Code's is its kind
	}
	wait, poll := l.AgainWait, l.AgainPoll
	if wait == 0 {
		wait, poll = startAgainWait, startAgainPoll
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		_, err := l.Launch(ctx, rq)
		if err == nil || !errors.Is(err, entity.ErrLaunchBusy) {
			return err
		}
		select {
		case <-ctx.Done():
			if l.runs(context.WithoutCancel(ctx), rq) {
				return nil
			}
			return err
		case <-time.After(poll):
		}
	}
}

// runs reports whether the workspace has the agent rq asks for on a machine.
func (l *Launcher) runs(ctx context.Context, rq Request) bool {
	agent := ""
	if entity.SeveralAgents {
		agent = entity.SessionAgent(rq.Kind, rq.Agent)
	}
	active, err := l.Crud.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{UserID: rq.UserID, WorkspaceID: rq.WorkspaceID, Agent: agent})
	return err == nil && active != nil
}
