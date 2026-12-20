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

// Copying a teammate's task is work, made or refused: not audited.
func TestACloneIsNotAudited(t *testing.T) {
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
	// A copy of a teammate's task is work: not audited.
	if got := lines(); len(got) != 0 {
		t.Errorf("a clone was audited: %v", got)
	}

	f.fail = "CreateTask"
	if _, err := c.CloneTask(ctx, entity.CloneTeamTaskRequest{UserID: 2, TeamID: 10, TaskID: 1000, WorkspaceID: 201}); err == nil {
		t.Fatal("a failed clone succeeded")
	}
	if got := lines(); len(got) != 0 {
		t.Errorf("a failed clone was audited: %v", got)
	}
}
