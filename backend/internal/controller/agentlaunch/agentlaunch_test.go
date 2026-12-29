// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/mustafaturan/monoflake"
)

var (
	errDatabaseDown = errors.New("database unavailable")
	workspace1      = monoflake.ID(1).String()
	machine5        = monoflake.ID(5).String()
	session9        = monoflake.ID(9).String()
)

// fakeCrud answers what a launch or a stop reads, and keeps what it writes.
type fakeCrud struct {
	stopAsked    []string
	numbered     bool // each session saved gets its own ID
	onStopAsked  func(sessionID string)
	forgotten    []string // workspace/agent, in order
	claims       []string // the holders that asked for a session
	notHeld      bool
	stoppedAt    int // the claim from which one is refused, counted from 1
	failsAt      int // and from which one fails
	claimErr     error
	released     []string
	workspace    entity.Workspace
	workspaceErr error
	parent       entity.Workspace
	parentErr    error
	active       *entity.SessionView
	others       []entity.SessionView // more agents running beside active
	activeErr    error
	asked        []entity.ActiveSessionRequest
	machine      entity.MachineView
	machineErr   error
	// Who asked for the workspace and the machine, so a test can see the
	// caller's own were asked for.
	workspaceAsks []entity.GetWorkspaceRequest
	machineAsks   []entity.GetMachineRequest
	createErr     error
	telemetryErr  error

	created    []entity.CreateSessionRequest
	failed     []entity.UpdateSessionStateRequest
	updateErr  error
	counted    []entity.RecordTelemetryRequest
	killed     []entity.RecordSessionKillRequest
	options    []entity.RecordSessionOptionsRequest
	optionsErr error

	liveAgents int
	runningErr error

	// read answers GetSession; marked are the sessions a restart marked, by
	// holder, and abandoned those whose mark it took off.
	read      func(id string) (entity.SessionView, error)
	marked    map[string]string
	abandoned []string
	refuse    func(sessionID string) (bool, error)
}

func (f *fakeCrud) GetSession(_ context.Context, req entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	s, err := f.read(req.SessionID)
	if err != nil {
		return nil, err
	}
	return &entity.GetSessionResponse{Session: s}, nil
}

func (f *fakeCrud) MarkSessionRestarting(_ context.Context, _, sessionID, holder string, _ bool, hold time.Duration) (bool, error) {
	if f.refuse != nil {
		if ok, err := f.refuse(sessionID); !ok || err != nil {
			return ok, err
		}
	}
	if f.marked == nil {
		f.marked = map[string]string{}
	}
	f.marked[sessionID] = holder
	return holder != "" && hold > 0, nil
}

func (f *fakeCrud) AbandonRestart(_ context.Context, sessionID, _ string) {
	f.abandoned = append(f.abandoned, sessionID)
}

func (f *fakeCrud) CountRunningAgents(context.Context, string) (int, error) {
	return f.liveAgents, f.runningErr
}

func (f *fakeCrud) RecordSessionOptions(_ context.Context, req entity.RecordSessionOptionsRequest) error {
	f.options = append(f.options, req)
	return f.optionsErr
}

func (f *fakeCrud) GetWorkspace(_ context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	f.workspaceAsks = append(f.workspaceAsks, req)
	if f.workspace.ForkOfID != 0 && req.ID == f.workspace.ForkOfID {
		return &entity.GetWorkspaceResponse{Workspace: f.parent}, f.parentErr
	}
	return &entity.GetWorkspaceResponse{Workspace: f.workspace}, f.workspaceErr
}

// ActiveSessionForWorkspace answers active, or with an agent named the first
// session running it, as the controller does.
func (f *fakeCrud) ActiveSessionForWorkspace(_ context.Context, req entity.ActiveSessionRequest) (*entity.SessionView, error) {
	f.asked = append(f.asked, req)
	if req.Agent == "" || f.activeErr != nil {
		return f.active, f.activeErr
	}
	if running := f.running(req.Agent); len(running) > 0 {
		return &running[0], nil
	}
	return nil, nil
}

// ActiveSessionsForWorkspace answers active and the others, those running
// req.Agent when it names one, as the controller does.
func (f *fakeCrud) ActiveSessionsForWorkspace(_ context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error) {
	f.asked = append(f.asked, req)
	if f.activeErr != nil {
		return nil, f.activeErr
	}
	return &entity.ActiveSessionsResponse{Sessions: f.running(req.Agent)}, nil
}

func (f *fakeCrud) running(agent string) []entity.SessionView {
	all := f.others
	if f.active != nil {
		all = append([]entity.SessionView{*f.active}, all...)
	}
	var out []entity.SessionView
	for _, s := range all {
		if agent == "" || s.RunsAgent(agent) {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeCrud) GetMachine(_ context.Context, req entity.GetMachineRequest) (*entity.GetMachineResponse, error) {
	f.machineAsks = append(f.machineAsks, req)
	return &entity.GetMachineResponse{Machine: f.machine}, f.machineErr
}

func (f *fakeCrud) CreateSession(_ context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, req)
	id := session9
	if f.numbered {
		id = monoflake.ID(1000 + len(f.created)).String()
	}
	return &entity.CreateSessionResponse{Session: entity.SessionView{ID: id, Kind: req.Kind, MachineID: req.MachineID}}, nil
}

func (f *fakeCrud) UpdateSessionState(_ context.Context, req entity.UpdateSessionStateRequest) error {
	f.failed = append(f.failed, req)
	return f.updateErr
}

func (f *fakeCrud) RecordTelemetry(_ context.Context, rq entity.RecordTelemetryRequest) error {
	f.counted = append(f.counted, rq)
	return f.telemetryErr
}

func (f *fakeCrud) RecordStopAsked(_ context.Context, _, sessionID string) {
	f.stopAsked = append(f.stopAsked, sessionID)
	if f.onStopAsked != nil {
		f.onStopAsked(sessionID)
	}
}

func (f *fakeCrud) ClaimRestart(_ context.Context, _, holder string, hold time.Duration) (bool, error) {
	f.claims = append(f.claims, holder)
	stopped := f.stoppedAt > 0 && len(f.claims) >= f.stoppedAt
	if f.failsAt > 0 && len(f.claims) >= f.failsAt {
		return false, errors.New("no database")
	}
	return !f.notHeld && !stopped && hold == startAgainHold, f.claimErr
}

func (f *fakeCrud) ReleaseRestart(_ context.Context, _, holder string) {
	f.released = append(f.released, holder)
}

func (f *fakeCrud) ForgetRestarts(_ context.Context, _, workspaceID, agent string) {
	f.forgotten = append(f.forgotten, workspaceID+"/"+agent)
}

func (f *fakeCrud) RecordSessionKill(_ context.Context, req entity.RecordSessionKillRequest) {
	f.killed = append(f.killed, req)
}

// fakeAgents is a workspace with an agent connected, or with the named ones.
type fakeAgents struct {
	connected bool
	as        []string
}

func (a fakeAgents) IsAgentConnected(int64) bool { return a.connected || len(a.as) > 0 }

func (a fakeAgents) IsAgentConnectedAs(_ int64, agent string) bool {
	return slices.Contains(a.as, agent)
}

type fakeTokens struct{ err, supervisorErr error }

func (t fakeTokens) CreateLaunchToken(userID, workspaceID, _ string, _ int64) (string, error) {
	return "tok-" + workspaceID, t.err
}

func (t fakeTokens) CreateSupervisorLaunchToken(userID string, _ auth.Member, workspaceID string, _ int64) (string, error) {
	return "sup-" + userID + "-" + workspaceID, t.supervisorErr
}

// conn is a daemon socket that keeps every control message it is sent.
type conn struct {
	sendErr error
	sent    []wire.Control
	// frames is everything sent, a session's input as well as control.
	frames []wire.Frame
}

func (c *conn) Send(f wire.Frame) error {
	if c.sendErr != nil {
		return c.sendErr
	}
	c.frames = append(c.frames, f)
	if f.Type != wire.TypeControl {
		return nil
	}
	ctl, err := wire.ParseControl(f)
	if err != nil {
		return err
	}
	c.sent = append(c.sent, ctl)
	return nil
}

func (c *conn) Close() error { return nil }

// stopAnswers is a daemon that says how each kill went: why, or nothing when
// the agent ended.
type stopAnswers struct {
	*conn
	reg *machinectrl.Registry
	why string
}

func (c stopAnswers) Send(f wire.Frame) error {
	ctl, err := wire.ParseControl(f)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(wire.StopResult{Error: c.why})
	go c.reg.Deliver(wire.Control{ID: ctl.ID, Op: wire.OpStopResult, Body: body})
	return c.conn.Send(f)
}

func (c *conn) start(t *testing.T) wire.StartSession {
	t.Helper()
	if len(c.sent) != 1 || c.sent[0].Op != wire.OpStartSession {
		t.Fatalf("sent %+v, want one start", c.sent)
	}
	var s wire.StartSession
	if err := json.Unmarshal(c.sent[0].Body, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// launcher is a launcher for workspace 1 in /srv/app, with machine 5
// connected, enabled, and saying caps in its hello.
func launcher(caps ...string) (*Launcher, *fakeCrud, *conn) {
	crud := &fakeCrud{
		workspace: entity.Workspace{ID: 1, Name: "api", WorkingDirectory: "/srv/app"},
		machine:   entity.MachineView{ID: machine5, Enabled: true, Version: wire.MinForkVersion},
	}
	c := &conn{}
	crud.read = func(id string) (entity.SessionView, error) {
		return entity.SessionView{ID: id, Status: machinectrl.SessionStarting}, nil
	}
	reg := machinectrl.NewRegistry("test-instance")
	reg.Add(5, c)
	reg.SetCapabilities(5, c, caps)
	return &Launcher{
		Crud:     crud,
		Agents:   fakeAgents{},
		Machines: reg,
		Tokens:   fakeTokens{},
		URLs:     hosts.Deployment{BaseURL: "https://agentrq.example"},
	}, crud, c
}

// gatewayLauncher is a launcher on a machine and server that can run the
// gateway, which always speaks native ACP.
func gatewayLauncher(caps ...string) (*Launcher, *fakeCrud, *conn) {
	l, crud, c := launcher(append(caps, wire.CapabilityACPVersion)...)
	l.ACPEnabled = func(string) bool { return true }
	return l, crud, c
}

func request(kind string) Request {
	return Request{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Kind: kind}
}

// wantRefusal asserts err is a LaunchError of kind, saying message.
func wantRefusal(t *testing.T, err error, kind error, message string) {
	t.Helper()
	var le *entity.LaunchError
	if !errors.As(err, &le) {
		t.Fatalf("err = %v, want a LaunchError", err)
	}
	if !errors.Is(err, kind) || le.Message != message {
		t.Errorf("err = %v (%q), want %v saying %q", le.Kind, le.Message, kind, message)
	}
}

func TestLaunch_StartsTheAgentAndCountsIt(t *testing.T) {
	l, crud, c := launcher()
	rq := request("claude-code")
	rq.Cols, rq.Rows = 120, 40

	res, err := l.Launch(context.Background(), rq)
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.ID != session9 {
		t.Errorf("session = %+v", res.Session)
	}
	start := c.start(t)
	if start.Dir != "/srv/app" || start.Workspace != "api" || start.ServerName != mcpServerName ||
		start.SessionID != 9 || start.Cols != 120 || start.Rows != 40 || start.Fork != nil {
		t.Errorf("start = %+v", start)
	}
	if want := "https://agentrq.example/mcp/workspace?token=tok-" + workspace1; start.MCPURL != want {
		t.Errorf("mcpUrl = %q, want %q", start.MCPURL, want)
	}
	if start.CoreMCPURL != "" {
		t.Errorf("an ordinary workspace got the core server: %q", start.CoreMCPURL)
	}
	if len(crud.created) != 1 || crud.created[0].WorkspaceID != workspace1 || crud.created[0].Cols != 120 {
		t.Errorf("created %+v", crud.created)
	}
	if len(crud.counted) != 1 || crud.counted[0].Action != entity.ActionAgentLaunchClaudeCode || crud.counted[0].WorkspaceID != 1 {
		t.Errorf("counted %+v", crud.counted)
	}
}

func TestLaunch_TheSupervisorGetsTheCoreServer(t *testing.T) {
	l, crud, c := launcher()
	crud.workspace.Name = entity.SupervisorWorkspaceName
	if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
		t.Fatal(err)
	}
	want := "https://agentrq.example/mcp?token=sup-user-1-" + workspace1
	if got := c.start(t).CoreMCPURL; got != want {
		t.Errorf("coreMcpUrl = %q, want %q", got, want)
	}
}

// A fork of the supervisor is one too, with a token that names the fork, and
// so ends with it. A fork of another workspace is not one for its name.
func TestLaunch_ASupervisorsForkGetsATokenOfItsOwn(t *testing.T) {
	for _, tc := range []struct{ parent, fork, want string }{
		{entity.SupervisorWorkspaceName, "night-shift", "https://agentrq.example/mcp?token=sup-user-1-" + monoflake.ID(2).String()},
		{"api", entity.SupervisorWorkspaceName, ""},
	} {
		l, crud, c := launcher(wire.CapabilityFork)
		crud.workspace = entity.Workspace{ID: 2, Name: tc.fork, ForkOfID: 1}
		crud.parent = entity.Workspace{ID: 1, Name: tc.parent, WorkingDirectory: "/srv/w"}
		rq := request("claude-code")
		rq.WorkspaceID = monoflake.ID(2).String()
		if _, err := l.Launch(context.Background(), rq); err != nil {
			t.Fatal(err)
		}
		if got := c.start(t).CoreMCPURL; got != tc.want {
			t.Errorf("%s, a fork of %s: coreMcpUrl = %q, want %q", tc.fork, tc.parent, got, tc.want)
		}
	}
}

// No supervisor token, no launch: an agent started without the account-wide
// server would look like a supervisor and act like any other workspace.
func TestLaunch_TheSupervisorIsNotStartedWithoutItsToken(t *testing.T) {
	l, crud, c := launcher()
	crud.workspace.Name = entity.SupervisorWorkspaceName
	l.Tokens = fakeTokens{supervisorErr: errDatabaseDown}
	if _, err := l.Launch(context.Background(), request("claude-code")); !errors.Is(err, errDatabaseDown) {
		t.Errorf("err = %v, want %v", err, errDatabaseDown)
	}
	if len(c.sent) != 0 || len(crud.created) != 0 {
		t.Errorf("sent %v, created %v", c.sent, crud.created)
	}
}

// The launch reached the machine; reporting a failed count as a failed launch
// would be a lie the caller acts on.
func TestLaunch_SucceedsWhenTheCountFails(t *testing.T) {
	l, crud, _ := gatewayLauncher()
	crud.telemetryErr = errDatabaseDown
	if _, err := l.Launch(context.Background(), request("acp-gateway")); err != nil {
		t.Fatal(err)
	}
	if len(crud.counted) != 1 || crud.counted[0].Action != entity.ActionAgentLaunchACPNativeV1 {
		t.Errorf("counted %+v", crud.counted)
	}
}

func TestLaunch_DoesNotCountAnUnknownKind(t *testing.T) {
	l, crud, _ := launcher()
	if _, err := l.Launch(context.Background(), request("something-else")); err != nil {
		t.Fatal(err)
	}
	if len(crud.counted) != 0 {
		t.Errorf("counted %+v", crud.counted)
	}
}

func TestLaunch_AForkRunsInAFolderMadeFromItsParents(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityFork)
	crud.workspace = entity.Workspace{ID: 2, Name: "api-fork", ForkOfID: 1}
	crud.parent = entity.Workspace{ID: 1, Name: "api", WorkingDirectory: "/srv/api"}
	rq := request("claude-code")
	rq.WorkspaceID = monoflake.ID(2).String()

	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	start := c.start(t)
	if start.Dir != "/srv/api" || start.Fork == nil || start.Fork.ID != monoflake.ID(2).String() || start.Fork.From != "/srv/api" {
		t.Errorf("start = %+v fork = %+v", start, start.Fork)
	}
}

func TestLaunch_ClaudeCodeCarriesItsModelAndEffort(t *testing.T) {
	l, _, c := launcher(wire.CapabilityClaudeOptions)
	rq := request("claude-code")
	rq.Model, rq.Effort = "opus", "high"
	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if start := c.start(t); start.Model != "opus" || start.Effort != "high" {
		t.Errorf("start = %+v", start)
	}
}

// The session keeps the effort it was launched with: Claude Code in a
// terminal reports neither model nor effort, so the task's chip reads them here.
func TestLaunch_ClaudeCodeSessionKeepsItsModelAndEffort(t *testing.T) {
	l, f, _ := launcher(wire.CapabilityClaudeOptions)
	rq := request("claude-code")
	rq.Model, rq.Effort = "sonnet", "high"
	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if len(f.created) != 1 || f.created[0].Model != "sonnet" || f.created[0].Effort != "high" {
		t.Errorf("created = %+v", f.created)
	}
}

func TestLaunch_ClaudeCodeCarriesItsAutocompactWindow(t *testing.T) {
	l, _, c := launcher(wire.CapabilityAutocompact)
	rq := request("claude-code")
	rq.Autocompact = "600k"
	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if start := c.start(t); start.Autocompact != "600k" {
		t.Errorf("start = %+v", start)
	}
}

func TestLaunch_GatewayCarriesTheConsentToAnUnverifiedInstall(t *testing.T) {
	l, _, c := gatewayLauncher()
	rq := request("acp-gateway")
	rq.Agent, rq.AllowUnverified = "crow-cli", true
	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if start := c.start(t); !start.AllowUnverified {
		t.Errorf("start = %+v", start)
	}
}

// A gateway launch reaches the daemon with its ACP version, blank being v1,
// and is counted by that version.
func TestLaunch_GatewayStartsInNativeACPMode(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    string
		action  entity.Action
	}{
		{"1", "1", entity.ActionAgentLaunchACPNativeV1},
		{"", "1", entity.ActionAgentLaunchACPNativeV1},
	} {
		t.Run("acpVersion "+tc.version, func(t *testing.T) {
			l, crud, c := gatewayLauncher()
			rq := request("acp-gateway")
			rq.Agent, rq.ACPVersion = "codex-acp", tc.version
			if _, err := l.Launch(context.Background(), rq); err != nil {
				t.Fatal(err)
			}
			if start := c.start(t); start.ACPVersion != tc.want {
				t.Errorf("the daemon was sent acpVersion %q, want %q", start.ACPVersion, tc.want)
			}
			if len(crud.counted) != 1 || crud.counted[0].Action != tc.action {
				t.Errorf("counted %+v, want one %s", crud.counted, tc.action)
			}
		})
	}
}

// The native ACP gates, each before a session row or a frame.
func TestLaunch_NativeACPRefusals(t *testing.T) {
	on := func(string) bool { return true }
	cases := []struct {
		name    string
		kind    string
		version string
		caps    []string
		enabled func(string) bool
		err     error
		message string
	}{
		{"acpVersion on claude-code is refused", "claude-code", "1", []string{wire.CapabilityACPVersion}, on,
			entity.ErrLaunchInvalid, "acpVersion applies only to the ACP gateway"},
		{"v2 is refused", "acp-gateway", "2", []string{wire.CapabilityACPVersion}, on,
			entity.ErrLaunchInvalid, "acpVersion must be 1"},
		{"any other acpVersion is refused", "acp-gateway", "3", []string{wire.CapabilityACPVersion}, on,
			entity.ErrLaunchInvalid, "acpVersion must be 1"},
		{"a daemon without the capability gets the update message", "acp-gateway", "1", nil, on,
			entity.ErrLaunchBusy, "update agentrqd on this machine to start the ACP gateway"},
		{"a blank version needs the capability too", "acp-gateway", "", nil, on,
			entity.ErrLaunchBusy, "update agentrqd on this machine to start the ACP gateway"},
		{"a switched-off version is refused", "acp-gateway", "1", []string{wire.CapabilityACPVersion},
			func(string) bool { return false }, entity.ErrLaunchBusy, "native ACP v1 is turned off on this server"},
		{"a blank version is refused when v1 is off", "acp-gateway", "", []string{wire.CapabilityACPVersion},
			func(string) bool { return false }, entity.ErrLaunchBusy, "native ACP v1 is turned off on this server"},
		{"a server that offers no native ACP refuses it", "acp-gateway", "1", []string{wire.CapabilityACPVersion}, nil,
			entity.ErrLaunchBusy, "native ACP v1 is turned off on this server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := launcher(tc.caps...)
			l.ACPEnabled = tc.enabled
			rq := request(tc.kind)
			rq.Agent, rq.ACPVersion = "codex-acp", tc.version

			_, err := l.Launch(context.Background(), rq)
			wantRefusal(t, err, tc.err, tc.message)
			if len(crud.created) != 0 || len(c.sent) != 0 {
				t.Errorf("a refused launch left created=%v sent=%v", crud.created, c.sent)
			}
		})
	}
}

// Every refusal comes before a session row or a frame, so it leaves nothing
// behind.
func TestLaunch_Refusals(t *testing.T) {
	oneAgent(t) // the busy cases are any agent's; one agent's own are in agentlaunch_agents_test.go
	cases := []struct {
		name    string
		caps    []string
		arrange func(*Launcher, *fakeCrud, *Request)
		kind    error
		message string
	}{
		{"no workspace", nil, func(_ *Launcher, _ *fakeCrud, rq *Request) { rq.WorkspaceID = "" },
			entity.ErrLaunchInvalid, "name a workspace and a machine to launch an agent"},
		{"no machine", nil, func(_ *Launcher, _ *fakeCrud, rq *Request) { rq.MachineID = "" },
			entity.ErrLaunchInvalid, "name a workspace and a machine to launch an agent"},
		{"an agent is connected", nil, func(l *Launcher, _ *fakeCrud, _ *Request) { l.Agents = fakeAgents{connected: true} },
			entity.ErrLaunchBusy, "this workspace already has an agent connected"},
		{"an agent is starting", nil, func(_ *Launcher, f *fakeCrud, _ *Request) { f.active = &entity.SessionView{Status: "starting"} },
			entity.ErrLaunchBusy, "this workspace already has an agent starting on a machine"},
		{"an agent on a machine that waits", nil, func(_ *Launcher, f *fakeCrud, _ *Request) {
			f.active = &entity.SessionView{Status: "running", MachineID: "m"}
			f.machine.Name, f.machine.NeedsConfirmation = "build-box", true
		}, entity.ErrLaunchBusy, "this workspace already has an agent on build-box, which waits to be confirmed on its page"},
		{"no folder", nil, func(_ *Launcher, f *fakeCrud, _ *Request) { f.workspace.WorkingDirectory = "" },
			entity.ErrLaunchNoFolder, "set this workspace's working directory before launching an agent"},
		{"a fork whose parent has no folder", nil, func(_ *Launcher, f *fakeCrud, _ *Request) {
			f.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
			f.parent = entity.Workspace{ID: 3, Name: "api"}
		}, entity.ErrLaunchNoFolder, "set api's working directory before launching an agent in its fork"},
		{"the machine is disabled", nil, func(_ *Launcher, f *fakeCrud, _ *Request) { f.machine.Enabled = false },
			entity.ErrLaunchBusy, "that machine is disabled"},
		{"the machine is held", nil, func(_ *Launcher, f *fakeCrud, _ *Request) { f.machine.NeedsConfirmation = true },
			entity.ErrLaunchUnreachable, "confirm that machine on its page first"},
		{"the machine is at its cap", nil, func(_ *Launcher, f *fakeCrud, _ *Request) { f.machine.Sessions, f.machine.SessionLimit = 2, 2 },
			entity.ErrLaunchBusy, "2 agents already running on this machine, and the limit is 2"},
		{"no machine connections", nil, func(l *Launcher, _ *fakeCrud, _ *Request) { l.Machines = nil },
			entity.ErrLaunchUnavailable, "machine connections are not available on this server"},
		{"the machine is offline", nil, func(_ *Launcher, _ *fakeCrud, rq *Request) { rq.MachineID = monoflake.ID(6).String() },
			entity.ErrLaunchBusy, "that machine is not connected"},
		{"a fork on a daemon without forks", nil, func(_ *Launcher, f *fakeCrud, _ *Request) {
			f.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
			f.parent = entity.Workspace{ID: 3, WorkingDirectory: "/srv/api"}
		}, entity.ErrLaunchBusy, "update agentrqd on this machine to run a fork (it needs " + wire.MinForkVersion + " or newer)"},
		{"a fork on a daemon below the floor", []string{wire.CapabilityFork}, func(_ *Launcher, f *fakeCrud, _ *Request) {
			f.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
			f.parent = entity.Workspace{ID: 3, WorkingDirectory: "/srv/api"}
			f.machine.Version = "0.9.2"
		}, entity.ErrLaunchBusy, "update agentrqd on this machine to run a fork (it needs " + wire.MinForkVersion + " or newer)"},
		{"a Claude model on a daemon that would drop it", nil, func(_ *Launcher, _ *fakeCrud, rq *Request) { rq.Effort = "max" },
			entity.ErrLaunchBusy, "update agentrqd on this machine to choose Claude Code's model or effort, or leave both blank"},
		{"an autocompact window on a daemon that would drop it", []string{wire.CapabilityClaudeOptions}, func(_ *Launcher, _ *fakeCrud, rq *Request) {
			rq.Effort, rq.Autocompact = "max", "600k"
		}, entity.ErrLaunchBusy, "update agentrqd on this machine to choose Claude Code's auto-compact window, or leave it at the default"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := launcher(tc.caps...)
			rq := request("claude-code")
			tc.arrange(l, crud, &rq)

			_, err := l.Launch(context.Background(), rq)
			wantRefusal(t, err, tc.kind, tc.message)
			if len(crud.created) != 0 || len(c.sent) != 0 {
				t.Errorf("a refused launch left created=%v sent=%v", crud.created, c.sent)
			}
		})
	}
}

func TestLaunch_UnderTheCapOrWithNone(t *testing.T) {
	for name, m := range map[string]struct{ sessions, limit int }{
		"under the cap": {1, 2},
		"no cap":        {50, 0},
	} {
		t.Run(name, func(t *testing.T) {
			l, crud, _ := launcher(wire.CapabilityClaudeOptions)
			crud.machine.Sessions, crud.machine.SessionLimit = m.sessions, m.limit
			if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
				t.Fatalf("Launch: %v", err)
			}
		})
	}
}

type limits license.Limits

func (l limits) Limits(context.Context) license.Limits { return license.Limits(l) }

func TestLaunch_TheLicenseLimitsRunningAgents(t *testing.T) {
	l, crud, _ := launcher(wire.CapabilityClaudeOptions)
	l.License = limits{MaxRunningAgentsPerUser: 2}
	crud.liveAgents = 2
	_, err := l.Launch(context.Background(), request("claude-code"))
	wantRefusal(t, err, entity.ErrLaunchBusy, "2 agents already running or starting on your machines, and this server's license allows 2 at once")

	crud.liveAgents = 1
	if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
		t.Fatalf("under the limit: %v", err)
	}

	if len(l.starting) != 0 {
		t.Fatalf("a launch left its seat held: %v", l.starting)
	}

	// A launch in flight holds its seat until its session row is written:
	// parallel launches in other workspaces count it.
	rq := request("claude-code")
	if _, ok := l.holdSeat(rq.UserID, 1, 2); !ok {
		t.Fatal("the first seat")
	}
	_, err = l.Launch(context.Background(), rq)
	wantRefusal(t, err, entity.ErrLaunchBusy, "2 agents already running or starting on your machines, and this server's license allows 2 at once")
	l.freeSeat(rq.UserID)
	if len(l.starting) != 0 {
		t.Fatalf("seats left held: %v", l.starting)
	}

	boom := errors.New("boom")
	crud.runningErr = boom
	if _, err := l.Launch(context.Background(), request("claude-code")); !errors.Is(err, boom) {
		t.Fatalf("a count that fails: %v", err)
	}
}

// What the crud layer or the token service refuses with is passed on as it
// is, for the caller to map.
func TestLaunch_PassesOnWhatItCannotRead(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(*Launcher, *fakeCrud)
	}{
		{"workspace", func(_ *Launcher, f *fakeCrud) { f.workspaceErr = errDatabaseDown }},
		{"active session", func(_ *Launcher, f *fakeCrud) { f.activeErr = errDatabaseDown }},
		{"fork parent", func(_ *Launcher, f *fakeCrud) {
			f.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
			f.parentErr = errDatabaseDown
		}},
		{"machine", func(_ *Launcher, f *fakeCrud) { f.machineErr = errDatabaseDown }},
		{"token", func(l *Launcher, _ *fakeCrud) { l.Tokens = fakeTokens{err: errDatabaseDown} }},
		{"session", func(_ *Launcher, f *fakeCrud) { f.createErr = errDatabaseDown }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := launcher()
			tc.arrange(l, crud)
			if _, err := l.Launch(context.Background(), request("claude-code")); !errors.Is(err, errDatabaseDown) {
				t.Errorf("err = %v, want %v", err, errDatabaseDown)
			}
			if len(c.sent) != 0 {
				t.Errorf("sent %v", c.sent)
			}
		})
	}
}

// sessionTokens mints a token that says which session it was asked for.
type sessionTokens struct {
	fakeTokens
	got *[]string
}

func (t sessionTokens) CreateLaunchToken(_, workspaceID, sessionID string, _ int64) (string, error) {
	*t.got = append(*t.got, workspaceID+"/"+sessionID)
	return "tok", nil
}

// The server knows an agent's connection by the session its token names.
func TestLaunch_TheTokenNamesTheSession(t *testing.T) {
	l, _, c := launcher()
	var got []string
	l.Tokens = sessionTokens{got: &got}
	rq := request("claude-code")
	if _, err := l.Launch(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if want := []string{rq.WorkspaceID + "/" + session9}; !slices.Equal(got, want) || monoflake.ID(int64(c.start(t).SessionID)).String() != session9 {
		t.Errorf("minted for %q, want %q", got, want)
	}
}

// A row with no token must not block the workspace's next launch.
func TestLaunch_ATokenThatFailsMarksTheSessionFailed(t *testing.T) {
	l, crud, _ := launcher()
	l.Tokens = fakeTokens{err: errDatabaseDown}
	if _, err := l.Launch(context.Background(), request("claude-code")); !errors.Is(err, errDatabaseDown) {
		t.Errorf("err = %v, want %v", err, errDatabaseDown)
	}
	if len(crud.failed) != 1 || crud.failed[0].SessionID != session9 || crud.failed[0].Status != machinectrl.SessionFailed {
		t.Errorf("failed = %+v", crud.failed)
	}
}

// The row exists and the daemon never heard about it: marking it failed is
// what stops it blocking the workspace's next launch.
func TestLaunch_AStartThatCannotBeSentMarksTheSessionFailed(t *testing.T) {
	for _, updateErr := range []error{nil, errDatabaseDown} {
		l, crud, c := launcher()
		c.sendErr = errors.New("socket closed")
		crud.updateErr = updateErr

		_, err := l.Launch(context.Background(), request("claude-code"))
		wantRefusal(t, err, entity.ErrLaunchUnreachable, "could not reach that machine")
		if len(crud.failed) != 1 || crud.failed[0].SessionID != session9 ||
			crud.failed[0].Status != machinectrl.SessionFailed || crud.failed[0].Error != "socket closed" || crud.failed[0].EndedAt == nil {
			t.Errorf("failed = %+v", crud.failed)
		}
		if len(crud.counted) != 0 {
			t.Errorf("an undelivered launch was counted: %+v", crud.counted)
		}
	}
}

func TestStop_KillsTheRunningSessionAndCountsIt(t *testing.T) {
	l, crud, c := launcher()
	crud.active = &entity.SessionView{ID: session9, MachineID: machine5, WorkspaceID: workspace1, Kind: "claude-code", Status: "running"}

	session, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if err != nil {
		t.Fatal(err)
	}
	if *session != *crud.active {
		t.Errorf("session = %+v", session)
	}
	if len(c.sent) != 1 || c.sent[0].Op != wire.OpKillSession {
		t.Fatalf("sent %+v", c.sent)
	}
	var kill wire.KillSession
	if err := json.Unmarshal(c.sent[0].Body, &kill); err != nil || kill.SessionID != 9 {
		t.Errorf("kill = %+v (%v)", kill, err)
	}
	if len(crud.killed) != 1 || crud.killed[0] != (entity.RecordSessionKillRequest{UserID: "user-1", WorkspaceID: workspace1, SessionID: session9, Kind: "claude-code"}) {
		t.Errorf("killed %+v", crud.killed)
	}
	if !slices.Equal(crud.stopAsked, []string{session9}) {
		t.Errorf("asked to stop %v, or it would be started again", crud.stopAsked)
	}
	// Before the sessions are listed, and again once each is asked to stop.
	if !slices.Equal(crud.forgotten, []string{workspace1 + "/", workspace1 + "/"}) {
		t.Errorf("forgot %v: one waiting to be started again would be", crud.forgotten)
	}
}

// A stop the machine could not carry out is not a stop: the caller reads why,
// and nothing is counted.
func TestStop_AnAgentThatWouldNotStopIsNotStopped(t *testing.T) {
	l, crud, c := launcher()
	daemon := stopAnswers{conn: c, reg: l.Machines, why: "kill: permission denied"}
	l.Machines.Add(5, daemon)
	l.Machines.SetCapabilities(5, daemon, []string{wire.CapabilityStopResult})
	crud.active = &entity.SessionView{ID: session9, MachineID: machine5, WorkspaceID: workspace1, Kind: "claude-code", Status: "running"}

	session, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	wantRefusal(t, err, entity.ErrLaunchStillRunning, "the agent could not be stopped and is still running: kill: permission denied")
	if session != nil || len(crud.killed) != 0 {
		t.Errorf("session = %+v, counted %+v", session, crud.killed)
	}
}

func TestStop_AnAnswerNobodyCanReadIsNotAStop(t *testing.T) {
	l, crud, c := launcher()
	l.Machines.SetCapabilities(5, c, []string{wire.CapabilityStopResult})
	crud.active = &entity.SessionView{ID: session9, MachineID: machine5, WorkspaceID: workspace1, Kind: "claude-code", Status: "running"}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err := l.Stop(ctx, StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	wantRefusal(t, err, entity.ErrLaunchUnreachable, machinectrl.ErrStopUnanswered.Error())
	// The kill was sent: it is counted as one.
	if len(crud.killed) != 1 {
		t.Errorf("counted %+v", crud.killed)
	}
}

// A restart can put a new session in the place of one already listed, before
// that one is asked to stop: the new one is stopped too.
func TestStop_StopsWhatReplacedASessionMeanwhile(t *testing.T) {
	l, crud, c := launcher()
	old := entity.SessionView{ID: session9, MachineID: machine5, WorkspaceID: workspace1, Kind: "claude-code", Status: "running"}
	next := old
	next.ID = monoflake.ID(10).String()
	crud.active = &old
	crud.onStopAsked = func(id string) {
		if id == old.ID {
			crud.active = &next
		}
	}
	got, err := l.Stop(t.Context(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if err != nil || got.ID != old.ID {
		t.Fatalf("stopped %+v, %v", got, err)
	}
	if !slices.Equal(crud.stopAsked, []string{old.ID, next.ID}) || len(c.sent) != 2 {
		t.Errorf("asked to stop %v, sent %v", crud.stopAsked, ops(c))
	}
}

func TestStop_NothingRunningIsNoError(t *testing.T) {
	l, crud, c := launcher()
	session, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if session != nil || err != nil || len(c.sent) != 0 || len(crud.killed) != 0 {
		t.Errorf("session = %v err = %v sent = %v killed = %v", session, err, c.sent, crud.killed)
	}
}

func TestStop_Refusals(t *testing.T) {
	running := &entity.SessionView{ID: session9, MachineID: machine5, Status: "running"}
	cases := []struct {
		name    string
		arrange func(*Launcher, *fakeCrud, *conn, *StopRequest)
		kind    error
		message string
	}{
		{"no workspace", func(_ *Launcher, _ *fakeCrud, _ *conn, rq *StopRequest) { rq.WorkspaceID = "" },
			entity.ErrLaunchInvalid, "name a workspace to stop its agent"},
		{"no machine connections", func(l *Launcher, _ *fakeCrud, _ *conn, _ *StopRequest) { l.Machines = nil },
			entity.ErrLaunchUnavailable, "machine connections are not available on this server"},
		{"the machine is offline", func(_ *Launcher, f *fakeCrud, _ *conn, _ *StopRequest) {
			f.active = &entity.SessionView{ID: session9, MachineID: monoflake.ID(6).String()}
		}, entity.ErrLaunchBusy, "that machine is not connected"},
		{"the machine cannot be reached", func(_ *Launcher, _ *fakeCrud, c *conn, _ *StopRequest) { c.sendErr = errors.New("socket closed") },
			entity.ErrLaunchUnreachable, "could not reach that machine"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := launcher()
			crud.active = running
			rq := StopRequest{UserID: "user-1", WorkspaceID: workspace1}
			tc.arrange(l, crud, c, &rq)

			_, err := l.Stop(context.Background(), rq)
			wantRefusal(t, err, tc.kind, tc.message)
			if len(crud.killed) != 0 {
				t.Errorf("a refused stop was counted: %+v", crud.killed)
			}
		})
	}
}

func TestStop_PassesOnWhatItCannotRead(t *testing.T) {
	l, crud, _ := launcher()
	crud.activeErr = errDatabaseDown
	if _, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1}); !errors.Is(err, errDatabaseDown) {
		t.Errorf("err = %v", err)
	}
}

// Every kind the supervisor offers is one this server counts.
func TestKindsAreAllCounted(t *testing.T) {
	for _, kind := range Kinds {
		if _, ok := launchAction(kind); !ok {
			t.Errorf("%q is offered but not counted", kind)
		}
	}
	if _, ok := launchAction(""); ok || slices.Contains(Kinds, "") {
		t.Error("an empty kind is counted")
	}
}

// A second launch while the first is between its checks and its session row
// is refused, and the workspace is free again once the first returns.
func TestLaunch_OneAtATimePerWorkspace(t *testing.T) {
	oneAgent(t)
	l, crud, c := launcher()
	if !l.claim(launchKey{workspaceID: 1}) {
		t.Fatal("a free workspace could not be claimed")
	}
	_, err := l.Launch(context.Background(), request("claude-code"))
	wantRefusal(t, err, entity.ErrLaunchBusy, "this workspace already has an agent starting")
	if len(crud.created) != 0 || len(c.sent) != 0 {
		t.Errorf("a refused launch left created=%v sent=%v", crud.created, c.sent)
	}

	l.release(launchKey{workspaceID: 1})
	for range 2 {
		if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
			t.Fatalf("after release: %v", err)
		}
	}
	if !l.claim(launchKey{workspaceID: 1}) {
		t.Error("a finished launch kept the workspace claimed")
	}
}

// runningClaude is Claude Code running in workspace 1's terminal, as session 77
// on machine 5, launched on Opus at high effort.
func runningClaude() *entity.SessionView {
	return &entity.SessionView{ID: monoflake.ID(77).String(), MachineID: machine5, Kind: "claude-code", Status: "running", Model: "opus", Effort: "high"}
}

// Claude Code in a terminal switches when /model or /effort is typed into it,
// and the session keeps what was typed, since Claude Code reports neither.
func TestSetClaudeOption_TypesTheSwitchIntoClaudeCode(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rq            ClaudeOptionRequest
		typed         string
		model, effort string
	}{
		{"a model", ClaudeOptionRequest{Model: "sonnet[1m]"}, "/model sonnet[1m]\r", "sonnet[1m]", "high"},
		{"an effort", ClaudeOptionRequest{Effort: "max"}, "/effort max\r", "opus", "max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, f, c := launcher()
			f.active = runningClaude()
			tc.rq.UserID, tc.rq.WorkspaceID = "user-1", workspace1
			got, err := l.SetClaudeOption(context.Background(), tc.rq)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.frames) != 1 || c.frames[0].Type != wire.TypeInput || c.frames[0].SessionID != 77 || string(c.frames[0].Payload) != tc.typed {
				t.Errorf("frames = %+v, want %q typed into session 77", c.frames, tc.typed)
			}
			want := entity.RecordSessionOptionsRequest{UserID: "user-1", SessionID: monoflake.ID(77).String(), Model: tc.rq.Model, Effort: tc.rq.Effort}
			if len(f.options) != 1 || f.options[0] != want {
				t.Errorf("recorded %+v, want %+v", f.options, want)
			}
			if got.Model != tc.model || got.Effort != tc.effort {
				t.Errorf("session says %q at %q, want %q at %q", got.Model, got.Effort, tc.model, tc.effort)
			}
		})
	}
}

// A switch typed but not kept still stands: Claude Code already switched.
func TestSetClaudeOption_KeepsATypedSwitchItCouldNotRecord(t *testing.T) {
	l, f, c := launcher()
	f.active, f.optionsErr = runningClaude(), errors.New("database is down")
	if _, err := l.SetClaudeOption(context.Background(), ClaudeOptionRequest{UserID: "user-1", WorkspaceID: workspace1, Model: "sonnet"}); err != nil {
		t.Fatalf("err = %v, want the switch to stand", err)
	}
	if len(c.frames) != 1 {
		t.Errorf("frames = %+v", c.frames)
	}
}

// Nothing is typed that is not one switch Claude Code takes, nor into anything
// but a Claude Code running in a terminal.
func TestSetClaudeOption_TypesNothingItShouldNot(t *testing.T) {
	lookupErr := errors.New("database is down")
	for _, tc := range []struct {
		name    string
		rq      ClaudeOptionRequest
		active  *entity.SessionView
		lookErr error
		sendErr error
		want    error
	}{
		{"neither a model nor an effort", ClaudeOptionRequest{}, runningClaude(), nil, nil, entity.ErrLaunchInvalid},
		{"both at once", ClaudeOptionRequest{Model: "opus", Effort: "high"}, runningClaude(), nil, nil, entity.ErrLaunchInvalid},
		{"a model that would run another command", ClaudeOptionRequest{Model: "opus\r/exit"}, runningClaude(), nil, nil, entity.ErrLaunchInvalid},
		{"a model that reads as a flag", ClaudeOptionRequest{Model: "-p"}, runningClaude(), nil, nil, entity.ErrLaunchInvalid},
		{"an effort Claude Code does not take", ClaudeOptionRequest{Effort: "ultra"}, runningClaude(), nil, nil, entity.ErrLaunchInvalid},
		{"no session", ClaudeOptionRequest{Model: "opus"}, nil, nil, nil, ErrNoClaudeTerminal},
		{"a gateway", ClaudeOptionRequest{Model: "opus"}, &entity.SessionView{ID: monoflake.ID(77).String(), MachineID: machine5, Kind: "acp-gateway", Status: "running"}, nil, nil, ErrNoClaudeTerminal},
		{"Claude Code still starting", ClaudeOptionRequest{Model: "opus"}, &entity.SessionView{ID: monoflake.ID(77).String(), MachineID: machine5, Kind: "claude-code", Status: "starting"}, nil, nil, ErrNoClaudeTerminal},
		{"a lookup that failed", ClaudeOptionRequest{Model: "opus"}, nil, lookupErr, nil, lookupErr},
		{"a session with no id", ClaudeOptionRequest{Model: "opus"}, &entity.SessionView{MachineID: machine5, Kind: "claude-code", Status: "running"}, nil, nil, wire.ErrNoSession},
		{"a machine that is gone", ClaudeOptionRequest{Model: "opus"}, runningClaude(), nil, errors.New("closed"), entity.ErrLaunchUnreachable},
		{"a question open in the terminal", ClaudeOptionRequest{Model: "opus"}, func() *entity.SessionView { s := runningClaude(); s.Asking = true; return s }(), nil, nil, entity.ErrLaunchBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, f, c := launcher()
			f.active, f.activeErr, c.sendErr = tc.active, tc.lookErr, tc.sendErr
			tc.rq.UserID, tc.rq.WorkspaceID = "user-1", workspace1
			if _, err := l.SetClaudeOption(context.Background(), tc.rq); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if len(c.frames) != 0 || len(f.options) != 0 {
				t.Errorf("typed %+v and recorded %+v, want nothing", c.frames, f.options)
			}
		})
	}
}
