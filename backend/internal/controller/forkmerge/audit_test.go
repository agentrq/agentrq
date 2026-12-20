// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package forkmerge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/daemon/wire"
)

// auditLines sends zlog to a buffer and reads back its audit lines.
func auditLines(t *testing.T) func() []map[string]any {
	t.Helper()
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	var buf bytes.Buffer
	zlog.Logger = zerolog.New(&buf)
	return func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		return out
	}
}

func checkLine(t *testing.T, l map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if l[k] != v {
			t.Errorf("%s = %v, want %v in %v", k, l[k], v, l)
		}
	}
}

// A merge's stop of the fork's agent is a terminal stop, saying the merge
// caused it, by whoever asked for the merge.
func TestMerge_TheStopIsAudited(t *testing.T) {
	lines := auditLines(t)
	c := &fakeCrud{session: forkSession(), status: machinectrl.SessionRunning, machineOK: true}
	reg := machinectrl.NewRegistry("pod-a")
	reg.Add(machineID, &killingDaemon{crud: c, report: machinectrl.SessionKilled})
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceCoreMCP, UserID: userID})

	if _, err := merger(c, reg, &servers{}, time.Second).Merge(ctx, request()); err != nil {
		t.Fatal(err)
	}
	got := lines()
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	checkLine(t, got[0], map[string]any{"action": "machine.terminal_stop", "actor": "agent", "request_source": "coremcp", "user_id": userID,
		"cause": "fork_merge", "session_id": monoflake.ID(sessionID).String(), "machine_id": monoflake.ID(machineID).String(),
		"workspace_id": monoflake.ID(forkID).String()})
}

// The fork's folder removed from a machine is audited per machine, and names
// the fork's owner when ctx names nobody; a folder that could not be sent
// for writes nothing.
func TestMerge_TheFolderRemovalIsAudited(t *testing.T) {
	for _, fail := range []bool{false, true} {
		lines := auditLines(t)
		c := withFolders(&fakeCrud{})
		d := &killingDaemon{crud: c, fail: fail}
		reg := machinectrl.NewRegistry("pod-a")
		reg.Add(machineID, d)
		reg.SetCapabilities(machineID, d, []string{wire.CapabilityForkCleanup})

		if _, err := merger(c, reg, &servers{}, time.Second).Merge(context.Background(), deleteRequest()); err != nil {
			t.Fatal(err)
		}
		got := lines()
		if fail {
			if len(got) != 0 {
				t.Errorf("lines %v", got)
			}
			continue
		}
		if len(got) != 1 {
			t.Fatalf("lines %v", got)
		}
		checkLine(t, got[0], map[string]any{"action": "machine.fork_folder_delete", "actor": "system", "user_id": userID,
			"machine_id": monoflake.ID(machineID).String(), "workspace_id": monoflake.ID(forkID).String()})
	}
}
