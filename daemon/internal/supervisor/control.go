// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Reporter sends a session's state back to the backend.
type Reporter interface {
	ReportSessionState(wire.SessionState) error
}

// ProgressReporter is a Reporter that can also show a launch's progress
// before its agent has a terminal; see [Request.Progress].
type ProgressReporter interface {
	Reporter
	Progress() Progress
}

// ReservedReporter is a Reporter told once a start holds its session; see
// [Request.Reserved].
type ReservedReporter interface {
	Reporter
	Reserved()
}

// Handle acts on a control message from the backend.
//
// Every outcome is reported, including refusals. A start that is rejected and
// says nothing leaves a row sitting in "starting" forever, blocking the
// workspace's next launch — so a refusal travels back as a failed state with
// the reason in it, not as silence.
func (s *Supervisor) Handle(ctx context.Context, profile string, c wire.Control, r Reporter) error {
	switch c.Op {
	case wire.OpStartSession:
		var req wire.StartSession
		if err := json.Unmarshal(c.Body, &req); err != nil {
			return fmt.Errorf("supervisor: parse startSession: %w", err)
		}
		return s.handleStart(ctx, profile, req, r)

	case wire.OpKillSession:
		var req wire.KillSession
		if err := json.Unmarshal(c.Body, &req); err != nil {
			return fmt.Errorf("supervisor: parse killSession: %w", err)
		}
		// Only the profile's own. Another profile's session is somebody
		// else's, perhaps on another server, and is answered as gone.
		// Stopped is stopped: a restart under way does not start it again.
		if err := s.Drop(profile, req.SessionID); err != nil {
			return err
		}
		if s.Owns(profile, req.SessionID) {
			if err := s.Kill(req.SessionID); err != nil && !errors.Is(err, ErrNoSuchSession) {
				return err
			}
		}
		// Reported even when the session was already gone: the backend asked
		// for it to be dead, and it is.
		return r.ReportSessionState(wire.SessionState{
			SessionID: req.SessionID,
			State:     string(StateKilled),
		})

	case wire.OpRemoveForkDir:
		var req wire.RemoveForkDir
		if err := json.Unmarshal(c.Body, &req); err != nil {
			return fmt.Errorf("supervisor: parse removeForkDir: %w", err)
		}
		forks, err := s.forks()
		if err != nil {
			return err
		}
		remove := s.RemoveDir
		if remove == nil {
			remove = RemoveForkDir
		}
		return remove(forks, req.ForkID)

	default:
		// An op from a newer backend is ignored rather than fatal. Dropping
		// the connection over an unrecognised message would make every new
		// control op a breaking change for daemons in the field.
		return nil
	}
}

func (s *Supervisor) handleStart(ctx context.Context, profile string, req wire.StartSession, r Reporter) error {
	fail := func(err error) error {
		// The reason reaches the person, not just the log. "Working directory
		// does not exist: /srv/app" is actionable; "failed to start" is not.
		if reportErr := r.ReportSessionState(wire.SessionState{
			SessionID: req.SessionID,
			State:     string(StateFailed),
			Error:     err.Error(),
			Kind:      req.Kind,
		}); reportErr != nil {
			return errors.Join(err, reportErr)
		}
		// Returning nil: the start failed, but handling it did not. A returned
		// error here would close the socket, which would turn one bad launch
		// into every session on the machine losing its connection.
		return nil
	}

	var reserved func()
	if rr, ok := r.(ReservedReporter); ok {
		reserved = rr.Reserved
	}
	sess, err := s.Start(ctx, profile, Request{
		ID:   req.SessionID,
		Kind: Kind(req.Kind),
		Params: Params{
			Workspace:       req.Workspace,
			ServerName:      req.ServerName,
			Model:           req.Model,
			Effort:          req.Effort,
			Autocompact:     req.Autocompact,
			Agent:           req.Agent,
			Mode:            req.Mode,
			AllowUnverified: req.AllowUnverified,
			ACPVersion:      req.ACPVersion,
			AuthMethod:      req.AuthMethod,
		},
		Dir:        req.Dir,
		MCPURL:     req.MCPURL,
		CoreMCPURL: req.CoreMCPURL,
		Fork:       req.Fork,
		Progress:   progressOf(r),
		Reserved:   reserved,
		Cols:       req.Cols,
		Rows:       req.Rows,
	})
	if err != nil {
		return fail(err)
	}

	if err := r.ReportSessionState(wire.SessionState{
		SessionID: req.SessionID,
		State:     string(StateRunning),
		Dir:       sess.Dir,
		Kind:      req.Kind,
	}); err != nil {
		return err
	}

	// Watch for the end and report that too, so a session that dies on its own
	// does not sit in the UI as running forever.
	go func() {
		s.awaitEnd(sess)
		if sess.HandedOver() {
			return // it is coming back, and its row has to be there when it does
		}
		state, code, _ := sess.State()
		_ = r.ReportSessionState(wire.SessionState{
			SessionID: req.SessionID,
			State:     string(state),
			ExitCode:  &code,
			Kind:      req.Kind,
		})
	}()
	return nil
}

// awaitEnd blocks until a session has ended and its state has been recorded.
//
// It waits on the session rather than on the pseudo-terminal. Waiting on the
// terminal would wake at the same instant as the goroutine that records what
// happened, and reporting whichever won would sometimes report a session that
// has just exited as still running — a flake that failed roughly three runs in
// five, and only on a machine slow enough to lose the race.
func (s *Supervisor) awaitEnd(sess *Session) {
	<-sess.Ended()
}

// progressOf is r's [ProgressReporter.Progress], or nil when it has none.
func progressOf(r Reporter) Progress {
	if pr, ok := r.(ProgressReporter); ok {
		return pr.Progress()
	}
	return nil
}
