// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/internal/update"
)

// HandOverGrace is how long the agents get to go before the daemon restarts.
const HandOverGrace = 5 * time.Second

// ErrNotRestarted means the agents were stopped and the daemon did not
// restart, so this process has to start them again itself.
var ErrNotRestarted = errors.New("the daemon stopped its agents and could not restart")

// RetryEvery is how often an update tries again while an agent is starting.
const RetryEvery = 15 * time.Second

// calledOff is a restart that did not happen after the agents were stopped:
// what to start again, and which agents would not stop.
type calledOff struct {
	sessions []restore.Session
	stuck    []stuckAgent
	cause    error
	// broughtBack is called once the sessions are started again.
	broughtBack func()
}

// stuckAgent is one that would not stop, and why.
type stuckAgent struct {
	profile string
	why     error
}

func (c *calledOff) Error() string   { return errors.Join(ErrNotRestarted, c.cause).Error() }
func (c *calledOff) Unwrap() []error { return []error{ErrNotRestarted, c.cause} }

// toldTo is err as the server of profile may read it: the folder of another
// account's agent is not named to it.
func toldTo(profile string, err error) string {
	var off *calledOff
	if !errors.As(err, &off) || len(off.stuck) == 0 {
		return err.Error()
	}
	why := []error{ErrNotRestarted}
	others := false
	for _, s := range off.stuck {
		if s.profile == profile {
			why = append(why, s.why)
		} else {
			others = true
		}
	}
	if others {
		why = append(why, errors.New("an agent of another account on this machine could not be stopped"))
	}
	return errors.Join(why...).Error()
}

// Restarter stops this daemon and starts it again, agents included.
//
//	write the note → stop the agents → install (an update only) → restart
//
// The note goes to disk before anything is stopped because the process
// holding it in memory is the process about to be replaced.
type Restarter struct {
	// BinaryPath is what is started again.
	BinaryPath string
	// Version is what is running now.
	Version string
	// StateDir is where the restore note is written.
	StateDir string

	Supervisor *supervisor.Supervisor
	Log        *slog.Logger
	// Waiting are the sessions named to come back that nothing has started,
	// such as on a machine the server holds. Nil has none.
	Waiting func() []restore.Session

	// Mode is how the daemon comes back, resolved at construction from the
	// environment the supervisor sets.
	Mode update.Mode
	// Restart is the handover, injected so everything up to it can be tested
	// without a test binary that replaces itself.
	Restart func(update.Mode, string, []string) error
	// Grace bounds the wait for the agents to go; zero is HandOverGrace.
	Grace time.Duration
	// Retry is the pause before an update tries again; zero is RetryEvery.
	Retry time.Duration
	// Life is the daemon's, which an update waits as long as: the connection
	// that approved it may not last. Nil waits as long as the caller does.
	Life context.Context
}

// claim takes the daemon's one restart. An update waits until no agent is
// starting; a person who asked for a restart is told to ask again.
func (r *Restarter) claim(ctx context.Context, reason string) (func(), error) {
	if r.Life != nil {
		ctx = r.Life
	}
	for {
		done, err := r.Supervisor.BeginRestart()
		if reason != "update" || !errors.Is(err, supervisor.ErrStarting) {
			return done, err
		}
		r.Log.Info("an agent is just starting; the update is tried again")
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(cmp.Or(r.Retry, RetryEvery)):
		}
	}
}

// Now restarts the daemon as it is. It returns only on failure.
func (r *Restarter) Now(ctx context.Context) error {
	return r.handOver(ctx, "restart", "", nil, nil)
}

// handOver does the part an update and a restart share. install runs once the
// agents have gone and undo if the restart then fails; both are nil for a
// restart.
func (r *Restarter) handOver(ctx context.Context, reason, to string, install, undo func() error) (failed error) {
	// Held until the process is replaced, so given up only on failure.
	done, err := r.claim(ctx, reason)
	if err != nil {
		return err
	}
	defer func() {
		if failed == nil {
			return
		}
		// Removed before the claim is given up: a later start must not act on
		// it, and a later restart writes its own.
		if _, err := restore.Take(r.StateDir, time.Now()); err != nil {
			r.Log.Warn("could not remove the note of the sessions to start again", "error", err)
		}
		// No other restart until those stopped for this one are back: taken
		// before the claim is given up, and held by whoever brings them back.
		var off *calledOff
		if errors.As(failed, &off) {
			off.broughtBack = r.Supervisor.Restoring()
		}
		done()
	}()
	var waiting []restore.Session
	if r.Waiting != nil {
		waiting = r.Waiting()
	}
	// Those of them written to the note: the links still hold them, so a
	// restart called off has nothing of theirs to bring back.
	kept := map[uint64]bool{}
	for _, s := range waiting {
		kept[s.ID] = !r.Supervisor.Dropped(s.Profile, s.ID)
	}
	waiting = slices.DeleteFunc(waiting, func(s restore.Session) bool { return !kept[s.ID] })
	if lost := slices.DeleteFunc(r.Supervisor.Unstarted(), func(id uint64) bool { return kept[id] }); len(lost) > 0 {
		r.Log.Warn("agents still waiting for their connection are not started again after this restart", "sessions", lost)
	}
	live := r.Supervisor.Live()
	note := restore.File{
		Reason:      reason,
		FromVersion: r.Version,
		Sessions:    make([]restore.Session, 0, len(live)),
	}
	for _, sess := range live {
		// A login waits on a person's code, which a new process cannot take
		// over: it stops, and is not started again.
		if sess.Kind == supervisor.KindACPLogin {
			continue
		}
		note.Sessions = append(note.Sessions, restore.Session{
			ID:              sess.ID,
			Profile:         r.Supervisor.Profile(sess.ID),
			Kind:            string(sess.Kind),
			Dir:             sess.Dir,
			Workspace:       sess.Params.Workspace,
			ServerName:      sess.Params.ServerName,
			Model:           sess.Params.Model,
			Effort:          sess.Params.Effort,
			Autocompact:     sess.Params.Autocompact,
			Agent:           sess.Params.Agent,
			Mode:            sess.Params.Mode,
			AllowUnverified: sess.Params.AllowUnverified,
			ACPVersion:      sess.Params.ACPVersion,
			Cols:            sess.Cols,
			Rows:            sess.Rows,
		})
	}
	note.Sessions = append(note.Sessions, waiting...)
	if err := restore.Write(r.StateDir, note); err != nil {
		// Refused rather than pressed on with: stopping sessions that have
		// not been written down loses them.
		return err
	}

	r.Log.Warn("restarting agentrqd; its sessions are stopped and started again",
		"reason", reason, "from", r.Version, "to", to, "sessions", len(note.Sessions))

	grace := r.Grace
	if grace <= 0 {
		grace = HandOverGrace
	}
	// Not the connection's context: one that drops must not leave agents
	// half stopped.
	live, stuck := r.Supervisor.HandOver(context.WithoutCancel(ctx), grace)

	// Only what was stopped to be started again stays in the note: not one
	// somebody asked to stop, and not one that would not go, which started
	// again would be two in one folder.
	back := maps.Clone(kept)
	var why []error
	var stayed []stuckAgent
	for _, sess := range live {
		back[sess.ID] = sess.HandedOver()
		if err, still := stuck[sess.ID]; still {
			err = fmt.Errorf("the agent in %s could not be stopped: %w", sess.Dir, err)
			why = append(why, err)
			stayed = append(stayed, stuckAgent{profile: r.Supervisor.Profile(sess.ID), why: err})
		}
	}
	off := func(cause error) error {
		stopped := slices.DeleteFunc(slices.Clone(note.Sessions), func(s restore.Session) bool { return kept[s.ID] })
		return &calledOff{sessions: stopped, stuck: stayed, cause: cause}
	}
	// prune takes out of the note what must not come back, as it stands now. A
	// note that cannot be rewritten still names them: nothing restarts on it.
	prune := func() error {
		written := len(note.Sessions)
		note.Sessions = slices.DeleteFunc(note.Sessions, func(s restore.Session) bool { return !back[s.ID] || r.Supervisor.Dropped(s.Profile, s.ID) })
		if len(note.Sessions) == written {
			return nil
		}
		if err := restore.Write(r.StateDir, note); err != nil {
			return fmt.Errorf("could not save which agents to start again: %w", err)
		}
		return nil
	}
	saved := prune()
	if len(stuck) > 0 || saved != nil {
		return off(errors.Join(append(why, saved)...))
	}

	// undone puts back what install replaced, for a restart called off after it.
	undone := func(err error) error {
		if undo != nil {
			if undoErr := undo(); undoErr != nil {
				return off(errors.Join(err, undoErr))
			}
		}
		return off(err)
	}
	if install != nil {
		if err := install(); err != nil {
			return off(err)
		}
	}
	// The last word on the note: no stop is taken after it.
	r.Supervisor.Seal()
	if err := prune(); err != nil {
		return undone(err)
	}
	if err := r.Restart(r.Mode, r.BinaryPath, restartArgs()); err != nil {
		r.Log.Error("the daemon could not restart", "error", err)
		return undone(err)
	}
	return nil
}
