// Copyright 2027 Contextual, Inc. https://agentrq.com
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

func TestClientOf(t *testing.T) {
	own := WithClientOf(context.Background(), 7)
	if ClientOf(nil) != 0 || ClientOf(context.Background()) != 0 || ClientOf(own) != 7 {
		t.Error("the client's person is not the one attached")
	}
	if got := WorkOf(own); got != 0 {
		t.Errorf("work of %d before the task is asked for", got)
	}
}

func TestAt(t *testing.T) {
	background := context.Background()
	at := At{WorkspaceID: 3, TaskID: 4, AgentID: 5}
	for name, c := range map[string]struct {
		ctx  context.Context
		want At
	}{
		"no context":        {nil, At{}},
		"no agent":          {background, At{}},
		"a workspace alone": {WithWorkspace(background, 3), At{WorkspaceID: 3}},
		"an agent's task":   {WithAt(WithWorkspace(background, 9), at), at},
	} {
		if got := AtOf(c.ctx); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	if ctx := WithAt(background, at); Workspace(ctx) != 0 || AgentOf(ctx) != (Agent{}) {
		t.Error("where an agent is names who writes")
	}
}
