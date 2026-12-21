// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/audit"
)

// Leaving a teammate's memory out and back in writes one audit line each,
// naming the workspace, the teammate and the choice; a refused one, none.
func TestSetTeammateMemoryIsAudited(t *testing.T) {
	_, c := newFake()
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })

	user := monoflake.ID(2).String()
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: user})
	for _, included := range []bool{false, true} {
		if _, err := c.SetTeammateMemory(ctx, 2, 200, 1, included); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.SetTeammateMemory(ctx, 2, 200, 99, false); err == nil {
		t.Fatal("a stranger's memory was left out")
	}

	var lines []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("a log line is not JSON: %s", raw)
		}
		if m["audit"] == float64(1) {
			lines = append(lines, m)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d audit lines, want 2: %v", len(lines), lines)
	}
	for i, included := range []bool{false, true} {
		want := map[string]any{
			"action": string(teamentity.AuditTeammateMemoryUpdate), "outcome": "success", "actor": audit.ActorUser, "request_source": audit.RequestSourceAPI,
			"user_id": user, "team_id": monoflake.ID(10).String(), "workspace_id": monoflake.ID(200).String(), "teammate_user_id": monoflake.ID(1).String(),
			"teammate_workspace_id": monoflake.ID(100).String(), "included": included,
		}
		for k, v := range want {
			if lines[i][k] != v {
				t.Errorf("line %d: %s is %v, want %v", i, k, lines[i][k], v)
			}
		}
	}
}
