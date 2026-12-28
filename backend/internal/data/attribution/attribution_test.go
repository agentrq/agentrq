// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package attribution

import (
	"context"
	"testing"
)

func TestWorkspace(t *testing.T) {
	//nolint:staticcheck // a nil context is what Workspace guards against
	if got := Workspace(nil); got != 0 {
		t.Errorf("Workspace(nil) = %d, want 0", got)
	}
	if got := Workspace(context.Background()); got != 0 {
		t.Errorf("Workspace(empty) = %d, want 0", got)
	}
	if got := Workspace(WithWorkspace(context.Background(), 42)); got != 42 {
		t.Errorf("Workspace = %d, want 42", got)
	}
}

func TestAgentOf(t *testing.T) {
	//nolint:staticcheck // a nil context is what AgentOf guards against
	if got := AgentOf(nil); got != (Agent{}) {
		t.Errorf("AgentOf(nil) = %+v, want zero", got)
	}
	if got := AgentOf(context.Background()); got != (Agent{}) {
		t.Errorf("AgentOf(empty) = %+v, want zero", got)
	}
	want := Agent{ID: 7, ModelID: 8, EffortID: 9}
	if got := AgentOf(WithAgent(context.Background(), want)); got != want {
		t.Errorf("AgentOf = %+v, want %+v", got, want)
	}
}

// The two keys are apart: one never reads as the other.
func TestWorkspaceAndAgentAreApart(t *testing.T) {
	ctx := WithAgent(WithWorkspace(context.Background(), 42), Agent{ID: 7})
	if got := Workspace(ctx); got != 42 {
		t.Errorf("Workspace = %d, want 42", got)
	}
	if got := AgentOf(ctx); got != (Agent{ID: 7}) {
		t.Errorf("AgentOf = %+v, want {ID:7}", got)
	}
}

func TestWorkOf(t *testing.T) {
	background := context.Background()
	for name, c := range map[string]struct {
		ctx  context.Context
		want int64
	}{
		"nobody":                    {background, 0},
		"no context":                {nil, 0},
		"a person":                  {WithPerson(background, 7), 7},
		"a person's agent":          {WithWorkspace(WithAgentPerson(background, 8), 3), 8},
		"an agent of nobody known":  {WithWorkspace(WithAgentPerson(background, 0), 3), 0},
		"an answer kept for theirs": {WithAnswer(WithAgentPerson(background, 8), 7), 8},
	} {
		if got := WorkOf(c.ctx); got != c.want {
			t.Errorf("%s: work of %d, want %d", name, got, c.want)
		}
	}
	if got := Person(WithAgentPerson(background, 8)); got != 0 {
		t.Errorf("what an agent writes names person %d", got)
	}
}
