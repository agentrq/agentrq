// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"context"
	"testing"
)

func TestSelectable(t *testing.T) {
	if (ModelsSnapshot{CanSet: true}).Selectable() || (EffortSnapshot{CanSet: true}).Selectable() {
		t.Error("Selectable() = true with no config option, want false")
	}
	if (ModelsSnapshot{ConfigID: "model"}).Selectable() || (EffortSnapshot{ConfigID: "effort"}).Selectable() {
		t.Error("Selectable() = true when the agent never said it can set one, want false")
	}
	if !(ModelsSnapshot{ConfigID: "model", CanSet: true}).Selectable() || !(EffortSnapshot{ConfigID: "effort", CanSet: true}).Selectable() {
		t.Error("Selectable() = false for a willing agent with a config option, want true")
	}
}

func TestCurrentModelName(t *testing.T) {
	models := []Model{{ID: "a", Name: " Alpha "}, {ID: "b", Name: " "}}
	for _, tc := range []struct{ current, want string }{{"", ""}, {"a", "Alpha"}, {"b", "b"}, {"gone", "gone"}} {
		if got := (ModelsSnapshot{CurrentModel: tc.current, Models: models}).CurrentModelName(); got != tc.want {
			t.Errorf("CurrentModelName() for %q = %q, want %q", tc.current, got, tc.want)
		}
	}
}

func TestCurrentModelID(t *testing.T) {
	flagged := []Model{{ID: "a"}, {ID: "b", Current: true}}
	for _, tc := range []struct {
		name string
		p    ModelsReport
		want string
	}{
		{"the top-level field wins", ModelsReport{CurrentModel: "a", Models: flagged}, "a"},
		{"else the flagged entry", ModelsReport{Models: flagged}, "b"},
		{"else nothing", ModelsReport{Models: []Model{{ID: "a"}}}, ""},
	} {
		if got := tc.p.CurrentModelID(); got != tc.want {
			t.Errorf("%s: CurrentModelID() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTelemetryReport(t *testing.T) {
	p := TelemetryReport{Data: map[string]any{"removed": true}}
	if !p.Removed() {
		t.Error("Removed() = false, want true")
	}
	var empty TelemetryReport
	if empty.Removed() {
		t.Error("Removed() = true with no data, want false")
	}
}

func TestCurrentEffortName(t *testing.T) {
	efforts := []Effort{{ID: "high", Name: " High "}, {ID: "low", Name: " "}}
	for _, tc := range []struct{ current, want string }{{"", ""}, {"high", "High"}, {"low", "low"}, {"gone", "gone"}} {
		if got := (EffortSnapshot{CurrentEffort: tc.current, Efforts: efforts}).CurrentEffortName(); got != tc.want {
			t.Errorf("CurrentEffortName() for %q = %q, want %q", tc.current, got, tc.want)
		}
	}
}

func TestSameCall(t *testing.T) {
	p := PermissionRequest{RequestID: "r", ToolName: "Bash", Description: "run", InputPreview: "ls"}
	for name, change := range map[string]func(*PermissionRequest){
		"tool":        func(q *PermissionRequest) { q.ToolName = "Read" },
		"description": func(q *PermissionRequest) { q.Description = "list" },
		"input":       func(q *PermissionRequest) { q.InputPreview = "ls -a" },
	} {
		q := p
		q.ToolCallRowID = 7 // says nothing about the call
		if !p.SameCall(q) {
			t.Error("the same call is taken for another")
		}
		if change(&q); p.SameCall(q) {
			t.Errorf("another %s is taken for the same call", name)
		}
	}
}

func TestHandOverOf(t *testing.T) {
	if status, brief := HandOverOf(context.Background()); status != "" || brief != "" {
		t.Errorf("unmarked: %q %q", status, brief)
	}
	if status, brief := HandOverOf(WithHandOver(context.Background(), "notstarted", "do it")); status != "notstarted" || brief != "do it" {
		t.Errorf("marked: %q %q", status, brief)
	}
}
