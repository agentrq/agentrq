// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
)

// runningHere is workspace 1's agent, which a fork is to run too.
var runningHere = entity.SessionView{ID: session9, WorkspaceID: workspace1, MachineID: machine5, Kind: "claude-code", Cols: 120, Rows: 40}

// The check passes though the workspace has the agent running, which its fork
// does not, and makes and sends nothing.
func TestCheckInFork_StartsNothing(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityFork)
	l.Agents = fakeAgents{connected: true, as: []string{"claude-code"}}
	crud.active = &runningHere
	// Nor does it wait for, or hold up, a launch there.
	if key := (launchKey{workspaceID: 1, agent: "claude-code"}); !entity.SeveralAgents {
		l.claim(launchKey{workspaceID: 1})
	} else {
		l.claim(key)
	}
	if err := l.CheckInFork(context.Background(), "user-1", workspace1, runningHere); err != nil {
		t.Fatal(err)
	}
	if len(crud.created) != 0 || len(c.sent) != 0 || len(crud.counted) != 0 {
		t.Errorf("created %v, sent %v, counted %v", crud.created, c.sent, crud.counted)
	}
}

func TestCheckInFork_Refuses(t *testing.T) {
	// A machine whose agentrqd runs no forks.
	l, _, _ := launcher()
	wantRefusal(t, l.CheckInFork(context.Background(), "user-1", workspace1, runningHere), entity.ErrLaunchBusy,
		"update agentrqd on this machine to run a fork (it needs "+wire.MinForkVersion+" or newer)")

	l, crud, _ := launcher(wire.CapabilityFork)
	crud.workspace.WorkingDirectory = ""
	wantRefusal(t, l.CheckInFork(context.Background(), "user-1", workspace1, runningHere), entity.ErrLaunchNoFolder,
		"set api's working directory before launching an agent in its fork")

	crud.workspace = entity.Workspace{ID: 1, ForkOfID: 7}
	if err := l.CheckInFork(context.Background(), "user-1", workspace1, runningHere); !errors.Is(err, entity.ErrForkOfFork) {
		t.Errorf("err = %v, want a fork refused", err)
	}
}

// The fork's agent is the session's, on its machine, in a folder made from the
// parent's.
func TestLaunchInFork(t *testing.T) {
	l, crud, c := launcher(wire.CapabilityFork)
	fork := monoflake.ID(2).String()
	crud.workspace = entity.Workspace{ID: 2, Name: "fix-it", ForkOfID: 1}
	crud.parent = entity.Workspace{ID: 1, Name: "api", WorkingDirectory: "/srv/app"}
	if _, err := l.LaunchInFork(context.Background(), "user-1", fork, runningHere); err != nil {
		t.Fatal(err)
	}
	if s := c.start(t); s.Kind != "claude-code" || s.Cols != 120 || s.Fork == nil || s.Fork.ID != fork || s.Fork.From != "/srv/app" {
		t.Errorf("start = %+v", s)
	}
	if len(crud.created) != 1 || crud.created[0].WorkspaceID != fork || crud.created[0].MachineID != machine5 {
		t.Errorf("created %+v", crud.created)
	}
}
