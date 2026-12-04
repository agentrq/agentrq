// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/mustafaturan/monoflake"
)

// severalAgents lets a workspace run several agents for one test.
func severalAgents(t *testing.T) { agentGate(t, true) }

// oneAgent holds a workspace to one agent in all for one test, the gate as
// it was before tasks went each to their own agent.
func oneAgent(t *testing.T) { agentGate(t, false) }

func agentGate(t *testing.T, several bool) {
	t.Helper()
	was := entity.SeveralAgents
	entity.SeveralAgents = several
	t.Cleanup(func() { entity.SeveralAgents = was })
}

func codexSession(id int64) entity.SessionView {
	return entity.SessionView{ID: monoflake.ID(id).String(), MachineID: machine5, WorkspaceID: workspace1,
		Kind: "acp-gateway", Agent: "codex-acp", Status: "running"}
}

// The session row records which agent it runs: Claude Code by its kind, a
// gateway by the agent it was asked for.
func TestLaunch_TheSessionNamesItsAgent(t *testing.T) {
	for _, tc := range []struct {
		kind, agent, want string
	}{
		{"claude-code", "", "claude-code"},
		{"acp-gateway", "codex-acp", "codex-acp"},
	} {
		l, crud, _ := gatewayLauncher()
		rq := request(tc.kind)
		rq.Agent = tc.agent
		if _, err := l.Launch(context.Background(), rq); err != nil {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		if len(crud.created) != 1 || crud.created[0].Agent != tc.want {
			t.Errorf("%s: created %+v, want agent %q", tc.kind, crud.created, tc.want)
		}
	}
}

// With the gate off, which agent is asked for does not matter: one agent of
// any kind fills the workspace.
func TestLaunch_OneAgentPerWorkspaceWhileTheGateIsOff(t *testing.T) {
	oneAgent(t)
	l, crud, _ := launcher()
	l.Agents = fakeAgents{as: []string{"codex-acp"}}
	_, err := l.Launch(context.Background(), request("claude-code"))
	wantRefusal(t, err, entity.ErrLaunchBusy, "this workspace already has an agent connected")

	l.Agents = fakeAgents{}
	s := codexSession(3)
	crud.active = &s
	_, err = l.Launch(context.Background(), request("claude-code"))
	wantRefusal(t, err, entity.ErrLaunchBusy, "this workspace already has an agent running on a machine")
	if last := crud.asked[len(crud.asked)-1]; last.Agent != "" {
		t.Errorf("asked about %q, want any agent", last.Agent)
	}
}

// With several agents allowed, a launch is checked against its own agent
// only: another agent connected, running or starting does not stop it, the
// same one does.
func TestLaunch_SeveralAgentsAreGatedOneAgentAtATime(t *testing.T) {
	severalAgents(t)

	t.Run("beside another agent", func(t *testing.T) {
		l, crud, _ := launcher()
		l.Agents = fakeAgents{as: []string{"codex-acp"}}
		s := codexSession(3)
		crud.active = &s
		if !l.claim(launchKey{workspaceID: 1, agent: "codex-acp"}) {
			t.Fatal("could not claim codex-acp")
		}
		if _, err := l.Launch(context.Background(), request("claude-code")); err != nil {
			t.Fatalf("Claude Code beside Codex: %v", err)
		}
		if last := crud.asked[len(crud.asked)-1]; last.Agent != "claude-code" {
			t.Errorf("asked about %q, want claude-code", last.Agent)
		}
	})

	for _, tc := range []struct {
		name    string
		arrange func(*Launcher, *fakeCrud)
		message string
	}{
		{"the same agent starting", func(l *Launcher, _ *fakeCrud) { l.claim(launchKey{workspaceID: 1, agent: "codex-acp"}) },
			"this workspace already has codex-acp starting"},
		{"the same agent connected", func(l *Launcher, _ *fakeCrud) { l.Agents = fakeAgents{as: []string{"codex-acp"}} },
			"this workspace already has codex-acp connected"},
		{"the same agent running", func(_ *Launcher, f *fakeCrud) { s := codexSession(3); f.active = &s },
			"this workspace already has codex-acp running on a machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, _ := gatewayLauncher()
			tc.arrange(l, crud)
			rq := request("acp-gateway")
			rq.Agent = "codex-acp"
			_, err := l.Launch(context.Background(), rq)
			wantRefusal(t, err, entity.ErrLaunchBusy, tc.message)
			if len(crud.created) != 0 {
				t.Errorf("a refused launch made a session: %+v", crud.created)
			}
		})
	}
}

// A stop that names no agent stops every agent the workspace runs, and
// answers the newest.
func TestStop_StopsEveryAgent(t *testing.T) {
	l, crud, c := launcher()
	claude := *runningClaude()
	crud.active = &claude
	crud.others = []entity.SessionView{codexSession(3)}

	got, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != claude.ID {
		t.Errorf("answered %+v, want the newest", got)
	}
	if ids := killedIDs(t, c); len(ids) != 2 || ids[0] != 77 || ids[1] != 3 {
		t.Errorf("killed %v, want sessions 77 and 3", ids)
	}
	if len(crud.killed) != 2 {
		t.Errorf("counted %+v, want both stops", crud.killed)
	}
}

// A stop that names an agent leaves the others running.
func TestStop_StopsOnlyTheNamedAgent(t *testing.T) {
	l, crud, c := launcher()
	claude := *runningClaude()
	crud.active = &claude
	crud.others = []entity.SessionView{codexSession(3)}

	got, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1, Agent: "codex-acp"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != "codex-acp" {
		t.Errorf("answered %+v, want codex-acp's session", got)
	}
	if ids := killedIDs(t, c); len(ids) != 1 || ids[0] != 3 {
		t.Errorf("killed %v, want only session 3", ids)
	}
}

func killedIDs(t *testing.T, c *conn) []int64 {
	t.Helper()
	var ids []int64
	for _, ctl := range c.sent {
		var k wire.KillSession
		if ctl.Op != wire.OpKillSession || json.Unmarshal(ctl.Body, &k) != nil {
			t.Fatalf("sent %+v", ctl)
		}
		ids = append(ids, int64(k.SessionID))
	}
	return ids
}

// /model goes to Claude Code's terminal even when a newer agent runs beside
// it.
func TestSetClaudeOption_FindsClaudeCodeBesideAnotherAgent(t *testing.T) {
	l, crud, c := launcher()
	codex := codexSession(3)
	crud.active = &codex
	crud.others = []entity.SessionView{*runningClaude()}

	if _, err := l.SetClaudeOption(context.Background(), ClaudeOptionRequest{UserID: "user-1", WorkspaceID: workspace1, Model: "sonnet"}); err != nil {
		t.Fatal(err)
	}
	if len(c.frames) != 1 || c.frames[0].SessionID != 77 {
		t.Errorf("frames = %+v, want the switch typed into session 77", c.frames)
	}
	if crud.asked[0].Agent != entity.ClaudeCodeKind {
		t.Errorf("asked about %q, want Claude Code's session", crud.asked[0].Agent)
	}
}

// A machine that cannot be reached does not keep the agents on the others
// running: each is stopped, and the refusal is still the answer.
func TestStop_StopsTheRestPastAnOfflineMachine(t *testing.T) {
	l, crud, c := launcher()
	crud.active = &entity.SessionView{ID: session9, MachineID: monoflake.ID(6).String(), Status: "running"}
	crud.others = []entity.SessionView{codexSession(3)}

	_, err := l.Stop(context.Background(), StopRequest{UserID: "user-1", WorkspaceID: workspace1})
	wantRefusal(t, err, entity.ErrLaunchBusy, "that machine is not connected")
	if ids := killedIDs(t, c); len(ids) != 1 || ids[0] != 3 {
		t.Errorf("killed %v, want session 3, on the machine still connected", ids)
	}
	if len(crud.killed) != 1 {
		t.Errorf("counted %+v, want the one stop that went out", crud.killed)
	}
}
