// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/terminaltext"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/daemon/wire"
)

type recordedState struct {
	credential    entity.MachineCredentialResponse
	credentialErr error
	// during runs once, between a credential being read and answered.
	during     func()
	asked      []entity.MachineCredentialRequest
	staleAsked []entity.StaleSessionRequest
	stale      *entity.SessionView
	settled    chan string // the sessions StartedAgain was told of
	reqs       []entity.UpdateSessionStateRequest
	metrics    []entity.RecordMachineMetricsRequest
	reconciled []entity.ReconcileSessionsRequest
	offers     []entity.RecordAvailableVersionRequest
	versions   []entity.RecordMachineVersionRequest
	forkDirs   []entity.RecordForkDirectoryRequest
	activity   []entity.RecordSessionActivityRequest
	asking     []entity.RecordSessionAskingRequest
	askingWS   string
	noAnswer   []entity.NoAnswer
	// endedWaitingWS is the workspace of an ending session with a question.
	endedWaitingWS string
	endedQuietWS   string
	decided        entity.ReconcileSessionsResponse
	err            error
	// limits answers MachineSessionLimit; nil is a machine that cannot be
	// read, so nothing is sent to a session with no socket.
	limits      *entity.MachineSessionLimitResponse
	limitsAsked []entity.MachineSessionLimitRequest
	notKept     []entity.MachineTokenNotKeptRequest
	notKeptErr  error
	// notKeptNothing is a report that matches no token waiting.
	notKeptNothing bool
}

func (r *recordedState) MachineCredential(_ context.Context, req entity.MachineCredentialRequest) (*entity.MachineCredentialResponse, error) {
	r.asked = append(r.asked, req)
	rs := r.credential
	if during := r.during; during != nil {
		r.during = nil
		during()
	}
	if !req.CanKeep {
		rs.Token = ""
	}
	return &rs, r.credentialErr
}

func (r *recordedState) MachineTokenNotKept(_ context.Context, req entity.MachineTokenNotKeptRequest) (bool, error) {
	r.notKept = append(r.notKept, req)
	return !r.notKeptNothing, r.notKeptErr
}

func (r *recordedState) MachineSessionLimit(_ context.Context, req entity.MachineSessionLimitRequest) (*entity.MachineSessionLimitResponse, error) {
	r.limitsAsked = append(r.limitsAsked, req)
	if r.limits == nil {
		return nil, errors.New("machine not found")
	}
	return r.limits, nil
}

func (r *recordedState) RecordSessionActivity(_ context.Context, req entity.RecordSessionActivityRequest) (*entity.RecordSessionActivityResponse, error) {
	r.activity = append(r.activity, req)
	if r.err != nil {
		return nil, r.err
	}
	return &entity.RecordSessionActivityResponse{NoAnswer: r.noAnswer}, nil
}

func (r *recordedState) RecordSessionAsking(_ context.Context, req entity.RecordSessionAskingRequest) (*entity.RecordSessionAskingResponse, error) {
	r.asking = append(r.asking, req)
	if r.err != nil {
		return nil, r.err
	}
	return &entity.RecordSessionAskingResponse{WorkspaceID: r.askingWS}, nil
}

func (r *recordedState) RecordForkDirectory(_ context.Context, req entity.RecordForkDirectoryRequest) error {
	r.forkDirs = append(r.forkDirs, req)
	return r.err
}

func (r *recordedState) UpdateSessionState(_ context.Context, req entity.UpdateSessionStateRequest) error {
	r.reqs = append(r.reqs, req)
	if r.endedWaitingWS != "" && req.QuestionEnded != nil {
		req.QuestionEnded(r.endedWaitingWS)
	}
	if r.endedQuietWS != "" && req.NoAnswerEnded != nil {
		req.NoAnswerEnded(r.endedQuietWS)
	}
	return r.err
}

func (r *recordedState) StartedAgain(_ context.Context, sessionID string) error {
	r.settled <- sessionID
	return r.err
}

func (r *recordedState) StaleSession(_ context.Context, req entity.StaleSessionRequest) (*entity.SessionView, error) {
	r.staleAsked = append(r.staleAsked, req)
	if r.err != nil || r.stale == nil || req.InUse == nil {
		return r.stale, r.err
	}
	// Asked as the controller asks: only of a session that looks stale.
	if ok, err := req.InUse(context.Background()); err != nil || !ok {
		return nil, err
	}
	return r.stale, nil
}

func (r *recordedState) RecordMachineMetrics(_ context.Context, req entity.RecordMachineMetricsRequest) error {
	r.metrics = append(r.metrics, req)
	return r.err
}

func (r *recordedState) RecordAvailableVersion(_ context.Context, req entity.RecordAvailableVersionRequest) error {
	r.offers = append(r.offers, req)
	return r.err
}

func (r *recordedState) RecordMachineVersion(_ context.Context, req entity.RecordMachineVersionRequest) error {
	r.versions = append(r.versions, req)
	return r.err
}

func (r *recordedState) ReconcileSessions(_ context.Context, req entity.ReconcileSessionsRequest) (*entity.ReconcileSessionsResponse, error) {
	r.reconciled = append(r.reconciled, req)
	if r.err != nil {
		return nil, r.err
	}
	out := r.decided
	if len(out.Stale)+len(out.Ended) > 0 && req.InUse != nil {
		ok, err := req.InUse(context.Background())
		if err != nil {
			return nil, err
		}
		if !ok {
			out.Stale, out.Ended = nil, nil
		}
	}
	return &out, nil
}

type countingViewer struct {
	got []wire.Frame
}

func (v *countingViewer) Send(f wire.Frame) error { v.got = append(v.got, f); return nil }
func (v *countingViewer) Close() error            { return nil }
func (v *countingViewer) Name() string            { return "Ada" }

// quietConn stands in for a daemon socket that accepts whatever it is sent.
type quietConn struct{}

func (quietConn) Send(wire.Frame) error { return nil }
func (quietConn) Close() error          { return nil }

// sessionFrames are copied to the viewers untouched. The backend does not read
// terminal traffic, so there is nothing else it could do with one.
func TestSessionFramesReachTheViewers(t *testing.T) {
	reg := machine.NewRegistry("pod-a")
	reg.Add(11, quietConn{})
	relay := machine.NewRelay(reg)
	v := &countingViewer{}
	if err := relay.Attach(9, 11, v); err != nil {
		t.Fatalf("attach: %v", err)
	}
	v.got = nil // the presence announcement; the terminal traffic is below

	handle := daemonFrames(relay, &recordedState{}, nil, nil, nil)
	f, err := wire.SessionFrame(wire.TypeOutput, 9, []byte{0x1b, 0x5b, 0x41})
	if err != nil {
		t.Fatal(err)
	}
	other := &machine.Session{Identity: machine.Identity{MachineID: 12}}
	if err := handle(t.Context(), other, f); err != nil {
		t.Fatal(err)
	}
	if len(v.got) != 0 {
		t.Fatal("a different machine sent output to the viewer")
	}
	owner := &machine.Session{Identity: machine.Identity{MachineID: 11}}
	if err := handle(t.Context(), owner, f); err != nil {
		t.Fatalf("routing a session frame failed: %v", err)
	}
	if len(v.got) != 1 || string(v.got[0].Payload) != "\x1b[A" {
		t.Fatalf("the viewer got %+v", v.got)
	}
}

// askedConn hands on the id of each request the server waits an answer to.
type askedConn struct {
	quietConn
	ids chan string
}

func (c askedConn) Send(f wire.Frame) error {
	if ctl, err := wire.ParseControl(f); err == nil {
		c.ids <- ctl.ID
	}
	return nil
}

// A daemon's answer to a stop reaches whoever is waiting for it.
func TestAStopResultReachesTheStop(t *testing.T) {
	reg := machine.NewRegistry("pod-a")
	conn := askedConn{ids: make(chan string, 1)}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, []string{wire.CapabilityStopResult})
	handle := daemonFrames(machine.NewRelay(reg), &recordedState{}, nil, nil, nil)

	stopped := make(chan error, 1)
	go func() { stopped <- machine.Stop(context.Background(), reg, 11, monoflake.ID(9).String()) }()
	f, err := wire.ControlFrame(wire.Control{ID: <-conn.ids, Op: wire.OpStopResult, Body: []byte(`{"sessionId":9}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), &machine.Session{}, f); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Errorf("Stop = %v", err)
	}
}

// A screen that cannot be read costs nothing but itself.
func TestAnUnreadableScreenIsLeftOut(t *testing.T) {
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{}, nil, nil, nil)
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionScreen, Body: []byte(`[]`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), &machine.Session{}, f); err != nil {
		t.Errorf("handled with %v", err)
	}
}

func controlFrame(t *testing.T, st wire.SessionState) wire.Frame {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: b})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// The native ACP hub hears of a session its own machine says has ended.
func TestAnEndedSessionIsTold(t *testing.T) {
	for name, tc := range map[string]struct {
		state string
		err   error
		want  []string
	}{
		"it ended":                  {state: machine.SessionExited, want: []string{monoflake.ID(3).String() + "/9"}},
		"it runs":                   {state: machine.SessionRunning},
		"another machine's session": {state: machine.SessionExited, err: entity.ErrOtherMachine},
	} {
		var told []string
		handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), sessionEnds{&recordedState{err: tc.err}, func(userID string, session int64) {
			told = append(told, userID+"/"+strconv.FormatInt(session, 10))
		}}, nil, nil, nil)
		if err := handle(t.Context(), &machine.Session{Identity: machine.Identity{UserID: 3}}, controlFrame(t, wire.SessionState{SessionID: 9, State: tc.state})); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(told, tc.want) {
			t.Errorf("%s: told %q, want %q", name, told, tc.want)
		}
	}
}

func TestSessionStateIsRecorded(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	code := 130

	if err := handle(context.Background(), &machine.Session{}, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionExited, ExitCode: &code,
	})); err != nil {
		t.Fatal(err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("recorded %d states", len(rec.reqs))
	}
	got := rec.reqs[0]
	if got.SessionID != monoflake.ID(9).String() {
		t.Errorf("session id = %q", got.SessionID)
	}
	if got.Status != machine.SessionExited || got.ExitCode == nil || *got.ExitCode != 130 {
		t.Errorf("state = %+v", got)
	}
	if got.EndedAt == nil {
		t.Error("an exited session was recorded with no end time")
	}
}

// A state report is scoped to the machine on the socket, never one the
// payload could name.
func TestSessionStateCarriesTheSocketsMachine(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 5}}
	if err := handle(context.Background(), session, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionRunning,
	})); err != nil {
		t.Fatal(err)
	}
	if rec.reqs[0].MachineID != 11 {
		t.Errorf("machine = %d, want the socket's 11", rec.reqs[0].MachineID)
	}
}

// What the server took back is announced, and what it would not is killed on
// the daemon's own socket; a kill that cannot be sent is tried again at the
// next heartbeat rather than failing the others.
func TestReconcileStopsAndAnnounces(t *testing.T) {
	rec := &recordedState{decided: entity.ReconcileSessionsResponse{
		Resumed: []entity.SessionView{{ID: monoflake.ID(2).String(), Status: machine.SessionRunning}},
		Stop:    []int64{3, 4},
	}}
	var sent []wire.Frame
	send := func(f wire.Frame) error {
		sent = append(sent, f)
		if len(sent) == 1 {
			return errors.New("socket closed")
		}
		return nil
	}
	var events []eventbus.Event
	notify := func(_ string, e eventbus.Event) { events = append(events, e) }

	reconcile(context.Background(), rec, machine.Identity{MachineID: 11, UserID: 5}, true, send, notify, nil, []uint64{2, 3, 4})

	if got := rec.reconciled[0]; got.MachineID != 11 || got.UserID != 5 || !got.Scoped {
		t.Errorf("reconciled %+v, want the socket's machine and owner, scoped", got)
	}
	var killed []uint64
	for _, f := range sent {
		c, err := wire.ParseControl(f)
		if err != nil || c.Op != wire.OpKillSession {
			t.Fatalf("sent %+v, %v; want a kill", c, err)
		}
		var k wire.KillSession
		if err := json.Unmarshal(c.Body, &k); err != nil {
			t.Fatal(err)
		}
		killed = append(killed, k.SessionID)
	}
	if len(killed) != 2 || killed[0] != 3 || killed[1] != 4 {
		t.Errorf("killed %v, want [3 4]", killed)
	}
	if len(events) != 1 || events[0].Type != "session.updated" {
		t.Fatalf("announced %+v, want one session update", events)
	}
	if p := events[0].Payload.(map[string]any); p["id"] != monoflake.ID(2).String() || p["status"] != machine.SessionRunning {
		t.Errorf("announced %+v, want session 2 running", p)
	}
}

// A reconcile that fails decides nothing, so nothing is killed.
func TestAFailedReconcileKillsNothing(t *testing.T) {
	rec := &recordedState{err: errors.New("database unavailable"), decided: entity.ReconcileSessionsResponse{Stop: []int64{3}}}
	reconcile(context.Background(), rec, machine.Identity{MachineID: 11}, false, func(wire.Frame) error {
		t.Error("a kill was sent after a failed reconcile")
		return nil
	}, nil, nil, []uint64{3})
}

// A session that has only just started has not ended. Stamping an end time on
// every report would make each one look finished the moment it began.
func TestARunningSessionHasNotEnded(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	if err := handle(context.Background(), &machine.Session{}, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionRunning,
	})); err != nil {
		t.Fatal(err)
	}
	if rec.reqs[0].EndedAt != nil {
		t.Error("a running session was given an end time")
	}
}

// Nothing a daemon can send should cost it its connection — the machine's
// other sessions are on it.
func TestNoFrameEndsTheConnection(t *testing.T) {
	rec := &recordedState{err: errors.New("database is down")}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	unreadable := wire.Frame{Type: wire.TypeControl, Payload: []byte("{not json")}
	unknownOp, err := wire.ControlFrame(wire.Control{Op: "somethingNewer"})
	if err != nil {
		t.Fatal(err)
	}
	badBody, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: []byte(`"a string"`)})
	if err != nil {
		t.Fatal(err)
	}
	failing := controlFrame(t, wire.SessionState{SessionID: 9, State: machine.SessionRunning})

	for name, f := range map[string]wire.Frame{
		"unreadable control":              unreadable,
		"an op from a newer daemon":       unknownOp,
		"a state body of the wrong shape": badBody,
		"a state the database refused":    failing,
	} {
		if err := handle(context.Background(), &machine.Session{}, f); err != nil {
			t.Errorf("%s ended the connection: %v", name, err)
		}
	}
}

func heartbeatFrame(t *testing.T, hb wire.Heartbeat) wire.Frame {
	t.Helper()
	b, err := json.Marshal(hb)
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpHeartbeat, Body: b})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAHeartbeatIsRecorded(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11}}

	err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{
		MemTotal: 16 << 30, MemAvailable: 4 << 30,
		CPUPercent: 37.4, LoadAvg: []float64{1.2, 0.9, 0.7}, UptimeSec: 918273,
		Disks: []wire.Disk{{Mount: "/", Total: 100, Free: 40}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.metrics) != 1 {
		t.Fatalf("recorded %d snapshots", len(rec.metrics))
	}
	got := rec.metrics[0]
	if got.MemAvailable != 4<<30 || got.CPUPercent != 37.4 || got.UptimeSec != 918273 {
		t.Errorf("metrics = %+v", got)
	}
	if len(got.LoadAvg) != 3 {
		t.Errorf("loadAvg = %v", got.LoadAvg)
	}
	if len(got.Disks) != 1 || got.Disks[0].Mount != "/" || got.Disks[0].Free != 40 {
		t.Errorf("disks = %+v", got.Disks)
	}
	if got.ReportedAt.IsZero() {
		t.Error("a snapshot with no time on it cannot be shown as stale")
	}
}

// The machine id comes from the authenticated socket, never from the payload:
// a heartbeat claiming somebody else's machine is the one thing this must not
// honour.
func TestAHeartbeatCanOnlyDescribeItsOwnMachine(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11}}

	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{MemTotal: 1})); err != nil {
		t.Fatal(err)
	}
	if rec.metrics[0].MachineID != 11 {
		t.Errorf("metrics were recorded against machine %d", rec.metrics[0].MachineID)
	}
}

// Three zeroes render as a perfectly idle machine. A platform with no load
// average must arrive with none.
func TestAMachineWithNoLoadAverageRecordsNone(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	if err := handle(context.Background(), &machine.Session{}, heartbeatFrame(t, wire.Heartbeat{
		MemTotal: 1, CPUPercent: 3,
	})); err != nil {
		t.Fatal(err)
	}
	if rec.metrics[0].LoadAvg != nil {
		t.Errorf("loadAvg = %v, want nothing at all", rec.metrics[0].LoadAvg)
	}
}

// A daemon that restarted comes back supervising nothing, and the rows it left
// behind would otherwise sit as running forever.
func TestWhatTheDaemonIsRunningReconcilesTheRows(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11}}

	hello, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: mustBytes(t, wire.Hello{
		Version: "1.0", Sessions: []uint64{9, 3},
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), session, hello); err != nil {
		t.Fatal(err)
	}

	if len(rec.reconciled) != 1 {
		t.Fatalf("reconciled %d times", len(rec.reconciled))
	}
	got := rec.reconciled[0]
	if got.MachineID != 11 {
		t.Errorf("reconciled machine %d", got.MachineID)
	}
	if len(got.Running) != 2 || got.Running[0] != 9 || got.Running[1] != 3 {
		t.Errorf("running = %v", got.Running)
	}
	// A hello on a socket with no registry has listed nothing it can do.
	if got.Scoped {
		t.Error("a daemon that did not list profileSessions was taken as scoped")
	}

	// And a daemon that came back with nothing says so, which is the case that
	// matters: an empty list must end every row, not be read as "no news".
	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{})); err != nil {
		t.Fatal(err)
	}
	if len(rec.reconciled) != 2 || len(rec.reconciled[1].Running) != 0 {
		t.Errorf("a daemon supervising nothing reconciled %+v", rec.reconciled)
	}
}

func mustBytes(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A session's idle seconds land as a time on this server's clock, so the
// machine's own clock never has to agree; a heartbeat with no activity, from
// an older agentrqd, writes nothing.
func TestAHeartbeatRecordsEachSessionsActivity(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11}}

	resets := time.Date(2026, 10, 29, 17, 0, 0, 0, time.UTC)
	before := time.Now()
	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{
		MemTotal: 1,
		Activity: []wire.SessionActivity{{SessionID: 7, IdleSec: 600, UsageLimited: true, ResetsAt: &resets}},
	})); err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{MemTotal: 1})); err != nil {
		t.Fatal(err)
	}
	if len(rec.activity) != 1 || rec.activity[0].MachineID != 11 || len(rec.activity[0].Sessions) != 1 {
		t.Fatalf("recorded %+v, want one heartbeat's activity for machine 11", rec.activity)
	}
	got := rec.activity[0].Sessions[0]
	if got.SessionID != 7 || !got.UsageLimited || got.UsageResetsAt == nil || !got.UsageResetsAt.Equal(resets) {
		t.Errorf("activity = %+v", got)
	}
	if want := before.Add(-600 * time.Second); got.LastOutputAt.Before(want.Add(-time.Second)) || got.LastOutputAt.After(time.Now().Add(-600*time.Second)) {
		t.Errorf("lastOutputAt = %v, want about %v", got.LastOutputAt, want)
	}
}

// Nothing a daemon sends costs it its connection, metrics included.
func TestABadHeartbeatDoesNotEndTheConnection(t *testing.T) {
	rec := &recordedState{err: errors.New("database is down")}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	bad, err := wire.ControlFrame(wire.Control{Op: wire.OpHeartbeat, Body: []byte(`"a string"`)})
	if err != nil {
		t.Fatal(err)
	}
	badHello, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: []byte(`7`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []wire.Frame{bad, badHello, heartbeatFrame(t, wire.Heartbeat{MemTotal: 1, Activity: []wire.SessionActivity{{SessionID: 7}}})} {
		if err := handle(context.Background(), &machine.Session{}, f); err != nil {
			t.Errorf("a heartbeat ended the connection: %v", err)
		}
	}
}

type announced struct {
	userID string
	evt    eventbus.Event
}

func collectAnnouncements(got *[]announced) notifier {
	return func(userID string, evt eventbus.Event) {
		*got = append(*got, announced{userID: userID, evt: evt})
	}
}

// A session that failed to start is exactly the moment somebody needs to be
// told why, and the reason is not stored on the row — the event stream is how
// it reaches them.
func TestASessionChangeReachesTheBrowser(t *testing.T) {
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{},
		collectAnnouncements(&sent), nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}

	err := handle(context.Background(), session, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionFailed, Error: "working directory does not exist: /srv/app",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("announced %d times", len(sent))
	}
	if sent[0].userID != monoflake.ID(3).String() {
		t.Errorf("announced to %q", sent[0].userID)
	}
	if sent[0].evt.Type != "session.updated" {
		t.Errorf("event type = %q", sent[0].evt.Type)
	}
	payload := sent[0].evt.Payload.(map[string]any)
	if payload["status"] != machine.SessionFailed {
		t.Errorf("status = %v", payload["status"])
	}
	if payload["error"] != "working directory does not exist: /srv/app" {
		t.Errorf("the reason did not travel: %v", payload["error"])
	}
}

// The numbers that just arrived are the numbers; reading them back would be a
// query per heartbeat per machine to learn what the handler already held.
func TestAHeartbeatReachesTheBrowser(t *testing.T) {
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{},
		collectAnnouncements(&sent), nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}

	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{
		MemTotal: 16 << 30, MemAvailable: 4 << 30, CPUPercent: 37.4,
		Disks: []wire.Disk{{Mount: "/", Total: 100, Free: 40}},
	})); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].evt.Type != "machine.updated" {
		t.Fatalf("announced %+v", sent)
	}
	payload := sent[0].evt.Payload.(map[string]any)
	if payload["id"] != monoflake.ID(11).String() {
		t.Errorf("machine id = %v", payload["id"])
	}
	m := payload["metrics"].(entity.MachineMetricsView)
	if m.CPUPercent != 37.4 || len(m.Disks) != 1 {
		t.Errorf("metrics = %+v", m)
	}
	// A machine that speaks is online, and a page showing it offline flips.
	if payload["online"] != true {
		t.Errorf("online = %v", payload["online"])
	}
}

// A backend with nowhere to send events still records everything.
func TestNothingRequiresSomebodyToBeWatching(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	if err := handle(context.Background(), &machine.Session{}, heartbeatFrame(t, wire.Heartbeat{MemTotal: 1})); err != nil {
		t.Fatal(err)
	}
	if len(rec.metrics) != 1 {
		t.Error("metrics were lost when nobody was listening")
	}
}

// An offer and nothing more: the panel shows it and somebody decides.
func TestAnUpdateOfferIsRecordedAndAnnounced(t *testing.T) {
	rec := &recordedState{}
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}

	offer, err := wire.ControlFrame(wire.Control{Op: wire.OpUpdateAvailable, Body: mustBytes(t, wire.UpdateAvailable{
		Version: "0.7.1",
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), session, offer); err != nil {
		t.Fatal(err)
	}

	if len(rec.offers) != 1 || rec.offers[0].Version != "0.7.1" {
		t.Fatalf("recorded %+v", rec.offers)
	}
	// The machine id comes from the socket, never the payload.
	if rec.offers[0].MachineID != 11 {
		t.Errorf("recorded against machine %d", rec.offers[0].MachineID)
	}
	if len(sent) != 1 || sent[0].evt.Type != "machine.updated" {
		t.Fatalf("announced %+v", sent)
	}
	if sent[0].evt.Payload.(map[string]any)["availableVersion"] != "0.7.1" {
		t.Errorf("announced %+v", sent[0].evt.Payload)
	}
}

// A restored session is a new process with an empty terminal. It is recorded
// as restored so the panel can say so rather than leaving somebody wondering.
func TestARestoredSessionIsRecordedAsOne(t *testing.T) {
	rec := &recordedState{}
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)

	err := handle(context.Background(), &machine.Session{}, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionRunning, Restored: true,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !rec.reqs[0].Restored {
		t.Error("a restored session was recorded as an ordinary one")
	}
	if sent[0].evt.Payload.(map[string]any)["restored"] != true {
		t.Error("the browser was not told the session was restored")
	}
}

func TestABadUpdateOfferDoesNotEndTheConnection(t *testing.T) {
	rec := &recordedState{err: errors.New("database is down")}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)

	bad, err := wire.ControlFrame(wire.Control{Op: wire.OpUpdateAvailable, Body: []byte(`"a string"`)})
	if err != nil {
		t.Fatal(err)
	}
	good, err := wire.ControlFrame(wire.Control{Op: wire.OpUpdateAvailable, Body: mustBytes(t, wire.UpdateAvailable{Version: "0.7.1"})})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []wire.Frame{bad, good} {
		if err := handle(context.Background(), &machine.Session{}, f); err != nil {
			t.Errorf("an update offer ended the connection: %v", err)
		}
	}
}

// The hello is the only message that says what is actually running, which is
// how a machine that has just replaced itself stops showing the version it
// replaced and an offer it has already taken.
func TestTheHelloRecordsWhatIsRunning(t *testing.T) {
	rec := &recordedState{}
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}

	hello, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: mustBytes(t, wire.Hello{
		Version: "0.7.1",
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), session, hello); err != nil {
		t.Fatal(err)
	}

	if len(rec.versions) != 1 || rec.versions[0].Version != "0.7.1" || rec.versions[0].MachineID != 11 {
		t.Fatalf("recorded %+v", rec.versions)
	}
	if len(sent) != 1 || sent[0].evt.Payload.(map[string]any)["version"] != "0.7.1" {
		t.Errorf("announced %+v", sent)
	}
	// The hello is the first word after `agentrqd serve`: it says online at once.
	if len(sent) == 1 && sent[0].evt.Payload.(map[string]any)["online"] != true {
		t.Errorf("online = %v", sent[0].evt.Payload)
	}
}

// A daemon that reports no version at all is not worth announcing as one.
func TestAHelloWithNoVersionAnnouncesNothing(t *testing.T) {
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{},
		collectAnnouncements(&sent), nil, nil)

	hello, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: mustBytes(t, wire.Hello{})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), &machine.Session{}, hello); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 0 {
		t.Errorf("announced %+v for a daemon that named no version", sent)
	}
}

// quietAuth accepts every connection, for a session built the real way, and
// holds it when held.
type quietAuth struct{ held bool }

func (quietAuth) AuthenticateMachine(context.Context, string) (machine.Identity, error) {
	return machine.Identity{}, nil
}
func (a quietAuth) Connect(context.Context, machine.Identity, string) (bool, error) {
	return a.held, nil
}
func (a quietAuth) Held(context.Context, machine.Identity) (bool, error) { return a.held, nil }
func (quietAuth) Contest(context.Context, int64) error                   { return nil }
func (quietAuth) Touch(context.Context, machine.Identity, bool, time.Time, string) error {
	return nil
}
func (quietAuth) Release(context.Context, int64, string, time.Time) error { return nil }

// What the hello says it can do is what the launch gate asks the registry.
func TestTheHellosCapabilitiesReachTheRegistry(t *testing.T) {
	reg := machine.NewRegistry("pod-a")
	session, err := machine.NewSession(context.Background(), reg, quietAuth{}, machine.Identity{MachineID: 11}, quietConn{})
	if err != nil {
		t.Fatal(err)
	}
	handle := daemonFrames(machine.NewRelay(reg), &recordedState{}, nil, nil, nil)
	hello, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: mustBytes(t, wire.Hello{
		Version: "1.0", Capabilities: []string{wire.CapabilityFork},
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), session, hello); err != nil {
		t.Fatal(err)
	}
	if !reg.HasCapability(11, wire.CapabilityFork) {
		t.Error("the daemon said it can run a fork and the registry did not keep it")
	}
}

// The folder a daemon made for a fork's session is recorded on "running", and
// only then.
func TestTheForksFolderIsRecordedWhenItsSessionRuns(t *testing.T) {
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 42}}
	for _, st := range []wire.SessionState{
		{SessionID: 9, State: machine.SessionRunning, Dir: "/home/u/.agentrq/forks/abc"},
		{SessionID: 9, State: machine.SessionRunning},
		{SessionID: 9, State: machine.SessionExited, Dir: "/home/u/.agentrq/forks/abc"},
	} {
		if err := handle(context.Background(), session, controlFrame(t, st)); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.forkDirs) != 1 {
		t.Fatalf("recorded %d folders, want the running one only: %+v", len(rec.forkDirs), rec.forkDirs)
	}
	want := entity.RecordForkDirectoryRequest{
		UserID: monoflake.ID(42).String(), MachineID: 11, SessionID: monoflake.ID(9).String(), Dir: "/home/u/.agentrq/forks/abc",
	}
	if rec.forkDirs[0] != want {
		t.Errorf("recorded %+v, want %+v", rec.forkDirs[0], want)
	}

	// A failure is logged, never the end of the connection.
	rec.err = errors.New("database down")
	if err := handle(context.Background(), session, controlFrame(t, wire.SessionState{
		SessionID: 9, State: machine.SessionRunning, Dir: "/x",
	})); err != nil {
		t.Errorf("a folder that could not be recorded ended the connection: %v", err)
	}
}

// What a machine says of a session another runs reaches no page and no folder.
func TestAnotherMachinesSessionReportIsNotUsed(t *testing.T) {
	rec := &recordedState{err: entity.ErrOtherMachine}
	var events []eventbus.Event
	notify := func(_ string, e eventbus.Event) { events = append(events, e) }
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, notify, nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 12, UserID: 42}}
	for _, st := range []wire.SessionState{
		{SessionID: 9, State: machine.SessionRunning, Dir: "/elsewhere"},
		{SessionID: 9, State: machine.SessionFailed, Error: "not this machine's to say"},
	} {
		if err := handle(t.Context(), session, controlFrame(t, st)); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.reqs) != 2 || len(rec.forkDirs) != 0 || len(events) != 0 {
		t.Errorf("states %d, folders %+v, events %+v", len(rec.reqs), rec.forkDirs, events)
	}
}

// A daemon saying its agent's question waits is recorded on that machine's
// session and told to the workspace's pages; and saying it is gone, likewise.
func TestASessionsQuestionReachesItsWorkspace(t *testing.T) {
	for _, asking := range []bool{true, false} {
		var sent []announced
		rec := &recordedState{askingWS: monoflake.ID(7).String()}
		handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionAsking, Body: mustMarshal(t, wire.SessionAsking{SessionID: 9, Asking: asking})})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(context.Background(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}, f); err != nil {
			t.Fatal(err)
		}
		if want := (entity.RecordSessionAskingRequest{MachineID: 11, SessionID: 9, Asking: asking}); len(rec.asking) != 1 || rec.asking[0] != want {
			t.Errorf("recorded %+v, want %+v", rec.asking, want)
		}
		if len(sent) != 1 || sent[0].userID != monoflake.ID(3).String() || sent[0].evt.Type != "agent.asking" {
			t.Fatalf("announced %+v", sent)
		}
		payload := sent[0].evt.Payload.(map[string]any)
		if payload["workspaceId"] != monoflake.ID(7).String() || payload["asking"] != asking {
			t.Errorf("payload = %v", payload)
		}
	}
}

// An agent that ends while it waits takes its question with it, and the pages
// are told so, as its own report of that can no longer be recorded.
func TestTheEndOfAWaitingSessionIsToldToItsWorkspace(t *testing.T) {
	var sent []announced
	rec := &recordedState{endedWaitingWS: monoflake.ID(7).String()}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	for _, state := range []string{"running", "killed"} {
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: mustMarshal(t, wire.SessionState{SessionID: 9, State: state})})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(context.Background(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}, f); err != nil {
			t.Fatal(err)
		}
	}
	var asking []map[string]any
	for _, a := range sent {
		if a.evt.Type == "agent.asking" {
			asking = append(asking, a.evt.Payload.(map[string]any))
		}
	}
	if len(asking) != 1 || asking[0]["workspaceId"] != monoflake.ID(7).String() || asking[0]["asking"] != false {
		t.Errorf("announced %+v", asking)
	}
}

// Nothing is told of a question that could not be read or recorded, nor of one
// whose session belongs to no workspace; and the connection is kept.
func TestASessionsQuestionThatCannotBeToldIsNot(t *testing.T) {
	unreadable, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionAsking, Body: []byte(`"yes"`)})
	if err != nil {
		t.Fatal(err)
	}
	asking, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionAsking, Body: mustMarshal(t, wire.SessionAsking{SessionID: 9, Asking: true})})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		rec *recordedState
		f   wire.Frame
	}{
		"an unreadable body":        {&recordedState{askingWS: "w"}, unreadable},
		"a failed record":           {&recordedState{err: errors.New("database is down")}, asking},
		"a session in no workspace": {&recordedState{}, asking},
	} {
		var sent []announced
		handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), tc.rec, collectAnnouncements(&sent), nil, nil)
		if err := handle(context.Background(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}, tc.f); err != nil {
			t.Errorf("%s ended the connection: %v", name, err)
		}
		if len(sent) != 0 {
			t.Errorf("%s was told: %+v", name, sent)
		}
	}
	// With nobody to tell, there is nothing to do.
	announceAsking(nil, machine.Identity{UserID: 3}, "w", true)
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sendingConn is a daemon socket that keeps what it is sent, or refuses it.
type sendingConn struct {
	got []wire.Frame
	err error
}

func (c *sendingConn) Send(f wire.Frame) error { c.got = append(c.got, f); return c.err }
func (c *sendingConn) Close() error            { return nil }

// limitsSent are the limits a socket was sent, in order.
func limitsSent(t *testing.T, c *sendingConn) []int {
	t.Helper()
	var out []int
	for _, f := range c.got {
		ctl, err := wire.ParseControl(f)
		if err != nil || ctl.Op != wire.OpSessionLimit {
			continue
		}
		var l wire.SessionLimit
		if err := json.Unmarshal(ctl.Body, &l); err != nil {
			t.Fatal(err)
		}
		out = append(out, l.Limit)
	}
	return out
}

func limitSession(t *testing.T) (*machine.Session, *sendingConn) {
	t.Helper()
	conn := &sendingConn{}
	s, err := machine.NewSession(context.Background(), machine.NewRegistry("pod-a"), quietAuth{},
		machine.Identity{MachineID: 11, UserID: 3}, conn)
	if err != nil {
		t.Fatal(err)
	}
	return s, conn
}

// The hello is answered with the account's limit on the machine, whatever
// the daemon's version: one too old to know the op ignores it.
func TestTheHelloIsAnsweredWithTheSessionLimit(t *testing.T) {
	rec := &recordedState{limits: &entity.MachineSessionLimitResponse{Limit: 24, Applied: 24}}
	session, conn := limitSession(t)
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, nil, nil, nil)
	for _, h := range []wire.Hello{{Version: "0.9.0"}, {Version: "1.4.0", Capabilities: []string{wire.CapabilityFork}}} {
		if err := handle(context.Background(), session, mustControl(t, wire.OpHello, h)); err != nil {
			t.Fatal(err)
		}
	}
	if got := limitsSent(t, conn); !slices.Equal(got, []int{24, 24}) {
		t.Errorf("limits sent on two hellos = %v, want [24 24]", got)
	}
	if len(rec.limitsAsked) != 2 || rec.limitsAsked[0] != (entity.MachineSessionLimitRequest{MachineID: 11, UserID: 3}) {
		t.Errorf("limits asked for %+v, want the socket's machine and user", rec.limitsAsked)
	}

	// A limit that cannot be read sends nothing, and the hello still lands.
	rec.limits = nil
	if err := handle(context.Background(), session, mustControl(t, wire.OpHello, wire.Hello{Version: "1.4.0"})); err != nil {
		t.Fatal(err)
	}
	if got := limitsSent(t, conn); len(got) != 2 {
		t.Errorf("limits sent after one that could not be read = %v, want no third", got)
	}
	if len(rec.versions) != 3 {
		t.Errorf("hellos recorded = %d, want 3", len(rec.versions))
	}
}

// A daemon that names the account its machine left is told the one it is in, if
// it can keep it, and another is told nothing.
func TestTheHelloIsAnsweredWithTheAccountAMachineWasMovedTo(t *testing.T) {
	for name, tc := range map[string]struct {
		former bool
		caps   []string
		want   int
	}{
		"moved":               {true, []string{wire.CapabilityAccountMoved}, 1},
		"moved, and older":    {true, nil, 0},
		"where it always was": {false, []string{wire.CapabilityAccountMoved}, 0},
	} {
		session, conn := limitSession(t)
		session.Identity.NamesFormer = tc.former
		handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{}, nil, nil, nil)
		if err := handle(context.Background(), session, mustControl(t, wire.OpHello, wire.Hello{Version: "1.3.0", Capabilities: tc.caps})); err != nil {
			t.Fatal(err)
		}
		told := 0
		for _, f := range conn.got {
			if c, err := wire.ParseControl(f); err == nil && c.Op == wire.OpAccountMoved {
				var body wire.AccountMoved
				if err := json.Unmarshal(c.Body, &body); err != nil || body.UserID != monoflake.ID(session.Identity.UserID).String() {
					t.Errorf("%s: told %s: %v", name, c.Body, err)
				}
				told++
			}
		}
		if told != tc.want {
			t.Errorf("%s: told %d times, want %d", name, told, tc.want)
		}
	}
}

// A connection that breaks as the machine is told its account costs nothing but
// that: it is told at the next one.
func TestAMovedMachineThatCannotBeToldStaysConnected(t *testing.T) {
	session, conn := limitSession(t)
	session.Identity.NamesFormer = true
	conn.err = errors.New("gone")
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), &recordedState{}, nil, nil, nil)
	if err := handle(context.Background(), session, mustControl(t, wire.OpHello, wire.Hello{Version: "1.3.0", Capabilities: []string{wire.CapabilityAccountMoved}})); err != nil {
		t.Errorf("the hello ends the connection: %v", err)
	}
}

// A heartbeat records the caps the daemon reports, and one that shows a limit
// other than the server's is answered with the server's: how a daemon whose
// socket another instance holds hears a changed cap. A daemon that reports
// no caps, an older one, is neither asked about nor sent anything.
func TestAHeartbeatsCapsAreRecordedAndCorrected(t *testing.T) {
	rec := &recordedState{limits: &entity.MachineSessionLimitResponse{Limit: 24, Applied: 16, From: "machineFlag"}}
	session, conn := limitSession(t)
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)

	for _, tc := range []struct {
		name string
		caps *wire.SessionCaps
		send bool
	}{
		{"an older daemon", nil, false},
		{"the flag, before the server's limit arrived", &wire.SessionCaps{PerProfile: 8, PerProfileFrom: "flag", PerMachine: 16, PerMachineFrom: "flag"}, true},
		{"a stale limit from the server", &wire.SessionCaps{PerProfile: 10, PerProfileFrom: "server", PerMachine: 16, PerMachineFrom: "flag"}, true},
		{"the server's limit", &wire.SessionCaps{PerProfile: 24, PerProfileFrom: "server", PerMachine: 16, PerMachineFrom: "flag"}, false},
		{"the server's limit, from a daemon with none of its own", &wire.SessionCaps{PerProfile: 24, PerProfileFrom: "server"}, false},
		{"that daemon before the limit arrived", &wire.SessionCaps{PerProfileFrom: "default"}, true},
		{"the same number from the daemon's own flag", &wire.SessionCaps{PerProfile: 24, PerProfileFrom: "flag", PerMachine: 24, PerMachineFrom: "auto"}, true},
	} {
		before := len(limitsSent(t, conn))
		asked := len(rec.limitsAsked)
		sent = nil
		if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{MemTotal: 1, Caps: tc.caps})); err != nil {
			t.Fatal(err)
		}
		if got := len(limitsSent(t, conn)) - before; got != map[bool]int{true: 1, false: 0}[tc.send] {
			t.Errorf("%s: %d limits sent, want sent=%v", tc.name, got, tc.send)
		}
		last := rec.metrics[len(rec.metrics)-1]
		payload := sent[0].evt.Payload.(map[string]any)
		if tc.caps == nil {
			if last.Caps != nil || len(rec.limitsAsked) != asked {
				t.Errorf("%s: recorded caps %+v and asked for the limit %d times, want neither", tc.name, last.Caps, len(rec.limitsAsked)-asked)
			}
			if _, ok := payload["sessionLimit"]; ok {
				t.Errorf("%s: announced a session limit %v", tc.name, payload)
			}
			continue
		}
		want := entity.DaemonCaps{
			PerProfile: tc.caps.PerProfile, PerProfileFrom: entity.ParseDaemonCapSource(tc.caps.PerProfileFrom),
			PerMachine: tc.caps.PerMachine, PerMachineFrom: entity.ParseDaemonCapSource(tc.caps.PerMachineFrom),
		}
		if last.Caps == nil || *last.Caps != want {
			t.Errorf("%s: recorded caps %+v, want %+v", tc.name, last.Caps, want)
		}
		if payload["sessionLimit"] != 16 || payload["sessionLimitFrom"] != "machineFlag" {
			t.Errorf("%s: announced %v, want the limit that applies, 16 from machineFlag", tc.name, payload)
		}
	}
	if got := limitsSent(t, conn); !slices.Equal(got, []int{24, 24, 24, 24}) {
		t.Errorf("limits sent = %v, want the server's 24 each time", got)
	}

	// A limit that cannot be read, or a socket that refuses it, is tried
	// again at the next heartbeat, and the heartbeat still lands.
	rec.limits = nil
	sent = nil
	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{MemTotal: 2, Caps: &wire.SessionCaps{PerProfileFrom: "flag"}})); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent[0].evt.Payload.(map[string]any)["sessionLimit"]; ok || len(limitsSent(t, conn)) != 4 {
		t.Errorf("with no limit to read: announced %v and sent %v", sent[0].evt.Payload, limitsSent(t, conn))
	}
	rec.limits = &entity.MachineSessionLimitResponse{Limit: 5, Applied: 5}
	conn.err = errors.New("socket closed")
	if err := handle(context.Background(), session, heartbeatFrame(t, wire.Heartbeat{MemTotal: 3, Caps: &wire.SessionCaps{PerProfileFrom: "flag"}})); err != nil {
		t.Fatalf("a refused limit ended the connection: %v", err)
	}
}

func mustControl(t *testing.T, op wire.Op, body any) wire.Frame {
	t.Helper()
	f, err := wire.ControlFrame(wire.Control{Op: op, Body: mustBytes(t, body)})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// A sign-in's changes say it is one, so the pages that show or count agents
// can leave it out while its dialog follows it.
func TestASignInsChangesSayTheyAreASignIn(t *testing.T) {
	var sent []announced
	rec := &recordedState{}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	session := &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}
	code := 1
	if err := handle(context.Background(), session, controlFrame(t, wire.SessionState{SessionID: 9, State: machine.SessionExited, ExitCode: &code, Kind: model.SessionKindACPLogin})); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || len(rec.reqs) != 1 {
		t.Fatalf("announced %+v, recorded %+v", sent, rec.reqs)
	}
	if p := sent[0].evt.Payload.(map[string]any); p["kind"] != model.SessionKindACPLogin || p["status"] != machine.SessionExited {
		t.Errorf("payload = %+v", p)
	}
}

func TestTheEndOfAQuietSessionIsToldToItsWorkspace(t *testing.T) {
	var sent []announced
	rec := &recordedState{endedQuietWS: monoflake.ID(7).String()}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: mustMarshal(t, wire.SessionState{SessionID: 9, State: "killed"})})
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(context.Background(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}, f); err != nil {
		t.Fatal(err)
	}
	var told []map[string]any
	for _, a := range sent {
		if a.evt.Type == "agent.noAnswer" {
			told = append(told, a.evt.Payload.(map[string]any))
		}
	}
	if len(told) != 1 || told[0]["workspaceId"] != monoflake.ID(7).String() || told[0]["noAnswerSince"] != (*time.Time)(nil) {
		t.Errorf("announced %+v", told)
	}
}

// What a heartbeat finds of an agent that does not answer, or does again, is
// told to its workspace's pages; the server's clock dates what it said.
func TestAHeartbeatTellsWhetherAnAgentAnswers(t *testing.T) {
	since := time.Now().Add(-time.Hour)
	var sent []announced
	rec := &recordedState{noAnswer: []entity.NoAnswer{{WorkspaceID: "w7", SessionID: "s9", Since: &since, TaskIDs: []string{"t1"}}, {WorkspaceID: "w8"}}}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpHeartbeat, Body: mustMarshal(t, wire.Heartbeat{
		Activity: []wire.SessionActivity{{SessionID: 9, Quiet: true}},
	})})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := handle(context.Background(), &machine.Session{Identity: machine.Identity{MachineID: 11, UserID: 3}}, f); err != nil {
		t.Fatal(err)
	}
	if len(rec.activity) != 1 || !rec.activity[0].Sessions[0].Quiet || rec.activity[0].Sessions[0].At.Before(before) {
		t.Errorf("recorded %+v", rec.activity)
	}
	var told []map[string]any
	for _, a := range sent {
		if a.evt.Type == "agent.noAnswer" && a.userID == monoflake.ID(3).String() {
			told = append(told, a.evt.Payload.(map[string]any))
		}
	}
	if len(told) != 2 || told[0]["workspaceId"] != "w7" || told[0]["noAnswerSessionId"] != "s9" || told[0]["noAnswerSince"] != &since || !slices.Equal(told[0]["noAnswerTaskIds"].([]string), []string{"t1"}) || told[1]["noAnswerSince"] != (*time.Time)(nil) {
		t.Errorf("told %+v", told)
	}
}

// A server with nobody to tell says nothing.
func TestAnnounceNoAnswerWithoutANotifier(t *testing.T) {
	announceNoAnswer(nil, machine.Identity{UserID: 3}, entity.NoAnswer{WorkspaceID: "w7"})
}

// renewConn keeps what the server sent, and fails while fail is set.
type renewConn struct {
	quietConn
	sent []wire.Control
	fail error
}

func (c *renewConn) Send(f wire.Frame) error {
	if c.fail != nil {
		return c.fail
	}
	ctl, err := wire.ParseControl(f)
	c.sent = append(c.sent, ctl)
	return err
}

func machineAllowed(t *testing.T, rec daemonRecorder, s *machine.Session) bool {
	t.Helper()
	ok, err := checkMachine(t.Context(), rec, s)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// A held machine is sent nothing and not listened to. One that can keep a new
// token is sent one once a connection, and nothing else with it: it connects
// again.
func TestCheckMachine(t *testing.T) {
	rec, conn := &recordedState{}, &renewConn{}
	reg := machine.NewRegistry("pod-a")
	s, err := machine.NewSession(t.Context(), reg, quietAuth{}, machine.Identity{MachineID: 11, UserID: 5, From: "10.0.0.1"}, conn)
	if err != nil {
		t.Fatal(err)
	}
	reachable := func() bool {
		_, err := reg.Get(11)
		return err == nil
	}

	rec.credential.Held = true
	if machineAllowed(t, rec, s) || !s.Held() || reachable() {
		t.Error("a held machine was taken at its word, or could be sent to")
	}
	// What cannot be checked stays as it was.
	rec.credentialErr = errors.New("down")
	if machineAllowed(t, rec, s) || !s.Held() {
		t.Error("let in by an error")
	}
	rec.credentialErr, rec.credential.Held = nil, false
	if !machineAllowed(t, rec, s) || s.Held() || !reachable() {
		t.Error("confirmed, and still held")
	}

	s.SetCapabilities([]string{wire.CapabilityRenewToken})
	rec.credential.Token, conn.fail = "fresh", errors.New("gone")
	if !machineAllowed(t, rec, s) || s.TokenSent() {
		t.Error("a token that never left counts as sent")
	}
	conn.fail = nil
	if machineAllowed(t, rec, s) || !s.TokenSent() {
		t.Error("went on with a socket about to be replaced")
	}
	// The daemon could not keep it and stays: no second one, and it is heard.
	if !machineAllowed(t, rec, s) {
		t.Error("never heard again")
	}
	var got wire.RenewToken
	if len(conn.sent) != 1 || conn.sent[0].Op != wire.OpRenewToken || json.Unmarshal(conn.sent[0].Body, &got) != nil || got.Token != "fresh" {
		t.Fatalf("sent %+v", conn.sent)
	}
	want := entity.MachineCredentialRequest{MachineID: 11, UserID: 5, From: "10.0.0.1"}
	if rec.asked[0] != want {
		t.Errorf("asked %+v", rec.asked[0])
	}
}

// An answer read before the machine was held lets it in no more. The new token
// that came with it is sent all the same: it is stored as sent.
func TestCheckMachineTakesNoOlderAnswer(t *testing.T) {
	rec, conn, reg := &recordedState{}, &renewConn{}, machine.NewRegistry("pod-a")
	s, err := machine.NewSession(t.Context(), reg, quietAuth{}, machine.Identity{MachineID: 11, UserID: 5}, conn)
	if err != nil {
		t.Fatal(err)
	}
	hold := func() { s.SetHeld(true, s.Holds()) }

	rec.during = hold
	if machineAllowed(t, rec, s) || !s.Held() {
		t.Error("let in on an older answer")
	}
	if _, err := reg.Get(11); !errors.Is(err, machine.ErrNotConnected) {
		t.Errorf("could be sent to: %v", err)
	}
	s.SetCapabilities([]string{wire.CapabilityRenewToken})
	rec.during, rec.credential.Token = hold, "fresh"
	if machineAllowed(t, rec, s) || !s.Held() || !s.TokenSent() || len(conn.sent) != 1 {
		t.Errorf("held %v, token sent %v, sent %d", s.Held(), s.TokenSent(), len(conn.sent))
	}
	// Nor is it believed where that token could not be sent.
	s.ForgetTokenSent()
	rec.during, conn.fail = hold, errors.New("gone")
	if machineAllowed(t, rec, s) || s.TokenSent() {
		t.Error("believed though it is held")
	}
}

// A page is told of a machine that waits, not of a connection that ends
// because its token was replaced.
func TestAnOpenPageIsToldOfAHeldMachine(t *testing.T) {
	rec, reg := &recordedState{}, machine.NewRegistry("pod-a")
	var said []announced
	reg.OnHeld = announceHeld(collectAnnouncements(&said))
	connect := func() *machine.Session {
		t.Helper()
		s, err := machine.NewSession(t.Context(), reg, quietAuth{}, machine.Identity{MachineID: 11, UserID: 5}, &renewConn{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	rec.credential.Held, rec.credential.Stale = true, true
	s := connect()
	if ok, err := checkMachine(t.Context(), rec, s); ok || !errors.Is(err, machine.ErrUnknownToken) || !s.Held() || len(said) != 0 {
		t.Errorf("a replaced token: held %v, said %+v", s.Held(), said)
	}
	rec.credential.Stale = false
	if machineAllowed(t, rec, connect()) || len(said) != 1 || payloadOf(said[0])["needsConfirmation"] != true {
		t.Errorf("one that waits: said %+v", said)
	}
}

// Nothing a held machine says is recorded or passed on, but its answers to a
// stop.
func TestAHeldMachineIsNotListenedTo(t *testing.T) {
	rec := &recordedState{}
	rec.credential.Held = true
	conn := &renewConn{}
	s, err := machine.NewSession(t.Context(), machine.NewRegistry("pod-a"), quietAuth{held: true}, machine.Identity{MachineID: 11, UserID: 5}, conn)
	if err != nil {
		t.Fatal(err)
	}
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, func(string, eventbus.Event) {}, nil, nil)
	control := func(op wire.Op, body string) {
		t.Helper()
		f, err := wire.ControlFrame(wire.Control{Op: op, Body: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), s, f); err != nil {
			t.Fatal(err)
		}
	}
	control(wire.OpSessionState, `{"sessionId":1,"state":"running"}`)
	control(wire.OpUpdateAvailable, `{"version":"9.9.9"}`)
	control(wire.OpSessionScreen, `{"sessionId":1,"text":"x"}`)
	control(wire.OpHeartbeat, `{"sessions":[1]}`)
	control(wire.OpHello, `{"version":"9.9.9"}`)
	if err := handle(t.Context(), s, wire.Frame{Type: wire.TypeOutput, SessionID: 1, Payload: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if len(conn.sent) != 0 || len(rec.asked) != 2 {
		t.Errorf("sent %+v, asked %d times", conn.sent, len(rec.asked))
	}
	if len(rec.reqs) != 0 {
		t.Errorf("recorded %+v", rec.reqs)
	}
	// Its offer is kept: the button is there once it is confirmed.
	if len(rec.offers) != 1 || rec.offers[0].Version != "9.9.9" {
		t.Errorf("offers %+v", rec.offers)
	}
	// An end is offered as one of a session asked to stop, and announced only
	// when it was.
	var said []string
	handle = daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, func(_ string, e eventbus.Event) { said = append(said, e.Type) }, nil, nil)
	rec.err = entity.ErrNotFound
	control(wire.OpSessionState, `{"sessionId":1,"state":"exited"}`)
	if len(said) != 0 {
		t.Errorf("announced %v", said)
	}
	rec.err = nil
	control(wire.OpSessionState, `{"sessionId":1,"state":"killed"}`)
	control(wire.OpStopResult, `{}`)
	if len(rec.reqs) != 2 || !rec.reqs[1].OnlyStopAsked || rec.reqs[1].EndedAt == nil || len(said) == 0 {
		t.Errorf("recorded %+v, announced %v", rec.reqs, said)
	}
}

// keptConfig is a stored config, there and never read.
type keptConfig struct{ agentlaunch.StoredConfig }

// While the account's number cannot be read, nothing is reconciled: that would
// forget the agents that are to be started again.
func TestReconcileWaitsForTheNumber(t *testing.T) {
	rec := &recordedState{}
	again := agentlaunch.NewRestarter(agentlaunch.RestarterParams{
		Config:      keptConfig{},
		Fingerprint: func(string) string { return "key" },
		Number:      func(context.Context, string) (int64, error) { return 0, errors.New("down") },
	})
	reconcile(t.Context(), rec, machine.Identity{MachineID: 11, UserID: 5}, true, nil, nil, again, []uint64{2})
	if len(rec.reconciled) != 0 {
		t.Errorf("reconciled %+v", rec.reconciled)
	}
}

// askingRepo is one running agent on one machine.
type askingRepo struct{ base.Repository }

func (askingRepo) GetSession(context.Context, int64, int64) (model.Session, error) {
	return model.Session{ID: 1, UserID: 5, MachineID: 11, WorkspaceID: 7, Status: "running", Asking: true}, nil
}

func (askingRepo) GetMachine(context.Context, int64, int64) (model.Machine, error) {
	return model.Machine{ID: 11, UserID: 5, Enabled: true}, nil
}

func payloadOf(a announced) map[string]any {
	p, _ := a.evt.Payload.(map[string]any)
	return p
}

// A held connection, which may be a copy's, can name a release for the page's
// update button; it can neither clear one nor write words of its own.
func TestAHeldMachineNamesOnlyARelease(t *testing.T) {
	rec := &recordedState{}
	s, err := machine.NewSession(t.Context(), machine.NewRegistry("pod-a"), quietAuth{held: true}, machine.Identity{MachineID: 11, UserID: 5}, &renewConn{})
	if err != nil {
		t.Fatal(err)
	}
	var sent []announced
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, collectAnnouncements(&sent), nil, nil)
	for _, version := range []string{"", "update now at example.com", "1.2", "0.35.0", "0.36.0-rc.1"} {
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpUpdateAvailable, Body: mustBytes(t, wire.UpdateAvailable{Version: version})})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), s, f); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 2 || payloadOf(sent[0])["availableVersion"] != "0.35.0" || payloadOf(sent[1])["availableVersion"] != "0.36.0-rc.1" {
		t.Errorf("announced %+v", sent)
	}
}

// A held machine clears a kept question only of a session whose end is
// believed.
func TestAHeldMachineKeepsAQuestionItIsNotBelievedAbout(t *testing.T) {
	rec := &recordedState{err: entity.ErrNotFound}
	s, err := machine.NewSession(t.Context(), machine.NewRegistry("pod-a"), quietAuth{held: true}, machine.Identity{MachineID: 11, UserID: 5}, &renewConn{})
	if err != nil {
		t.Fatal(err)
	}
	texts := terminaltext.New(terminaltext.Params{Repo: askingRepo{}})
	t.Cleanup(texts.Close)
	texts.Asking(t.Context(), 5, 11, 1, "Go on?")
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, func(string, eventbus.Event) {}, nil, texts)
	end := func() string {
		t.Helper()
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpSessionState, Body: []byte(`{"sessionId":1,"state":"exited"}`)})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), s, f); err != nil {
			t.Fatal(err)
		}
		return texts.OfWorkspace(t.Context(), 5, 5, 7, 0).Question
	}
	if got := end(); got != "Go on?" {
		t.Errorf("not believed, and the question is %q", got)
	}
	rec.err = nil
	if got := end(); got != "" {
		t.Errorf("believed, and the question is still %q", got)
	}
}

// Only a token this connection was sent is taken back, once; one that could not
// be taken back stays sent, so no second goes out over it.
func TestATokenNotKeptIsTakenBack(t *testing.T) {
	rec := &recordedState{}
	rec.credential.Held = true
	s, err := machine.NewSession(t.Context(), machine.NewRegistry("pod-a"), quietAuth{}, machine.Identity{MachineID: 11, UserID: 5}, &renewConn{})
	if err != nil {
		t.Fatal(err)
	}
	var said []map[string]any
	notify := func(_ string, e eventbus.Event) { said = append(said, e.Payload.(map[string]any)) }
	tokenNotKept(t.Context(), rec, s, notify)
	if len(rec.notKept) != 0 {
		t.Fatalf("nothing was sent: %+v", rec.notKept)
	}
	s.MarkTokenSent("fresh")
	rec.notKeptErr = errors.New("down")
	tokenNotKept(t.Context(), rec, s, notify)
	if !s.TokenSent() || len(said) != 0 {
		t.Error("not taken back, and forgotten")
	}
	rec.notKeptErr = nil
	tokenNotKept(t.Context(), rec, s, notify)
	tokenNotKept(t.Context(), rec, s, notify)
	want := entity.MachineTokenNotKeptRequest{MachineID: 11, UserID: 5, TokenHash: machine.HashSecret("fresh")}
	if len(rec.notKept) != 2 || rec.notKept[1] != want || s.TokenSent() || !s.Held() {
		t.Errorf("asked %+v, held %v", rec.notKept, s.Held())
	}
	if len(said) != 1 || said[0]["tokenNotKept"] != true {
		t.Errorf("announced %v", said)
	}
	// The daemon says it once, so its next heartbeat tries again.
	s.MarkTokenSent("late")
	handle := daemonFrames(machine.NewRelay(machine.NewRegistry("pod-a")), rec, notify, nil, nil)
	say := func(op wire.Op) {
		t.Helper()
		f, err := wire.ControlFrame(wire.Control{Op: op, Body: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), s, f); err != nil {
			t.Fatal(err)
		}
	}
	rec.notKeptErr = errors.New("down")
	say(wire.OpTokenNotKept)
	rec.notKeptErr = nil
	say(wire.OpHeartbeat)
	say(wire.OpHeartbeat)
	if len(rec.notKept) != 4 || s.TokenSent() || s.TokenNotKept() || len(said) != 2 || said[1]["tokenNotKept"] != true {
		t.Errorf("asked %d times, announced %v", len(rec.notKept), said)
	}
	said = said[:1]
	// Nothing taken back: forgotten, and no page is told.
	rec.notKeptNothing = true
	s.MarkTokenSent("again")
	tokenNotKept(t.Context(), rec, s, notify)
	if len(said) != 1 || s.TokenSent() {
		t.Errorf("announced %v", said)
	}
	// Unannounced where nobody listens.
	rec.notKeptNothing = false
	s.MarkTokenSent("third")
	tokenNotKept(t.Context(), rec, s, nil)
}

// A daemon that waits is told once its machine is not held, and not before.
func TestAMachineNotHeldIsSaidToBeAccepted(t *testing.T) {
	rec, conn := &recordedState{}, &renewConn{}
	rec.credential.Held = true
	s, err := machine.NewSession(t.Context(), machine.NewRegistry("pod-a"), quietAuth{}, machine.Identity{MachineID: 11, UserID: 5}, conn)
	if err != nil {
		t.Fatal(err)
	}
	s.SetCapabilities([]string{wire.CapabilityAwaitsAccept})
	accepted := func() (n int) {
		for _, c := range conn.sent {
			if c.Op == wire.OpAccepted {
				n++
			}
		}
		return n
	}
	if machineAllowed(t, rec, s) || accepted() != 0 {
		t.Errorf("held: told %d times", accepted())
	}
	rec.credential.Held = false
	rec.during = func() { s.SetHeld(true, s.Holds()) }
	if machineAllowed(t, rec, s) || accepted() != 0 {
		t.Errorf("on an answer older than the hold: told %d times", accepted())
	}
	conn.fail = errors.New("gone")
	machineAllowed(t, rec, s)
	conn.fail = nil
	machineAllowed(t, rec, s)
	machineAllowed(t, rec, s)
	if accepted() != 1 {
		t.Errorf("told %d times", accepted())
	}
}

func TestARevokedMachinesSocketEnds(t *testing.T) {
	for _, op := range []wire.Op{wire.OpHello, wire.OpHeartbeat, wire.OpTokenNotKept} {
		for _, why := range []error{machine.ErrMachineDisabled, machine.ErrUnknownToken, entity.ErrNotFound} {
			rec := &recordedState{credentialErr: why}
			s := &machine.Session{Identity: machine.Identity{MachineID: 11}}
			if op == wire.OpTokenNotKept {
				s.MarkTokenSent("fresh")
			}
			handle := daemonFrames(nil, rec, nil, nil, nil)
			if err := handle(t.Context(), s, mustControl(t, op, struct{}{})); !errors.Is(err, why) || len(rec.metrics) != 0 {
				t.Errorf("%s: error %v, metrics %d", op, err, len(rec.metrics))
			}
		}
	}
}

// A database away for a moment disconnects nobody.
func TestACheckThatCannotBeMadeEndsNoSocket(t *testing.T) {
	rec := &recordedState{credentialErr: errors.New("database is down")}
	s := &machine.Session{Identity: machine.Identity{MachineID: 11}}
	handle := daemonFrames(nil, rec, nil, nil, nil)
	if err := handle(t.Context(), s, heartbeatFrame(t, wire.Heartbeat{})); err != nil || len(rec.metrics) != 1 {
		t.Errorf("error %v, metrics %d", err, len(rec.metrics))
	}
}

func TestHeartbeatStopsWhenCheckingAfterTokenReturnFails(t *testing.T) {
	rec := &recordedState{credentialErr: machine.ErrMachineDisabled}
	s := &machine.Session{Identity: machine.Identity{MachineID: 11}}
	s.MarkTokenSent("fresh")
	s.MarkTokenNotKept()
	handle := daemonFrames(nil, rec, nil, nil, nil)
	if err := handle(t.Context(), s, heartbeatFrame(t, wire.Heartbeat{})); !errors.Is(err, rec.credentialErr) || len(rec.asked) != 1 {
		t.Errorf("heartbeat after token return: %v, checks %d", err, len(rec.asked))
	}
}
