// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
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
		})
	}
}

// The ended agent's connection may still be there: it is asked again until
// that is gone, and given up after a while. Any other refusal is final.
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
		})
	}
}
