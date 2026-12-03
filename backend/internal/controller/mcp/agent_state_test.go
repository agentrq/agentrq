// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// twoAgents is a workspace running Codex and Gemini, each on its own link,
// each offering its own models and reasoning levels.
func twoAgents(t *testing.T) (*WorkspaceServer, *fakeLink, *fakeLink, chan []byte) {
	t.Helper()
	ps, events := newLinkServer(t)
	codex, gemini := attachLink(ps, "acp1:a"), attachLink(ps, "acp1:b")
	ctx := context.Background()
	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	ps.HandleAgentIdentity(ctx, "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	for id, m := range map[string]string{"acp1:a": "gpt", "acp1:b": "pro"} {
		ps.HandleAgentModels(ctx, id, agentlink.ModelsReport{SessionID: "s-" + m, ConfigID: "model", CurrentModel: m, CanSet: true,
			Models: []agentlink.Model{{ID: m, Name: m}, {ID: m + "-mini", Name: m + " mini"}}})
		ps.HandleAgentEffort(ctx, id, agentlink.EffortReport{SessionID: "s-" + m, ConfigID: "effort", CurrentEffort: "high", CanSet: true,
			Efforts: []agentlink.Effort{{ID: "high", Name: "High"}, {ID: "low", Name: "Low"}}})
	}
	ps.HandleAgentCommands(ctx, "acp1:b", agentlink.CommandsReport{Commands: []agentlink.Command{{Name: "memory"}}})
	return ps, codex, gemini, events
}

// Each agent carries what its own session offered, not the workspace's pick.
func TestAgentsCarryTheirOwnReports(t *testing.T) {
	ps, _, _, _ := twoAgents(t)
	got := ps.Agents()
	if len(got) != 2 {
		t.Fatalf("Agents() = %+v, want two", got)
	}
	if got[0].Models == nil || got[0].Models.CurrentModel != "gpt" || got[1].Models == nil || got[1].Models.CurrentModel != "pro" {
		t.Errorf("models = %+v / %+v, want each agent's own", got[0].Models, got[1].Models)
	}
	if got[0].Effort == nil || got[1].Effort == nil {
		t.Errorf("effort = %+v / %+v, want both", got[0].Effort, got[1].Effort)
	}
	if got[0].Commands != nil || got[1].Commands == nil || got[1].Commands.Commands[0].Name != "memory" {
		t.Errorf("commands = %+v / %+v, want Gemini's alone", got[0].Commands, got[1].Commands)
	}
}

// A switch that names its agent reaches that agent's link, not the first
// that offered a choice; one that names none keeps the old pick.
func TestSetAgentModelAndEffortReachTheNamedAgent(t *testing.T) {
	ps, codex, gemini, _ := twoAgents(t)
	ctx := context.Background()
	if err := ps.SetAgentModel(ctx, "gemini", "pro-mini"); err != nil {
		t.Fatal(err)
	}
	if err := ps.SetAgentEffort(ctx, "gemini", "low"); err != nil {
		t.Fatal(err)
	}
	if len(codex.models) != 0 || len(codex.efforts) != 0 {
		t.Errorf("codex was switched: %v %v", codex.models, codex.efforts)
	}
	if len(gemini.models) != 1 || gemini.models[0] != "s-pro/model/pro-mini" || len(gemini.efforts) != 1 || gemini.efforts[0] != "s-pro/effort/low" {
		t.Errorf("gemini got %v %v", gemini.models, gemini.efforts)
	}

	// A model only another agent offers is not this one's to take.
	if err := ps.SetAgentModel(ctx, "gemini", "gpt-mini"); err != ErrModelNotOffered {
		t.Errorf("err = %v, want ErrModelNotOffered", err)
	}
	// No agent of that name: nothing offers a choice.
	if err := ps.SetAgentModel(ctx, "claude-acp", "pro"); err != ErrModelSelectUnsupported {
		t.Errorf("err = %v, want ErrModelSelectUnsupported", err)
	}

	if err := ps.SetAgentModel(ctx, "", "gpt-mini"); err != nil || len(codex.models) != 1 {
		t.Errorf("err %v, codex %v: an unnamed switch goes to the first that offers", err, codex.models)
	}
}

// The list goes out when an agent arrives, names itself or leaves, and rides
// on every report event; a repeated identity says nothing new.
func TestTheAgentsListIsPublished(t *testing.T) {
	ps, events := newLinkServer(t)
	ctx := context.Background()

	attachLink(ps, "acp1:a")
	if evt := nextEventOfType(t, events, "agent.agents"); len(evt.Payload["agents"].([]any)) != 0 {
		t.Errorf("on attach: %+v, want an empty list until it names itself", evt.Payload)
	}

	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	evt := nextEventOfType(t, events, "agent.agents")
	agents := evt.Payload["agents"].([]any)
	if len(agents) != 1 || agents[0].(map[string]any)["agent"] != "codex-acp" {
		t.Errorf("on identity: %+v", evt.Payload)
	}
	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	expectNoEvent(t, events)

	ps.HandleAgentModels(ctx, "acp1:a", agentlink.ModelsReport{SessionID: "s", ConfigID: "model", CurrentModel: "gpt", CanSet: true,
		Models: []agentlink.Model{{ID: "gpt", Name: "GPT"}}})
	evt = nextEventOfType(t, events, "agent.models")
	entry := evt.Payload["agents"].([]any)[0].(map[string]any)
	if m, ok := entry["models"].(map[string]any); !ok || m["currentModel"] != "gpt" || m["canSet"] != true {
		t.Errorf("models event's agents = %+v, want codex with its models", entry)
	}

	ps.HandleAgentEffort(ctx, "acp1:a", agentlink.EffortReport{SessionID: "s", ConfigID: "effort", CurrentEffort: "high", CanSet: true,
		Efforts: []agentlink.Effort{{ID: "high", Name: "High"}}})
	ps.HandleAgentCommands(ctx, "acp1:a", agentlink.CommandsReport{Commands: []agentlink.Command{{Name: "review"}}})
	evt = nextEventOfType(t, events, "agent.commands")
	entry = evt.Payload["agents"].([]any)[0].(map[string]any)
	if entry["effort"] == nil || entry["commands"] == nil {
		t.Errorf("commands event's agents = %+v, want effort and commands too", entry)
	}

	ps.DetachAgentLink(ctx, "acp1:a")
	if evt := nextEventOfType(t, events, "agent.agents"); len(evt.Payload["agents"].([]any)) != 0 {
		t.Errorf("on leaving: %+v, want an empty list", evt.Payload)
	}
}
