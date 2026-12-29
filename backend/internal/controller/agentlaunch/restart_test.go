// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mustafaturan/monoflake"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/daemon/wire"
)

var (
	session7  = monoflake.ID(7).String()
	stoppedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
)

// restartable is a launcher whose workspace runs session 7 on machine 5,
// which says it has ended once it is asked to stop.
func restartable(caps ...string) (*Launcher, *fakeCrud, *conn, *entity.SessionView) {
	l, crud, c := launcher(caps...)
	old := &entity.SessionView{
		ID: session7, MachineID: machine5, WorkspaceID: workspace1, Kind: "claude-code", Agent: "claude-code",
		Status: machinectrl.SessionRunning, Model: "opus", Cols: 100, Rows: 30,
	}
	l.EndWait, l.EndPoll = time.Second, time.Millisecond
	crud.active = old
	crud.machine.Sessions = 1
	crud.read = func(string) (entity.SessionView, error) {
		s := *old
		if len(c.sent) > 0 { // asked to stop
			s.EndedAt = &stoppedAt
		}
		return s, nil
	}
	return l, crud, c, old
}

func restartOf(id string) RestartRequest { return RestartRequest{UserID: "user-1", SessionID: id} }

func ops(c *conn) []wire.Op {
	var out []wire.Op
	for _, m := range c.sent {
		out = append(out, m.Op)
	}
	return out
}

// The old agent is stopped, then the new one is started as the old one was, in
// its place: over every limit on how many run, and with the agent connected.
func TestRestart_TakesTheOldOnesPlace(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	l.Agents = fakeAgents{connected: true}
	l.License = limits(license.Limits{MaxRunningAgentsPerUser: 1})
	crud.liveAgents = 5
	crud.machine.SessionLimit = 1

	res, err := l.Restart(t.Context(), restartOf(session7))
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.ID != session9 {
		t.Errorf("session = %+v", res.Session)
	}
	if got := ops(c); len(got) != 2 || got[0] != wire.OpKillSession || got[1] != wire.OpStartSession {
		t.Fatalf("sent %v, want a kill then a start", got)
	}
	var k wire.KillSession
	var s wire.StartSession
	_ = json.Unmarshal(c.sent[0].Body, &k)
	_ = json.Unmarshal(c.sent[1].Body, &s)
	if k.SessionID != 7 || s.SessionID != 9 || s.Model != "opus" || s.Cols != 100 || s.Rows != 30 {
		t.Errorf("killed %d, started %+v", k.SessionID, s)
	}
	if len(crud.created) != 1 || crud.created[0].Replaces != session7 || crud.created[0].Restart ||
		crud.created[0].ReplacesHolder == "" || crud.created[0].ReplacesHolder != crud.marked[session7] {
		t.Errorf("created %+v, marked %v", crud.created, crud.marked)
	}
	// Nobody's launch, and nobody's stop.
	if len(crud.counted) != 0 || len(crud.killed) != 0 || len(crud.stopAsked) != 0 {
		t.Errorf("counted %+v, killed %+v, stop asked %v", crud.counted, crud.killed, crud.stopAsked)
	}
}

func TestRestart_SizesTheNewTerminal(t *testing.T) {
	l, _, c, _ := restartable(wire.CapabilityClaudeOptions)
	rq := restartOf(session7)
	rq.Cols, rq.Rows = 180, 50
	if _, err := l.Restart(t.Context(), rq); err != nil {
		t.Fatal(err)
	}
	var s wire.StartSession
	_ = json.Unmarshal(c.sent[1].Body, &s)
	if s.Cols != 180 || s.Rows != 50 {
		t.Errorf("started %+v", s)
	}
}

// Whatever would refuse the start does so before the old agent is touched.
func TestRestart_RefusedBeforeAnythingIsStopped(t *testing.T) {
	down := errors.New("database unavailable")
	for name, tc := range map[string]struct {
		change func(*Launcher, *fakeCrud, *entity.SessionView)
		kind   error
		want   string
	}{
		"it has ended":                 {func(_ *Launcher, _ *fakeCrud, s *entity.SessionView) { s.Status = machinectrl.SessionExited }, entity.ErrLaunchBusy, entity.NotRestartable},
		"a restart of it is under way": {func(_ *Launcher, _ *fakeCrud, s *entity.SessionView) { s.Restarting = true }, entity.ErrLaunchBusy, entity.NotRestartable},
		"its machine is away":          {func(_ *Launcher, _ *fakeCrud, s *entity.SessionView) { s.Status = "away" }, entity.ErrLaunchBusy, entity.NotRestartable},
		"which agent it runs was not saved": {func(_ *Launcher, _ *fakeCrud, s *entity.SessionView) { s.Kind, s.Agent = "acp-gateway", "" }, entity.ErrLaunchBusy,
			"an older release started this agent and did not save which one it is, so it cannot be restarted: stop it and launch it again"},
		"it is a sign-in":         {func(_ *Launcher, _ *fakeCrud, s *entity.SessionView) { s.Kind = "acp-login" }, entity.ErrLaunchInvalid, "a sign-in cannot be restarted"},
		"the machine is silent":   {func(l *Launcher, _ *fakeCrud, _ *entity.SessionView) { l.Machines = machinectrl.NewRegistry("x") }, entity.ErrLaunchBusy, "that machine is not connected"},
		"the machine is disabled": {func(_ *Launcher, f *fakeCrud, _ *entity.SessionView) { f.machine.Enabled = false }, entity.ErrLaunchBusy, "that machine is disabled"},
		"the machine's limit was lowered": {func(_ *Launcher, f *fakeCrud, _ *entity.SessionView) {
			f.machine.SessionLimit, f.machine.Sessions = 1, 2
		}, entity.ErrLaunchBusy, "2 agents already running on this machine, and the limit is 1"},
		"the folder is gone": {func(_ *Launcher, f *fakeCrud, _ *entity.SessionView) { f.workspace.WorkingDirectory = "" }, entity.ErrLaunchNoFolder, "set this workspace's working directory before launching an agent"},
		"another restart of it is under way": {func(l *Launcher, _ *fakeCrud, _ *entity.SessionView) {
			l.claim(launchKey{workspaceID: 1, agent: "claude-code"})
		}, entity.ErrLaunchBusy, entity.NotRestartable},
	} {
		t.Run(name, func(t *testing.T) {
			l, crud, c, old := restartable(wire.CapabilityClaudeOptions)
			tc.change(l, crud, old)
			_, err := l.Restart(t.Context(), restartOf(session7))
			wantRefusal(t, err, tc.kind, tc.want)
			if len(c.sent) != 0 || len(crud.created) != 0 || len(crud.marked) != 0 {
				t.Errorf("sent %v, created %+v, marked %v", ops(c), crud.created, crud.marked)
			}
		})
	}

	// A session that is not the caller's, or a read or write that fails.
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	crud.refuse = func(string) (bool, error) { return false, down }
	if _, err := l.Restart(t.Context(), restartOf(session7)); !errors.Is(err, down) {
		t.Errorf("err = %v", err)
	}
	crud.refuse = func(string) (bool, error) { return false, nil } // another restart has it
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, entity.NotRestartable)
	crud.read = func(string) (entity.SessionView, error) { return entity.SessionView{}, entity.ErrNotFound }
	if _, err := l.Restart(t.Context(), restartOf(session7)); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	if len(c.sent) != 0 || len(crud.created) != 0 || len(crud.abandoned) != 0 {
		t.Errorf("sent %v, created %+v, abandoned %v", ops(c), crud.created, crud.abandoned)
	}
}

// reconnecting is a daemon that another replaces as it takes the kill.
type reconnecting struct {
	*conn
	reg  *machinectrl.Registry
	next *conn
}

func (r reconnecting) Send(f wire.Frame) error {
	r.reg.Add(5, r.next)
	return r.conn.Send(f)
}

// The start goes to the daemon the checks were made of, or to none: the one
// that connected meanwhile may be too old for it.
func TestRestart_TheMachineReconnects(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	next := &conn{}
	first := reconnecting{conn: c, reg: l.Machines, next: next}
	l.Machines.Add(5, first)
	l.Machines.SetCapabilities(5, first, []string{wire.CapabilityClaudeOptions})
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "the agent was stopped, but its machine reconnected meanwhile, so it was not started again: start it from its workspace")
	if !slices.Equal(ops(c), []wire.Op{wire.OpKillSession}) || len(next.sent) != 0 || len(crud.created) != 0 || len(crud.abandoned) != 1 {
		t.Errorf("sent %v, then %v, created %+v", ops(c), ops(next), crud.created)
	}
}

// socket fails at the frame numbered failAt, counted from 1.
type socket struct {
	*conn
	failAt, n int
}

func (s *socket) Send(f wire.Frame) error {
	if s.n++; s.n == s.failAt {
		return errors.New("socket closed")
	}
	return s.conn.Send(f)
}

// Where the old agent cannot be stopped, does not end, or is asked to stop, the
// new one is not started and the mark is taken off.
func TestRestart_NotStartedUnlessTheOldOneEnds(t *testing.T) {
	asked := "the agent was asked to stop, so it was not started again"
	for name, tc := range map[string]struct {
		change func(*Launcher, *fakeCrud, *conn)
		kind   error
		want   string
	}{
		"the kill cannot be sent": {func(l *Launcher, _ *fakeCrud, c *conn) { l.Machines.Add(5, &socket{conn: c, failAt: 1}) },
			entity.ErrLaunchUnreachable, "could not reach that machine"},
		"the machine goes as it is taken": {func(l *Launcher, _ *fakeCrud, _ *conn) {
			l.Number = func(context.Context, string) (int64, error) { l.Machines.Drop(5); return 0, nil }
		},
			entity.ErrLaunchBusy, "that machine is not connected"},
		"it does not end": {func(l *Launcher, f *fakeCrud, _ *conn) {
			l.EndWait = 10 * time.Millisecond
			read := f.read
			f.read = func(id string) (entity.SessionView, error) {
				s, err := read(id)
				s.EndedAt = nil
				return s, err
			}
		}, entity.ErrLaunchBusy, "the agent has not stopped yet, so it was not started again. It should stop once its machine answers again"},
		"it was asked to stop meanwhile": {func(_ *Launcher, f *fakeCrud, c *conn) {
			read := f.read
			f.read = func(id string) (entity.SessionView, error) {
				s, err := read(id)
				s.StopAsked = len(c.sent) > 0
				return s, err
			}
		}, entity.ErrLaunchBusy, asked},
		"its row has gone, stopped meanwhile": {func(_ *Launcher, f *fakeCrud, c *conn) {
			read := f.read
			f.read = func(id string) (entity.SessionView, error) {
				if len(c.sent) > 0 {
					return entity.SessionView{}, entity.ErrNotFound
				}
				return read(id)
			}
		}, entity.ErrLaunchBusy, asked},
	} {
		t.Run(name, func(t *testing.T) {
			l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
			tc.change(l, crud, c)
			l.Machines.SetCapabilities(5, mustGet(t, l), []string{wire.CapabilityClaudeOptions})
			_, err := l.Restart(t.Context(), restartOf(session7))
			wantRefusal(t, err, tc.kind, tc.want)
			for _, op := range ops(c) {
				if op == wire.OpStartSession {
					t.Errorf("started all the same: %v", ops(c))
				}
			}
			if len(crud.created) != 0 || !slices.Equal(crud.abandoned, []string{session7}) {
				t.Errorf("created %+v, abandoned %v", crud.created, crud.abandoned)
			}
		})
	}
}

// Once the old agent has ended, a place that cannot be taken starts nothing,
// and a start that cannot be sent is recorded as failed.
func TestRestart_TheNewOneCannotBeStarted(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	crud.createErr = errors.New("database unavailable")
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "the agent was stopped, but could not be started again: start it from its workspace")
	if len(c.sent) != 1 || !slices.Equal(crud.abandoned, []string{session7}) {
		t.Errorf("sent %v, abandoned %v", ops(c), crud.abandoned)
	}

	l, crud, c, _ = restartable(wire.CapabilityClaudeOptions)
	l.Machines.Add(5, &socket{conn: c, failAt: 2})
	l.Machines.SetCapabilities(5, mustGet(t, l), []string{wire.CapabilityClaudeOptions})
	_, err = l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchUnreachable, "the agent was stopped, but could not be started again: could not reach that machine")
	if len(crud.failed) != 1 || crud.failed[0].SessionID != session9 {
		t.Errorf("failed %+v", crud.failed)
	}
}

func mustGet(t *testing.T, l *Launcher) machinectrl.Conn {
	t.Helper()
	c, err := l.Machines.Get(5)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The old agent has ended by the time the new one's token is minted.
func TestRestart_ATokenThatFailsSaysTheAgentWasStopped(t *testing.T) {
	l, _, _, _ := restartable(wire.CapabilityClaudeOptions)
	l.Tokens = fakeTokens{err: errDatabaseDown}
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "the agent was stopped, but could not be started again: start it from its workspace")
}

// A read that fails while it waits is read again.
func TestRestart_ReadsThatFail(t *testing.T) {
	l, crud, _, _ := restartable(wire.CapabilityClaudeOptions)
	read, n := crud.read, 0
	crud.read = func(id string) (entity.SessionView, error) {
		if n++; n == 2 {
			return entity.SessionView{}, errors.New("database unavailable")
		}
		return read(id)
	}
	// The two after the wait look for a stop around the start.
	if _, err := l.Restart(t.Context(), restartOf(session7)); err != nil || n != 5 {
		t.Errorf("err = %v after %d reads", err, n)
	}
}

// An agent may restart itself: its request ends with it.
func TestRestart_GoesOnWhenTheCallerIsGone(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	l.EndWait, l.EndPoll = 0, 0 // the defaults
	ctx, cancel := context.WithCancel(t.Context())
	read := crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		if len(c.sent) > 0 {
			cancel()
		}
		return read(id)
	}
	if _, err := l.Restart(ctx, restartOf(session7)); err != nil {
		t.Fatal(err)
	}
	if got := ops(c); len(got) != 2 {
		t.Errorf("sent %v", got)
	}
}

// Every running agent of the workspace is restarted, and none is not an error.
func TestRestartAgents(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	got, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if err != nil || got == nil || got.ID != session9 {
		t.Fatalf("restarted %+v, %v", got, err)
	}
	if len(ops(c)) != 2 {
		t.Errorf("sent %v", ops(c))
	}

	crud.active = nil
	if got, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1}); got != nil || err != nil {
		t.Errorf("with none running: %+v, %v", got, err)
	}
	if _, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1"}); !errors.Is(err, entity.ErrLaunchInvalid) {
		t.Errorf("no workspace named: %v", err)
	}
	crud.activeErr = errors.New("database unavailable")
	if _, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1}); !errors.Is(err, crud.activeErr) {
		t.Errorf("err = %v", err)
	}

	// Refused alone, the refusal is said as it is.
	l, _, _, _ = restartable(wire.CapabilityClaudeOptions)
	l.Machines.Drop(5)
	if _, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1}); err == nil || strings.Contains(err.Error(), "restarted") {
		t.Errorf("err = %v", err)
	}
}

// three is a workspace running session 7 and two ACP agents beside it.
func three(t *testing.T) (*Launcher, *fakeCrud, *conn, func(int64) entity.SessionView) {
	l, crud, c, old := restartable(wire.CapabilityClaudeOptions, wire.CapabilityACPVersion)
	l.ACPEnabled = func(string) bool { return true }
	acp := func(id int64) entity.SessionView {
		s := *old
		s.ID, s.Kind, s.Agent = monoflake.ID(id).String(), "acp-gateway", "codex-acp"
		return s
	}
	first, read := acp(901), crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		for _, n := range []int64{901, 902} {
			if id == acp(n).ID {
				return acp(n), nil
			}
		}
		return read(id)
	}
	crud.active, crud.others = &first, []entity.SessionView{*old, acp(902)}
	return l, crud, c, acp
}

// Every agent is tried, and those restarted are named beside those that were
// not, so they are not asked again.
func TestRestartAgents_SaysWhichWereRestarted(t *testing.T) {
	l, crud, _, _ := three(t)
	crud.refuse = func(id string) (bool, error) { return id == session7, nil }
	got, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	want := "restarted claude-code, but not codex-acp, codex-acp: "
	if got != nil || !errors.Is(err, entity.ErrLaunchBusy) || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

// Where one of several would be refused, none is stopped.
func TestRestartAgents_RefusedBeforeAnyIsStopped(t *testing.T) {
	l, crud, c, acp := three(t)
	read := crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		s, err := read(id)
		if id == acp(902).ID {
			s.MachineID = monoflake.ID(6).String() // a machine not connected
		}
		return s, err
	}
	_, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	wantRefusal(t, err, entity.ErrLaunchBusy, "that machine is not connected")
	if len(c.sent) != 0 || len(crud.marked) != 0 || len(crud.created) != 0 {
		t.Errorf("sent %v, marked %v, created %+v", ops(c), crud.marked, crud.created)
	}
}

// One already being restarted is seen by that check too.
func TestRestartAgents_OneIsAlreadyBeingRestarted(t *testing.T) {
	l, crud, c, acp := three(t)
	read := crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		s, err := read(id)
		s.Restarting = id == acp(902).ID
		return s, err
	}
	_, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	wantRefusal(t, err, entity.ErrLaunchBusy, entity.NotRestartable)
	if len(c.sent) != 0 || len(crud.marked) != 0 {
		t.Errorf("sent %v, marked %v", ops(c), crud.marked)
	}
}

// A daemon that answers each kill decides: one that could not end the agent
// keeps it, and says why; one that says nothing is judged by the row.
func TestRestart_WaitsForTheMachinesAnswer(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	answers := stopAnswers{conn: c, reg: l.Machines, why: "kill: permission denied"}
	l.Machines.Add(5, answers)
	l.Machines.SetCapabilities(5, answers, []string{wire.CapabilityClaudeOptions, wire.CapabilityStopResult})
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchStillRunning, "the agent could not be stopped and is still running: kill: permission denied")
	if !slices.Equal(ops(c), []wire.Op{wire.OpKillSession}) || !slices.Equal(crud.abandoned, []string{session7}) {
		t.Errorf("sent %v, abandoned %v", ops(c), crud.abandoned)
	}

	// No answer in time, and the row says it ended all the same.
	l, _, c, _ = restartable(wire.CapabilityClaudeOptions)
	l.Machines.SetCapabilities(5, c, []string{wire.CapabilityClaudeOptions, wire.CapabilityStopResult})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	s := entity.SessionView{ID: session7, MachineID: machine5, WorkspaceID: workspace1}
	if err := l.end(ctx, "user-1", &s); err != nil {
		t.Errorf("unanswered, then ended: %v", err)
	}
}

// Once the daemon has reconnected, the new connection is sent no kill: the
// gates were checked on the old one.
func TestRestart_TheMachineReconnectsBeforeTheStop(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	next := &conn{}
	crud.refuse = func(string) (bool, error) {
		l.Machines.Add(5, next)
		return true, nil
	}
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "that machine reconnected meanwhile, so the agent was not restarted: try again")
	if len(c.sent) != 0 || len(next.sent) != 0 || len(crud.created) != 0 {
		t.Errorf("sent %v and %v, created %+v", ops(c), ops(next), crud.created)
	}
}

// A fork still starting may have its folder half made, and the daemon answers
// a stop before it has finished with it.
func TestRestart_AForkStillStartingIsRefused(t *testing.T) {
	l, crud, c, old := restartable(wire.CapabilityClaudeOptions, wire.CapabilityFork)
	crud.parent = crud.workspace
	crud.workspace = entity.Workspace{ID: 1, Name: "api-fork", ForkOfID: 3}
	old.Status = machinectrl.SessionStarting
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "the fork's agent is still starting, so it was not restarted: try again once it runs")
	if len(c.sent) != 0 || len(crud.marked) != 0 {
		t.Errorf("sent %v, marked %v", ops(c), crud.marked)
	}
	old.Status = machinectrl.SessionRunning
	if _, err := l.Restart(t.Context(), restartOf(session7)); err != nil {
		t.Errorf("running: %v", err)
	}
}

// A count of what the machine runs that failed is not "nothing runs".
func TestRestart_NeedsTheMachinesCount(t *testing.T) {
	l, crud, _, _ := restartable(wire.CapabilityClaudeOptions)
	if _, err := l.Restart(t.Context(), restartOf(session7)); err != nil {
		t.Fatal(err)
	}
	if len(crud.machineAsks) != 1 || !crud.machineAsks[0].NeedSessions {
		t.Errorf("asked %+v", crud.machineAsks)
	}
}

// The newest of the sessions started is the one answered.
func TestRestartAgents_AnswersTheNewest(t *testing.T) {
	l, crud, c, _ := three(t)
	crud.numbered = true
	read := crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		s, err := read(id)
		if len(c.sent) > 0 {
			s.EndedAt = &stoppedAt
		}
		return s, err
	}
	got, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if err != nil {
		t.Fatal(err)
	}
	if last := crud.created[len(crud.created)-1]; got.ID != monoflake.ID(1000+len(crud.created)).String() {
		t.Errorf("answered %s, last started %+v", got.ID, last)
	}
}

// The database's error is replaced by the page's words, and what was restarted
// is still said.
func TestRestartAgents_ADatabaseErrorKeepsWhatWasRestarted(t *testing.T) {
	l, crud, _, _ := three(t)
	crud.refuse = func(id string) (bool, error) {
		if id == session7 {
			return true, nil
		}
		return false, &pgconn.PgError{Code: "57P01", Message: "terminating connection"}
	}
	_, err := l.RestartAgents(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	got := dberr.Public(err, "test").Error()
	if !strings.HasPrefix(got, "restarted claude-code, but not codex-acp, codex-acp: ") || strings.Contains(got, "terminating") {
		t.Errorf("told %q", got)
	}
}

// A stop read once the start has gone out is followed by a kill, and said.
func TestRestart_AskedToStopAsItStarts(t *testing.T) {
	l, crud, c, _ := restartable(wire.CapabilityClaudeOptions)
	read := crud.read
	crud.read = func(id string) (entity.SessionView, error) {
		s, err := read(id)
		s.StopAsked = id == session9 && slices.Contains(ops(c), wire.OpStartSession)
		return s, err
	}
	_, err := l.Restart(t.Context(), restartOf(session7))
	wantRefusal(t, err, entity.ErrLaunchBusy, "the agent was asked to stop, so it was not started")
	if got := ops(c); !slices.Equal(got, []wire.Op{wire.OpKillSession, wire.OpStartSession, wire.OpKillSession}) {
		t.Errorf("sent %v", got)
	}
}

// A machine that goes between the check of its connection and the stop.
func TestRestart_TheMachineGoesAsItIsStopped(t *testing.T) {
	l, _, c, old := restartable()
	l.Machines.Drop(5)
	wantRefusal(t, l.end(t.Context(), "user-1", old), entity.ErrLaunchBusy, "that machine is not connected")
	if len(c.sent) != 0 {
		t.Errorf("sent %v", ops(c))
	}
}
