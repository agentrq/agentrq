// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A fork's agent saving and deleting a memory writes one audit line each:
// the memory's workspace is the parent's, the writer the fork, and the text
// is never in it.
func TestMemoryWritesAreAudited(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Memory{}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.Workspace{
		{ID: memParent, UserID: memUser, Name: "api"},
		{ID: memFork, UserID: memUser, Name: "api fork", ForkOfID: memParent},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	fork := memoryOf(t, base.New(sqliteConn{db: db}), &countingIDs{}, memFork)

	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })

	user := monoflake.ID(memUser).String()
	ctx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: user})
	if _, err := fork.Save(ctx, "deploys.md", "the secret runbook", 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := fork.Delete(ctx, "deploys.md"); err != nil || !ok {
		t.Fatalf("Delete returned %v, %v", ok, err)
	}
	// Deleting what is not there, and a refused save, write no line.
	if ok, err := fork.Delete(ctx, "deploys.md"); err != nil || ok {
		t.Fatalf("a second Delete returned %v, %v", ok, err)
	}
	if _, err := fork.Save(ctx, "99/deploys.md", "x", 0); err == nil {
		t.Fatal("a save to another workspace's memory was not refused")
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
		t.Fatalf("%d audit lines, want a save and a delete: %v", len(lines), lines)
	}
	for i, action := range []audit.Action{audit.WorkspaceMemorySave, audit.WorkspaceMemoryDelete} {
		want := map[string]any{
			"action": string(action), "outcome": "success", "actor": audit.ActorAgent, "request_source": audit.RequestSourceMCP, "user_id": user,
			"workspace_id": monoflake.ID(memParent).String(), "by_workspace_id": monoflake.ID(memFork).String(), "memory_name": "deploys.md",
		}
		for k, v := range want {
			if lines[i][k] != v {
				t.Errorf("line %d: %s is %v, want %v", i, k, lines[i][k], v)
			}
		}
	}
	if lines[0]["version"] != float64(1) {
		t.Errorf("the save line has version %v, want 1", lines[0]["version"])
	}
	if bytes.Contains(buf.Bytes(), []byte("secret runbook")) {
		t.Error("the memory's text is in the log")
	}
}
