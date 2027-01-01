// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const (
	// Longer than a launch the machine never heard of holds its workspace
	// (machine.StartGrace), as one does that a stopping server left behind.
	startAgainWait = 90 * time.Second
	startAgainPoll = 2 * time.Second
	// How long one attempt keeps the others off, renewed at each poll: also
	// how long a failed one, or a stopped instance's, is left before another.
	startAgainHold = 30 * time.Second
)

// StartAgain launches a session that has ended once more, on its machine and
// with what it was launched with, so the agent gets a new token. Of several
// callers one launches, and none once the session is forgotten. A launch is
// refused while the ended agent's connection is still being taken down, so a
// busy answer is asked again for up to startAgainWait. If the workspace has the
// agent running by then, somebody else started it, and that is as good.
//
// entity.ErrStartLater, bare or wrapping what failed, says to keep the
// session: nothing was started, and it may be by a later call. Any other error
// is final.
func (l *Launcher) StartAgain(ctx context.Context, userID string, s entity.SessionView) error {
	rq := requestOf(userID, s)
	rq.startedFor, _ = stoppedFor(s.TokenKey, l.TokenKey)
	wait, poll := l.AgainWait, l.AgainPoll
	if wait == 0 {
		wait, poll = startAgainWait, startAgainPoll
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	holder, machineID := rand.Text(), monoflake.IDFromBase62(s.MachineID).Int64()
	// claim takes, or keeps, the start: an error says to leave it.
	claim := func() error {
		held, err := l.Crud.ClaimRestart(ctx, s.ID, holder, startAgainHold)
		if err != nil {
			return fmt.Errorf("%w: %w", entity.ErrStartLater, err)
		}
		if !held {
			return entity.ErrStartLater
		}
		return nil
	}
	for {
		if err := claim(); err != nil {
			return err
		}
		// Gone, or on another instance's socket by now: that one may take it
		// at once.
		if !l.reaches(machineID) {
			l.Crud.ReleaseRestart(ctx, s.ID, holder)
			return entity.ErrStartLater
		}
		_, err := l.launch(ctx, rq, claim, nil)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, entity.ErrStartLater): // not ours to start any more
			return err
		case errors.Is(err, entity.ErrLaunchInvalid), errors.Is(err, entity.ErrLaunchNoFolder), errors.Is(err, entity.ErrNotFound):
			return err
		case !errors.Is(err, entity.ErrLaunchBusy):
			return fmt.Errorf("%w: %w", entity.ErrStartLater, err)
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

// requestOf is the launch of a session's agent again, on its machine and with
// what it was launched with.
func requestOf(userID string, s entity.SessionView) Request {
	rq := Request{
		UserID: userID, WorkspaceID: s.WorkspaceID, MachineID: s.MachineID, Kind: s.Kind,
		Model: s.Model, Effort: s.Effort, Autocompact: s.Autocompact, Mode: s.Mode, AllowUnverified: s.AllowUnverified,
		Cols: uint16(s.Cols), Rows: uint16(s.Rows),
	}
	if s.Kind == "acp-gateway" {
		rq.Agent = s.Agent // Claude Code's is its kind
	}
	return rq
}

// reaches reports whether this instance holds the machine's socket.
func (l *Launcher) reaches(machineID int64) bool {
	if l.Machines == nil {
		return false
	}
	_, err := l.Machines.Get(machineID)
	return err == nil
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
