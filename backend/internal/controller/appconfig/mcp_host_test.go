// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The MCP servers' host is the env var's at every start, never stored: a
// server that first ran without it, or with another, takes the env's, and
// the admin sees it beside the block but can't save it.
func TestTheMCPHostIsShownAndNeverStored(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	first := newTestController(t, db, testBase(t, baseYAML+"\nmcp:\n  openaiAppsChallenge: c\n  host: old.example.com\n"), nil).(*controller)
	// A row written before the host was env-only, carrying one.
	row := first.row("mcp", map[string]any{"openaiAppsChallenge": "c", "host": "old.example.com"})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	c := newTestController(t, db, testBase(t, baseYAML+"\nmcp:\n  openaiAppsChallenge: c\n  host: AgentRQ.example.com\n"), nil)
	svc, err := c.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mcp struct {
		Host string `yaml:"host"`
	}
	if err := svc.Populate("mcp", &mcp); err != nil || mcp.Host != "AgentRQ.example.com" {
		t.Fatalf("mcp.host = %q, %v: want the env's", mcp.Host, err)
	}
	blocks, err := c.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		if b.Key == "mcp" && (b.Env["host"] != "agentrq.example.com" || len(b.Env) != 1) {
			t.Errorf("mcp env = %v", b.Env)
		}
	}
	saved, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "mcp", Value: json.RawMessage(`{"openaiAppsChallenge":"d","host":"agents.example.com"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"openaiAppsChallenge":"d"}`; string(saved.Value) != want || saved.Env["host"] != "agentrq.example.com" || plainRows(t, db)["mcp"] != want {
		t.Fatalf("saved = %s, env %v", saved.Value, saved.Env)
	}
}
