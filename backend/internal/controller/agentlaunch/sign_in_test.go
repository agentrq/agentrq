// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

func signInRequest() SignInRequest {
	return SignInRequest{
		UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5,
		Agent: "example-agent", Method: "device", MethodType: "agent",
	}
}

func TestSignIn_RunsTheLoginInATerminalAndCountsIt(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityAcpSignIn)
	// A login is no agent: one already connected does not refuse it.
	l.Agents = fakeAgents{connected: true}
	rq := signInRequest()
	rq.AllowUnverified, rq.Cols, rq.Rows = true, 100, 30

	res, err := l.SignIn(context.Background(), rq)
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.ID != session9 || res.Session.Kind != model.SessionKindACPLogin {
		t.Errorf("session = %+v", res.Session)
	}
	start := c.start(t)
	want := wire.StartSession{SessionID: 9, Kind: model.SessionKindACPLogin, Dir: "/srv/app", Agent: "example-agent",
		AuthMethod: "device", AllowUnverified: true, Cols: 100, Rows: 30}
	if start.SessionID != want.SessionID || start.Kind != want.Kind || start.Dir != want.Dir || start.Agent != want.Agent ||
		start.AuthMethod != want.AuthMethod || !start.AllowUnverified || start.Cols != 100 || start.Rows != 30 {
		t.Errorf("start = %+v, want %+v", start, want)
	}
	// A login never reads the workspace, so it carries no address or token.
	if start.MCPURL != "" || start.CoreMCPURL != "" || start.Fork != nil {
		t.Errorf("a login was given the workspace: %+v", start)
	}
	if len(crud.created) != 1 || crud.created[0].Kind != model.SessionKindACPLogin || crud.created[0].MachineID != machine5 {
		t.Errorf("created %+v", crud.created)
	}
	if len(crud.signIns) != 1 || crud.signIns[0] != (entity.RecordAgentSignInRequest{
		UserID: "user-1", WorkspaceID: workspace1, SessionID: session9, MethodType: "agent",
	}) {
		t.Errorf("counted %+v", crud.signIns)
	}
}

func TestSignIn_NoMachineIsTheOneRunningTheWorkspacesAgent(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityAcpSignIn)
	// The workspace's newest agent is another one, on another machine: the
	// sign-in goes where the agent it names runs.
	crud.active = &entity.SessionView{ID: session9, MachineID: monoflake.ID(6).String(), Kind: "acp-gateway", Agent: "other-agent", Status: "running"}
	crud.others = []entity.SessionView{{ID: session9, MachineID: machine5, Kind: "acp-gateway", Agent: "example-agent", Status: "running"}}
	rq := signInRequest()
	rq.MachineID = ""

	if _, err := l.SignIn(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if c.start(t).AuthMethod != "device" || crud.created[0].MachineID != machine5 {
		t.Errorf("created %+v", crud.created)
	}
	if asked := crud.asked[len(crud.asked)-1]; asked.Agent != "example-agent" {
		t.Errorf("asked for %+v, want the machine running example-agent", asked)
	}
}

func TestSignIn_AForkSignsInInItsParentsFolder(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityAcpSignIn)
	crud.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
	crud.parent = entity.Workspace{ID: 3, WorkingDirectory: "/srv/api"}

	if _, err := l.SignIn(context.Background(), signInRequest()); err != nil {
		t.Fatal(err)
	}
	if start := c.start(t); start.Dir != "/srv/api" || start.Fork != nil {
		t.Errorf("start = %+v, want the parent's folder and no fork made", start)
	}
}

// No method installs the agent, in the same terminal a login runs in.
func TestSignIn_NoMethodInstallsTheAgent(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityAcpSignIn, wire.CapabilityAcpInstall)
	rq := signInRequest()
	rq.Method, rq.MethodType = "", "install"

	if _, err := l.SignIn(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	if start := c.start(t); start.Kind != model.SessionKindACPLogin || start.Agent != "example-agent" || start.AuthMethod != "" {
		t.Errorf("start = %+v, want an acp-login with no method", start)
	}
	if len(crud.signIns) != 1 || crud.signIns[0].MethodType != "install" {
		t.Errorf("counted %+v", crud.signIns)
	}
}

// Every refusal comes before a session row or a frame.
func TestSignIn_Refusals(t *testing.T) {
	cases := []struct {
		name    string
		caps    []string
		arrange func(*Launcher, *fakeCrud, *SignInRequest)
		kind    error
		message string
	}{
		{"no workspace", nil, func(_ *Launcher, _ *fakeCrud, rq *SignInRequest) { rq.WorkspaceID = "" },
			entity.ErrLaunchInvalid, "name a workspace and an agent"},
		{"no agent", nil, func(_ *Launcher, _ *fakeCrud, rq *SignInRequest) { rq.Agent = "" },
			entity.ErrLaunchInvalid, "name a workspace and an agent"},
		{"an install on a daemon that predates it", nil, func(_ *Launcher, _ *fakeCrud, rq *SignInRequest) { rq.Method = "" },
			entity.ErrLaunchBusy, "update agentrqd on this machine to install an agent from AgentRQ"},
		{"no machine and nothing running", nil, func(_ *Launcher, _ *fakeCrud, rq *SignInRequest) { rq.MachineID = "" },
			entity.ErrLaunchInvalid, "choose a machine to sign the agent in on"},
		{"no folder", nil, func(_ *Launcher, f *fakeCrud, _ *SignInRequest) { f.workspace.WorkingDirectory = "" },
			entity.ErrLaunchNoFolder, "set this workspace's working directory before launching an agent"},
		{"the machine is disabled", nil, func(_ *Launcher, f *fakeCrud, _ *SignInRequest) { f.machine.Enabled = false },
			entity.ErrLaunchBusy, "that machine is disabled"},
		{"no machine connections", nil, func(l *Launcher, _ *fakeCrud, _ *SignInRequest) { l.Machines = nil },
			entity.ErrLaunchUnavailable, "machine connections are not available on this server"},
		{"the machine is offline", nil, func(_ *Launcher, _ *fakeCrud, rq *SignInRequest) { rq.MachineID = monoflake.ID(6).String() },
			entity.ErrLaunchBusy, "that machine is not connected"},
		{"a daemon that predates sign-in", []string{wire.CapabilityACPVersion}, func(*Launcher, *fakeCrud, *SignInRequest) {},
			entity.ErrLaunchBusy, "update agentrqd on this machine to sign an agent in from AgentRQ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caps := tc.caps
			if caps == nil {
				caps = []string{wire.CapabilityAcpSignIn}
			}
			l, crud, c := launcher(caps...)
			rq := signInRequest()
			tc.arrange(l, crud, &rq)

			_, err := l.SignIn(context.Background(), rq)
			wantRefusal(t, err, tc.kind, tc.message)
			if len(crud.created) != 0 || len(c.sent) != 0 || len(crud.signIns) != 0 {
				t.Errorf("a refused sign-in left created=%v sent=%v counted=%v", crud.created, c.sent, crud.signIns)
			}
		})
	}
}

// What the crud layer refuses with is passed on as it is, for the caller to
// map.
func TestSignIn_PassesOnWhatItCannotRead(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(*fakeCrud, *SignInRequest)
	}{
		{"workspace", func(f *fakeCrud, _ *SignInRequest) { f.workspaceErr = errDatabaseDown }},
		{"active session", func(f *fakeCrud, rq *SignInRequest) { f.activeErr, rq.MachineID = errDatabaseDown, "" }},
		{"fork parent", func(f *fakeCrud, _ *SignInRequest) {
			f.workspace = entity.Workspace{ID: 2, ForkOfID: 3}
			f.parentErr = errDatabaseDown
		}},
		{"machine", func(f *fakeCrud, _ *SignInRequest) { f.machineErr = errDatabaseDown }},
		{"session", func(f *fakeCrud, _ *SignInRequest) { f.createErr = errDatabaseDown }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := launcher(wire.CapabilityAcpSignIn)
			rq := signInRequest()
			tc.arrange(crud, &rq)
			if _, err := l.SignIn(context.Background(), rq); !errors.Is(err, errDatabaseDown) {
				t.Errorf("err = %v, want %v", err, errDatabaseDown)
			}
			if len(c.sent) != 0 {
				t.Errorf("sent %v", c.sent)
			}
		})
	}
}

func TestSignIn_AStartThatCannotBeSentMarksTheSessionFailed(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityAcpSignIn)
	c.sendErr = errors.New("socket closed")

	_, err := l.SignIn(context.Background(), signInRequest())
	wantRefusal(t, err, entity.ErrLaunchUnreachable, "could not reach that machine")
	if len(crud.failed) != 1 || crud.failed[0].SessionID != session9 || crud.failed[0].Status != machinectrl.SessionFailed {
		t.Errorf("failed = %+v", crud.failed)
	}
	if len(crud.signIns) != 0 {
		t.Errorf("an undelivered sign-in was counted: %+v", crud.signIns)
	}
}

func TestSignInReady(t *testing.T) {
	l, _, _ := launcher(wire.CapabilityAcpSignIn)
	if err := l.SignInReady(5); err != nil {
		t.Errorf("a connected machine that signs in was refused: %v", err)
	}
	wantRefusal(t, l.SignInReady(6), entity.ErrLaunchBusy, "that machine is not connected")

	old, _, _ := launcher()
	wantRefusal(t, old.SignInReady(5), entity.ErrLaunchBusy, "update agentrqd on this machine to sign an agent in from AgentRQ")

	old.Machines = nil
	wantRefusal(t, old.SignInReady(5), entity.ErrLaunchUnavailable, "machine connections are not available on this server")
}
