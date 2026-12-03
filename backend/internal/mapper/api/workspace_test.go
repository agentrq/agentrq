// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromEntityAgentCommandsToView(t *testing.T) {
	t.Run("nil stays nil, so the field is omitted entirely", func(t *testing.T) {
		// A client reads the field's presence as "there is a menu to show", so
		// an empty object here would advertise a menu with nothing in it.
		if got := fromEntityAgentCommandsToView(nil); got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})

	t.Run("carries every field across", func(t *testing.T) {
		got := fromEntityAgentCommandsToView(&entity.AgentCommands{
			Commands: []entity.AgentCommand{
				{Name: "web", Description: "Search the web", Hint: "query"},
				{Name: "compact"},
			},
		})

		if got == nil || len(got.Commands) != 2 {
			t.Fatalf("got %+v", got)
		}
		if got.Commands[0].Name != "web" || got.Commands[0].Description != "Search the web" || got.Commands[0].Hint != "query" {
			t.Errorf("commands[0] = %+v", got.Commands[0])
		}
		if got.Commands[1].Description != "" || got.Commands[1].Hint != "" {
			t.Errorf("optional fields should stay empty: %+v", got.Commands[1])
		}
	})

	t.Run("an empty list is still a list, not nil", func(t *testing.T) {
		got := fromEntityAgentCommandsToView(&entity.AgentCommands{})
		if got == nil || got.Commands == nil || len(got.Commands) != 0 {
			t.Errorf("got %+v, want an empty slice", got)
		}
	})
}

func TestFromEntityAgentClientToView(t *testing.T) {
	t.Run("nil stays nil, so the field is omitted", func(t *testing.T) {
		if got := fromEntityAgentClientToView(nil); got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})

	t.Run("carries the agent, name and version across", func(t *testing.T) {
		got := fromEntityAgentClientToView(&entity.AgentClient{Agent: "codex-acp", Name: "acp-gateway", Version: "0.2.13"})
		if got == nil || got.Agent != "codex-acp" || got.Name != "acp-gateway" || got.Version != "0.2.13" {
			t.Errorf("got %+v", got)
		}
	})
}

func TestFromEntityAgentClientsToViews(t *testing.T) {
	if got := fromEntityAgentClientsToViews(nil); got != nil {
		t.Errorf("got %+v, want nil so the field is omitted", got)
	}
	got := fromEntityAgentClientsToViews([]entity.AgentClient{{Agent: "claude-code", Name: "claude-code"}, {
		Agent: "codex-acp", Name: "codex", Title: "Codex",
		Models:   &entity.AgentModels{CurrentModel: "gpt", Models: []entity.AgentModel{{ID: "gpt"}}},
		Effort:   &entity.AgentEffort{CurrentEffort: "high", Efforts: []entity.AgentEffortLevel{{ID: "high"}}},
		Commands: &entity.AgentCommands{Commands: []entity.AgentCommand{{Name: "review"}}},
	}})
	if len(got) != 2 || got[0].Agent != "claude-code" || got[1].Agent != "codex-acp" || got[1].Title != "Codex" {
		t.Errorf("got %+v, want both agents in order", got)
	}
	if got[0].Models != nil || got[1].Models == nil || got[1].Models.CurrentModel != "gpt" ||
		got[1].Effort == nil || got[1].Effort.CurrentEffort != "high" || got[1].Commands == nil {
		t.Errorf("got %+v, want Codex's own models, effort and commands", got)
	}
}

func TestFromEntityAgentSignInToView(t *testing.T) {
	if fromEntityAgentSignInToView(nil) != nil {
		t.Fatal("nil did not stay nil")
	}
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	got := fromEntityAgentSignInToView(&entity.AgentSignIn{RequestID: "r-1", Message: "Enter code ABCD-1234", URL: "https://auth.example/device", ExpiresAt: at})
	b, _ := json.Marshal(got)
	if want := `{"requestId":"r-1","message":"Enter code ABCD-1234","url":"https://auth.example/device","expiresAt":"2026-12-03T10:00:00Z"}`; string(b) != want {
		t.Fatalf("got %s, want %s", b, want)
	}
}

func TestFromEntityAgentEffortToView(t *testing.T) {
	if fromEntityAgentEffortToView(nil) != nil {
		t.Fatal("nil did not stay nil")
	}
	got := fromEntityAgentEffortToView(&entity.AgentEffort{
		ConfigID: "effort", CurrentEffort: "low", CanSet: true,
		Efforts: []entity.AgentEffortLevel{{ID: "low", Name: "Low", Description: "fastest"}},
	})
	if got.ConfigID != "effort" || got.CurrentEffort != "low" || !got.CanSet || len(got.Efforts) != 1 ||
		got.Efforts[0].ID != "low" || got.Efforts[0].Name != "Low" || got.Efforts[0].Description != "fastest" {
		t.Fatalf("got %+v", got)
	}
}
