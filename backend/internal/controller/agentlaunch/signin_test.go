// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

// answering is a daemon socket that answers each question it is asked with
// reply, by the question's id, as a daemon would.
type answering struct {
	conn
	reg   *machinectrl.Registry
	reply func(ask wire.Control) *wire.Control
}

func (a *answering) Send(f wire.Frame) error {
	if err := a.conn.Send(f); err != nil {
		return err
	}
	ask := a.sent[len(a.sent)-1]
	if a.reply != nil && ask.Op != wire.OpStartSession {
		if r := a.reply(ask); r != nil {
			r.ID = ask.ID
			a.reg.Deliver(*r)
		}
	}
	return nil
}

// signInLauncher is a launcher with machine 5, "studio", connected and able
// to sign agents in, answering as reply does.
func signInLauncher(reply func(wire.Control) *wire.Control) (*Launcher, *fakeCrud, *answering) {
	l, crud, _ := launcher()
	crud.machine.Name = "studio"
	a := &answering{reg: l.Machines, reply: reply}
	l.Machines.Add(5, a)
	l.Machines.SetCapabilities(5, a, []string{wire.CapabilityAgentSignIn})
	return l, crud, a
}

func signInReply(list wire.AgentSignIn) func(wire.Control) *wire.Control {
	return func(wire.Control) *wire.Control {
		body, _ := json.Marshal(list)
		return &wire.Control{Op: wire.OpAgentSignIn, Body: body}
	}
}

// What the machine offers for each agent, named as a person says it.
func TestSignInWaysNameWhatThePersonSignsInWith(t *testing.T) {
	l, crud, a := signInLauncher(signInReply(wire.AgentSignIn{Agent: "antigravity-acp", Listed: true, Ways: []wire.SignInWay{
		{Method: "terminal-login", Kind: wire.SignInLink, Name: "Log in from the terminal"},
		{Method: "gemini-api-key", Kind: wire.SignInKey, Name: "Gemini API key", KeyVar: "GEMINI_API_KEY", Saved: true},
		{Method: "future", Kind: "passkey"},
	}}))
	got, err := l.SignInWays(context.Background(), SignInWaysRequest{UserID: "user-1", MachineID: machine5, Agent: "antigravity-acp"})
	if err != nil {
		t.Fatal(err)
	}
	want := &entity.AgentSignIn{Agent: "antigravity-acp", Ways: []entity.AgentSignInWay{
		{ID: "terminal-login", Kind: entity.AgentSignInLink, Name: "Google account"},
		{ID: "gemini-api-key", Kind: entity.AgentSignInKey, Name: "API key", KeyLabel: "Gemini API key", KeyLink: "https://aistudio.google.com/apikey", Saved: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ways = %+v, want %+v", got, want)
	}
	if len(crud.machineAsks) != 1 || crud.machineAsks[0].UserID != "user-1" {
		t.Errorf("machine asked as %+v", crud.machineAsks)
	}
	var asked wire.ListAgentSignIn
	if len(a.sent) != 1 || a.sent[0].Op != wire.OpListAgentSignIn || json.Unmarshal(a.sent[0].Body, &asked) != nil || asked.Agent != "antigravity-acp" {
		t.Errorf("asked %+v", a.sent)
	}
	// An agent this server does not know is named by what it is.
	ways := signInWays("other", []wire.SignInWay{{Method: "login", Kind: wire.SignInLink}, {Method: "k", Kind: wire.SignInKey, Name: "Other key", KeyVar: "OTHER_KEY"}})
	if ways[0].Name != "Account" || ways[1].KeyLabel != "Other key" || ways[1].KeyLink != "" {
		t.Errorf("unknown agent's ways = %+v", ways)
	}
}

// Every reason a machine cannot be asked is one sentence naming it.
func TestSignInRefusalsSayWhatToDo(t *testing.T) {
	ask := SignInWaysRequest{UserID: "user-1", MachineID: machine5, Agent: "antigravity-acp"}
	ctx := context.Background()

	l, crud, _ := signInLauncher(nil)
	crud.machine.Enabled = false
	_, err := l.SignInWays(ctx, ask)
	wantRefusal(t, err, entity.ErrLaunchBusy, "studio is disabled. Enable it from its page, then sign in.")

	l, _, _ = signInLauncher(nil)
	l.Machines.Drop(5)
	_, err = l.SignInWays(ctx, ask)
	wantRefusal(t, err, entity.ErrLaunchBusy, "studio is offline. Start agentrqd there, then sign in.")

	l, crud, _ = launcher()
	crud.machine.Name = "studio"
	_, err = l.SignInWays(ctx, ask)
	wantRefusal(t, err, entity.ErrLaunchBusy, "Signing in from AgentRQ needs a newer agentrqd on studio. Update it from the machine's page.")

	l.Machines = nil
	_, err = l.SignInWays(ctx, ask)
	wantRefusal(t, err, entity.ErrLaunchUnavailable, "machine connections are not available on this server")

	_, err = l.SignInWays(ctx, SignInWaysRequest{UserID: "user-1", MachineID: machine5})
	wantRefusal(t, err, entity.ErrLaunchInvalid, "name a machine and an agent to sign in")

	l, crud, _ = signInLauncher(nil)
	crud.machineErr = entity.ErrNotFound
	if _, err := l.SignInWays(ctx, ask); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("another account's machine = %v", err)
	}
}

// What the machine said, or that it said nothing readable.
func TestSignInAnswersSayWhatTheMachineSaid(t *testing.T) {
	ask := SignInWaysRequest{UserID: "user-1", MachineID: machine5, Agent: "antigravity-acp"}
	ctx := context.Background()
	for name, tc := range map[string]struct {
		reply   *wire.Control
		kind    error
		message string
	}{
		"refused":      {&wire.Control{Op: wire.OpError, Body: json.RawMessage(`{"error":"not a key this agent reads: that is not a key"}`)}, entity.ErrLaunchInvalid, "studio refused: not a key this agent reads: that is not a key"},
		"refused bare": {&wire.Control{Op: wire.OpError}, entity.ErrLaunchInvalid, "studio refused: machine: unreadable sign-in reply"},
		"another op":   {&wire.Control{Op: wire.OpAcpModels, Body: json.RawMessage(`{}`)}, entity.ErrLaunchUnreachable, "studio's answer could not be read. Try again in a moment."},
		"unlisted":     {&wire.Control{Op: wire.OpAgentSignIn, Body: json.RawMessage(`{"agent":"antigravity-acp"}`)}, entity.ErrLaunchUnreachable, "studio could not say how the agent signs in. Try again in a moment."},
	} {
		t.Run(name, func(t *testing.T) {
			reply := tc.reply
			l, _, _ := signInLauncher(func(wire.Control) *wire.Control { c := *reply; return &c })
			_, err := l.SignInWays(ctx, ask)
			wantRefusal(t, err, tc.kind, tc.message)
		})
	}
	t.Run("no answer", func(t *testing.T) {
		l, _, a := signInLauncher(nil)
		a.sendErr = errors.New("socket closed")
		_, err := l.SignInWays(ctx, ask)
		wantRefusal(t, err, entity.ErrLaunchUnreachable, "studio did not answer. Try again in a moment.")
	})
}

// A key passes through to the machine for the way named, and the answer is
// the ways as they now stand.
func TestSaveAgentKeyPassesTheKeyThrough(t *testing.T) {
	l, _, a := signInLauncher(signInReply(wire.AgentSignIn{Agent: "codex-acp", Listed: true, Ways: []wire.SignInWay{
		{Method: "api-key", Kind: wire.SignInKey, Name: "API Key", KeyVar: "CODEX_API_KEY", Saved: true},
	}}))
	got, err := l.SaveAgentKey(context.Background(), SaveAgentKeyRequest{UserID: "user-1", MachineID: machine5, Agent: "codex-acp", Way: "api-key", Key: "sk-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Ways) != 1 || !got.Ways[0].Saved || got.Ways[0].KeyLabel != "OpenAI API key" {
		t.Errorf("ways = %+v", got)
	}
	var sent wire.SaveAgentKey
	if len(a.sent) != 1 || a.sent[0].Op != wire.OpSaveAgentKey || json.Unmarshal(a.sent[0].Body, &sent) != nil ||
		sent != (wire.SaveAgentKey{Agent: "codex-acp", Method: "api-key", Key: "sk-1"}) {
		t.Errorf("sent %+v", a.sent)
	}

	_, err = l.SaveAgentKey(context.Background(), SaveAgentKeyRequest{UserID: "user-1", MachineID: machine5, Agent: "codex-acp", Key: "sk-1"})
	wantRefusal(t, err, entity.ErrLaunchInvalid, "name the agent and the way it signs in")
	l.Machines = nil
	_, err = l.SaveAgentKey(context.Background(), SaveAgentKeyRequest{UserID: "user-1", MachineID: machine5, Agent: "codex-acp", Way: "api-key"})
	wantRefusal(t, err, entity.ErrLaunchUnavailable, "machine connections are not available on this server")

	l, _, _ = signInLauncher(func(wire.Control) *wire.Control {
		return &wire.Control{Op: wire.OpError, Body: json.RawMessage(`{"error":"no"}`)}
	})
	_, err = l.SaveAgentKey(context.Background(), SaveAgentKeyRequest{UserID: "user-1", MachineID: machine5, Agent: "codex-acp", Way: "api-key", Key: "a b"})
	wantRefusal(t, err, entity.ErrLaunchInvalid, "studio refused: no")
}

// A login starts in the workspace's folder as the acp-login kind, with no
// token, even beside a running agent and at the license's limit.
func TestSignInStartsTheAgentsOwnLogin(t *testing.T) {
	l, crud, a := signInLauncher(nil)
	l.Agents = fakeAgents{connected: true}
	crud.liveAgents = 99
	got, err := l.SignIn(context.Background(), SignInRequest{
		UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "antigravity-acp", Way: "terminal-login", AllowUnverified: true, Cols: 200, Rows: 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Session.ID != session9 || len(crud.created) != 1 || crud.created[0].Kind != model.SessionKindACPLogin || crud.created[0].Agent != "" {
		t.Errorf("session = %+v, created %+v", got, crud.created)
	}
	start := a.start(t)
	want := wire.StartSession{SessionID: 9, Kind: model.SessionKindACPLogin, Dir: "/srv/app", Agent: "antigravity-acp", AuthMethod: "terminal-login", AllowUnverified: true, Cols: 200, Rows: 40}
	if !reflect.DeepEqual(start, want) {
		t.Errorf("start = %+v, want %+v", start, want)
	}
	if len(crud.counted) != 0 {
		t.Errorf("a sign-in was counted as a launch: %+v", crud.counted)
	}
	// The same rule as a launch: the caller's own workspace, on the caller's
	// own machine.
	wantWorkspace := []entity.GetWorkspaceRequest{{ID: crud.workspaceAsks[0].ID, UserID: "user-1"}}
	if crud.workspaceAsks[0].ID == 0 || !reflect.DeepEqual(crud.workspaceAsks, wantWorkspace) {
		t.Errorf("workspace asked as %+v", crud.workspaceAsks)
	}
	if want := []entity.GetMachineRequest{{UserID: "user-1", MachineID: machine5}}; !reflect.DeepEqual(crud.machineAsks, want) {
		t.Errorf("machine asked as %+v, want %+v", crud.machineAsks, want)
	}
}

func TestSignInRefusesBeforeAnythingIsLeftBehind(t *testing.T) {
	ctx := context.Background()
	rq := SignInRequest{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "antigravity-acp", Way: "terminal-login"}

	l, crud, _ := signInLauncher(nil)
	bad := rq
	bad.Way = ""
	_, err := l.SignIn(ctx, bad)
	wantRefusal(t, err, entity.ErrLaunchInvalid, "name a workspace, the agent and the way it signs in")

	crud.workspaceErr = entity.ErrNotFound
	if _, err := l.SignIn(ctx, rq); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("another account's workspace = %v", err)
	}
	if len(crud.machineAsks) != 0 {
		t.Errorf("the machine was asked for after the workspace was refused: %+v", crud.machineAsks)
	}
	crud.workspaceErr = nil
	crud.workspace.WorkingDirectory = ""
	_, err = l.SignIn(ctx, rq)
	wantRefusal(t, err, entity.ErrLaunchNoFolder, "set this workspace's working directory before launching an agent")

	crud.workspace.WorkingDirectory = "/srv/app"
	crud.machine.Enabled = false
	_, err = l.SignIn(ctx, rq)
	wantRefusal(t, err, entity.ErrLaunchBusy, "studio is disabled. Enable it from its page, then sign in.")

	crud.machine.Enabled = true
	crud.createErr = errDatabaseDown
	if _, err := l.SignIn(ctx, rq); !errors.Is(err, errDatabaseDown) {
		t.Errorf("no session row = %v", err)
	}
	if len(crud.created) != 0 {
		t.Errorf("a refused sign-in left %+v", crud.created)
	}

	// A start that cannot be sent marks its row failed.
	l, crud, a := signInLauncher(nil)
	a.sendErr = errors.New("socket closed")
	_, err = l.SignIn(ctx, rq)
	wantRefusal(t, err, entity.ErrLaunchUnreachable, "could not reach that machine")
	if len(crud.failed) != 1 || crud.failed[0].Status != machinectrl.SessionFailed {
		t.Errorf("failed = %+v", crud.failed)
	}
}

// A fork's login runs in its parent's folder, which is there already.
func TestSignInFromAForkRunsInItsParentsFolder(t *testing.T) {
	l, crud, a := signInLauncher(nil)
	crud.workspace.ForkOfID = 2
	crud.parent = entity.Workspace{ID: 2, Name: "app", WorkingDirectory: "/srv/parent"}
	if _, err := l.SignIn(context.Background(), SignInRequest{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "a", Way: "w"}); err != nil {
		t.Fatal(err)
	}
	if s := a.start(t); s.Dir != "/srv/parent" || s.Fork != nil {
		t.Errorf("start = %+v", s)
	}

	l, crud, a = signInLauncher(nil)
	crud.workspace.ForkOfID, crud.parentErr = 2, errDatabaseDown
	if _, err := l.SignIn(context.Background(), SignInRequest{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "a", Way: "w"}); !errors.Is(err, errDatabaseDown) {
		t.Errorf("with a parent that cannot be read: %v, want %v", err, errDatabaseDown)
	}
	if len(a.sent) != 0 {
		t.Errorf("sent %+v", a.sent)
	}
}

func TestALoginIsNeverLaunchedAsAnAgent(t *testing.T) {
	l, crud, _ := launcher()
	_, err := l.Launch(context.Background(), request(model.SessionKindACPLogin))
	wantRefusal(t, err, entity.ErrLaunchInvalid, "sign an agent in from its sign-in, not as a launch")
	if len(crud.created) != 0 {
		t.Errorf("created %+v", crud.created)
	}
}
