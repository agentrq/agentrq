// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
)

const (
	// Well past what a daemon gives an agent to leave before it kills it, and
	// within machine.StartGrace, which keeps the new session's row meanwhile.
	endWait = 30 * time.Second
	endPoll = 200 * time.Millisecond
)

// RestartRequest names a running session to restart. IDs are base62.
type RestartRequest struct {
	UserID    string
	SessionID string
	// Cols and Rows size the new terminal; zero keeps the old one's.
	Cols, Rows uint16
}

// Restart stops a session's agent and starts it again, on the same machine and
// with what it was launched with, as a new session in the old one's place: it
// takes no new one, so no limit on how many run refuses it. Whatever else
// would refuse the start does so before anything is stopped. Of two restarts
// of one session, on any instance, one goes on.
func (l *Launcher) Restart(ctx context.Context, rq RestartRequest) (*entity.CreateSessionResponse, error) {
	return l.restart(ctx, rq, false)
}

// restart is Restart. With check it only refuses what Restart would: nothing
// is stopped or started, and both results are nil.
func (l *Launcher) restart(ctx context.Context, rq RestartRequest, check bool) (*entity.CreateSessionResponse, error) {
	got, err := l.Crud.GetSession(ctx, entity.GetSessionRequest{UserID: rq.UserID, SessionID: rq.SessionID})
	if err != nil {
		return nil, err
	}
	s := got.Session
	if s.Kind == entity.SignInKind {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "a sign-in cannot be restarted")
	}
	// Said here for what was so when it was asked; the row is taken only if
	// it is so still. One asked to stop that runs on can be restarted, the
	// restart being asked after.
	if s.Restarting || (s.Status != machinectrl.SessionStarting && s.Status != machinectrl.SessionRunning) {
		return nil, busy(entity.NotRestartable)
	}
	// Releases before the agent was saved started the gateway too: which one
	// it was is not known, so it could be stopped and not started again.
	if s.Kind == "acp-gateway" && s.Agent == "" {
		return nil, busy("an older release started this agent and did not save which one it is, so it cannot be restarted: stop it and launch it again")
	}
	again := requestOf(rq.UserID, s)
	if rq.Cols > 0 && rq.Rows > 0 {
		again.Cols, again.Rows = rq.Cols, rq.Rows
	}
	return l.launch(ctx, again, nil, &replacing{SessionView: s, check: check})
}

// replacing is the session a launch restarts; with check, nothing is done.
type replacing struct {
	entity.SessionView
	check bool
}

// RestartAgents restarts a workspace's running agents: the one rq.Agent names,
// else every one, one after another. It
// answers the newest new session, or nil when none was running. Where one
// would be refused, none is stopped. Once they are, every one is tried, and an
// error names those restarted, so they are not asked again.
func (l *Launcher) RestartAgents(ctx context.Context, rq StopRequest) (*entity.SessionView, error) {
	if monoflake.IDFromBase62(rq.WorkspaceID).Int64() == 0 {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace to restart its agent")
	}
	active, err := l.Crud.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID:      rq.UserID,
		WorkspaceID: rq.WorkspaceID,
		Agent:       rq.Agent,
	})
	if err != nil {
		return nil, err
	}
	// The one asking may be among them, and its request end with it.
	ctx = context.WithoutCancel(ctx)
	sessions := active.Sessions
	// One alone is checked as it is restarted.
	if len(sessions) > 1 {
		for _, s := range sessions {
			if _, err := l.restart(ctx, RestartRequest{UserID: rq.UserID, SessionID: s.ID}, true); err != nil {
				return nil, err
			}
		}
	}
	var newest *entity.SessionView
	var restarted, failed []string
	var refused error
	for _, s := range sessions {
		res, err := l.Restart(ctx, RestartRequest{UserID: rq.UserID, SessionID: s.ID})
		if err != nil {
			failed = append(failed, entity.SessionAgent(s.Kind, s.Agent))
			if refused == nil {
				refused = err
			}
			continue
		}
		restarted = append(restarted, entity.SessionAgent(s.Kind, s.Agent))
		newest = &res.Session
	}
	switch {
	case refused == nil:
		return newest, nil
	case newest == nil:
		return nil, refused
	}
	// A database's error is put in the page's words here, or the whole answer
	// would be replaced by them, and what was restarted with it.
	return nil, fmt.Errorf("restarted %s, but not %s: %w", strings.Join(restarted, ", "), strings.Join(failed, ", "),
		dberr.Public(refused, "[launch] restarting an agent failed in the database"))
}

// end stops old, marked as being restarted, and returns once its machine says
// it ended: nil to take its place, an error when it is still there or is no
// longer wanted.
func (l *Launcher) end(ctx context.Context, userID string, old *entity.SessionView) error {
	wait, poll := l.endWaits()
	// From before the stop, which may itself wait for the machine.
	deadline := time.After(wait)

	err := machinectrl.Stop(ctx, l.Machines, monoflake.IDFromBase62(old.MachineID).Int64(), old.ID)
	// Unanswered, the kill was sent all the same: what the row says decides.
	unanswered := errors.Is(err, machinectrl.ErrStopUnanswered)
	if err != nil && !unanswered {
		var still *machinectrl.StillRunningError
		switch {
		case errors.As(err, &still):
			return entity.NewLaunchError(entity.ErrLaunchStillRunning, still.Error())
		case errors.Is(err, machinectrl.ErrNotConnected):
			return busy("that machine is not connected")
		}
		return entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}
	line := auditedFor(ctx, audit.MachineTerminalStop, userID).Str("workspace_id", old.WorkspaceID).Str("machine_id", old.MachineID).
		Str("session_id", old.ID).Str("cause", "restart")
	if unanswered {
		line = line.Bool("confirmed", false)
	}
	line.Msg("terminal stopped")

	for {
		got, err := l.Crud.GetSession(ctx, entity.GetSessionRequest{UserID: userID, SessionID: old.ID})
		switch {
		// Somebody may have asked it to stop while the restart waited: the row
		// says so, or has gone with the agent.
		case errors.Is(err, entity.ErrNotFound) || err == nil && got.Session.StopAsked:
			return busy("the agent was asked to stop, so it was not started again")
		case err != nil:
			zlog.Warn().Err(err).Str("session", old.ID).Msg("[launch] could not read whether the restarted agent has ended")
		case got.Session.EndedAt != nil:
			return nil
		}
		select {
		case <-deadline:
			return busy("the agent has not stopped yet, so it was not started again. It should stop once its machine answers again")
		case <-time.After(poll):
		}
	}
}

// endWaits are how long a restart waits for an agent to end, and how often it
// looks.
func (l *Launcher) endWaits() (wait, poll time.Duration) {
	if l.EndWait == 0 {
		return endWait, endPoll
	}
	return l.EndWait, l.EndPoll
}
