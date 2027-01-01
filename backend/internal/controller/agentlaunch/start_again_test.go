// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"

	"github.com/agentrq/agentrq/backend/audit"
)

// agentsGone is a workspace whose ended agent stays connected for a few asks.
type agentsGone struct{ after *int }

func (a agentsGone) IsAgentConnected(int64) bool {
	*a.after--
	return *a.after >= 0
}
func (a agentsGone) IsAgentConnectedAs(int64, string) bool { return a.IsAgentConnected(0) }

// It is launched with all it was launched with, and its session keeps that
// and the key its new token is signed with.
func TestStartAgain_LaunchesWhatEnded(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(...string) (*Launcher, *fakeCrud, *conn)
		s    entity.SessionView
		want wire.StartSession
	}{
		{"claude", launcher, entity.SessionView{Kind: "claude-code", Agent: "claude-code", Model: "opus", Effort: "high", Autocompact: "600k", Cols: 120, Rows: 40},
			wire.StartSession{Kind: "claude-code", Model: "opus", Effort: "high", Autocompact: "600k", Cols: 120, Rows: 40}},
		{"gateway", gatewayLauncher, entity.SessionView{Kind: "acp-gateway", Agent: "codex-acp", Model: "m", Mode: "plan", AllowUnverified: true, Cols: 80, Rows: 24},
			wire.StartSession{Kind: "acp-gateway", Agent: "codex-acp", Model: "m", Mode: "plan", AllowUnverified: true, ACPVersion: "1", Cols: 80, Rows: 24}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, c := tc.make(wire.CapabilityClaudeOptions, wire.CapabilityAutocompact, wire.CapabilityACPVersion)
			l.TokenKey = "key-2"
			audits := auditCapture(t)
			// One made with this secret, and so ended by the account's number.
			if tc.name == "gateway" {
				tc.s.TokenKey = "key-2"
			}
			tc.s.WorkspaceID, tc.s.MachineID = workspace1, machine5
			if err := l.StartAgain(t.Context(), request("").UserID, tc.s); err != nil {
				t.Fatal(err)
			}
			got := c.start(t)
			if got.MCPURL == "" {
				t.Error("it was given no address with a token")
			}
			got = wire.StartSession{Kind: got.Kind, Agent: got.Agent, Model: got.Model, Effort: got.Effort, Autocompact: got.Autocompact,
				Mode: got.Mode, AllowUnverified: got.AllowUnverified, ACPVersion: got.ACPVersion, Cols: got.Cols, Rows: got.Rows}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("sent %+v, want %+v", got, tc.want)
			}
			if k := crud.created[0]; k.TokenKey != "key-2" || k.Autocompact != tc.s.Autocompact || k.Mode != tc.s.Mode || k.AllowUnverified != tc.s.AllowUnverified {
				t.Errorf("its session keeps %+v", k)
			}
			if !crud.created[0].Restart || len(crud.counted) != 0 {
				t.Errorf("counted as a person's launch: %+v, %+v", crud.created[0], crud.counted)
			}
			cause := map[string]string{"claude": "secret_replaced", "gateway": "member_removed"}[tc.name]
			audits.only(t, audit.MachineTerminalStart, map[string]any{"cause": cause})
		})
	}
}

// The ended agent's connection may still be there: it is asked again until
// that is gone, keeping the claim, and given up after a while.
func TestStartAgain_WaitsForTheEndedAgent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		asks     int
		err      error
		wait     time.Duration
		want     error
		launched int
		active   bool
	}{
		{"gone after two asks", 2, nil, time.Minute, nil, 1, false},
		{"never gone", 1 << 30, nil, 20 * time.Millisecond, entity.ErrLaunchBusy, 0, false},
		{"started by somebody meanwhile", 0, nil, 20 * time.Millisecond, nil, 0, true},
		{"no such workspace", 0, entity.ErrNotFound, time.Minute, entity.ErrNotFound, 0, false},
		{"the database is away", 0, errors.New("no database"), time.Minute, entity.ErrStartLater, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, _ := launcher()
			l.Agents, l.AgainWait, l.AgainPoll = agentsGone{&tc.asks}, tc.wait, time.Millisecond
			crud.workspaceErr = tc.err
			if tc.active {
				crud.active = &entity.SessionView{ID: session9, Kind: "claude-code", Status: "running"}
			}
			err := l.StartAgain(context.Background(), request("").UserID, entity.SessionView{WorkspaceID: workspace1, MachineID: machine5, Kind: "claude-code"})
			if !errors.Is(err, tc.want) || len(crud.created) != tc.launched {
				t.Errorf("%v, %d launched", err, len(crud.created))
			}
			if len(slices.Compact(crud.claims)) != 1 || len(crud.released) != 0 {
				t.Errorf("claimed by %v, released %v: one holder, kept while it tries", crud.claims, crud.released)
			}
			if tc.launched == 1 && !slices.Equal(crud.forgotten, []string{workspace1 + "/claude-code"}) {
				t.Errorf("forgot %v", crud.forgotten)
			}
		})
	}
}

// Nothing is launched, and the session kept, for one another caller has or
// somebody stopped, and for a machine whose socket is not here.
func TestStartAgain_LeavesForLater(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   func(*Launcher, *fakeCrud)
		released int
	}{
		{"another has it", func(_ *Launcher, c *fakeCrud) { c.notHeld = true }, 0},
		{"the claim cannot be made", func(_ *Launcher, c *fakeCrud) { c.claimErr = errors.New("no database") }, 0},
		{"the machine has gone", func(l *Launcher, _ *fakeCrud) { l.Machines = machinectrl.NewRegistry("pod-a") }, 1},
		{"no machine connections", func(l *Launcher, _ *fakeCrud) { l.Machines = nil }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, crud, _ := launcher()
			tc.change(l, crud)
			err := l.StartAgain(t.Context(), request("").UserID, entity.SessionView{WorkspaceID: workspace1, MachineID: machine5, Kind: "claude-code"})
			if !errors.Is(err, entity.ErrStartLater) || len(crud.created) != 0 || len(crud.released) != tc.released {
				t.Errorf("%v, %d launched, released %d", err, len(crud.created), len(crud.released))
			}
		})
	}
}

// A person may stop the agent while it is being started: asked once more when
// the session's row is there, and nothing is sent.
func TestStartAgain_AStopBeforeTheStartIsSent(t *testing.T) {
	l, crud, c := launcher()
	crud.stoppedAt = 2
	err := l.StartAgain(t.Context(), request("").UserID, entity.SessionView{WorkspaceID: workspace1, MachineID: machine5, Kind: "claude-code"})
	if err != entity.ErrStartLater || len(crud.created) != 1 || len(c.sent) != 0 || len(crud.forgotten) != 0 {
		t.Errorf("%v: created %d, sent %d, forgot %v", err, len(crud.created), len(c.sent), crud.forgotten)
	}
	if len(crud.failed) != 1 || crud.failed[0].Status != machinectrl.SessionFailed {
		t.Errorf("the new row is left as %+v", crud.failed)
	}
}

// A database that cannot say whether it is still to start is not a stop: the
// reason is kept, and nothing is sent.
func TestStartAgain_TheLastCheckFails(t *testing.T) {
	l, crud, c := launcher()
	crud.failsAt = 2
	err := l.StartAgain(t.Context(), request("").UserID, entity.SessionView{WorkspaceID: workspace1, MachineID: machine5, Kind: "claude-code"})
	if !errors.Is(err, entity.ErrStartLater) || err == entity.ErrStartLater || len(c.sent) != 0 {
		t.Errorf("%v, sent %d", err, len(c.sent))
	}
	if len(crud.failed) != 1 || !strings.Contains(crud.failed[0].Error, "no database") {
		t.Errorf("the new row is left as %+v", crud.failed)
	}
}
