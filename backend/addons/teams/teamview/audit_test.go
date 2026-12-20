// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A clone is audited with the teammate's task it copies and the task it
// made, as the member who cloned it; a refused one is not.
func TestACloneIsAudited(t *testing.T) {
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	lines := func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil && m["audit"] == float64(1) {
				out = append(out, m)
			}
		}
		buf.Reset()
		return out
	}
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: monoflake.ID(2).String()})

	f, c := newFake()
	if _, err := c.CloneTask(ctx, entity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err != nil {
		t.Fatal(err)
	}
	got := lines()
	want := map[string]any{"action": "task.clone", "actor": "user", "request_source": "api", "user_id": monoflake.ID(2).String(),
		"team_id": monoflake.ID(10).String(), "source_workspace_id": monoflake.ID(f.task.WorkspaceID).String(),
		"source_task_id": monoflake.ID(1000).String(), "workspace_id": monoflake.ID(201).String(), "task_id": monoflake.ID(9).String()}
	if len(got) != 1 {
		t.Fatalf("%d audit lines, want 1: %v", len(got), got)
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %v, want %v", k, got[0][k], v)
		}
	}

	f.fail = "CreateTask"
	if _, err := c.CloneTask(ctx, entity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err == nil {
		t.Fatal("a failed clone succeeded")
	}
	if got := lines(); len(got) != 0 {
		t.Errorf("a failed clone was audited: %v", got)
	}
}
