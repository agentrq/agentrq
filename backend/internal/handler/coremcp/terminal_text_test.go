// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type fakeTerminals struct {
	t    *testing.T
	text entity.TerminalText
}

func (f fakeTerminals) OfWorkspace(_ context.Context, userID, workspaceID int64) entity.TerminalText {
	if userID == 0 || workspaceID != 7 {
		f.t.Errorf("asked for user %d, workspace %d", userID, workspaceID)
	}
	return f.text
}

// The supervisor reads a waiting question and a stopped agent's last screen,
// marked as text to read, and nothing when there is none.
func TestAgentTerminalIsMarkedAsTextToRead(t *testing.T) {
	ctx := context.WithValue(t.Context(), "user_id", b62(3))
	at := time.Now()
	s := &WorkspaceServer{terminals: fakeTerminals{t, entity.TerminalText{Question: "Proceed?", Screen: "bye", ScreenAt: at}}}

	got := s.agentTerminal(ctx, getUserID(ctx), 7, true)
	if got == nil || got.Note != terminalNote || got.Question != "Proceed?" || got.LastScreen != "bye" || !got.LastScreenAt.Equal(at) {
		t.Errorf("workspace get = %+v", got)
	}
	// The machines list is of running agents: no last screen.
	if got := s.agentTerminal(ctx, getUserID(ctx), 7, false); got == nil || got.LastScreen != "" || got.Question != "Proceed?" {
		t.Errorf("machines list = %+v", got)
	}
	s.terminals = fakeTerminals{t, entity.TerminalText{Screen: "bye"}}
	if got := s.agentTerminal(ctx, getUserID(ctx), 7, false); got != nil {
		t.Errorf("nothing to show = %+v", got)
	}
	s.terminals = nil
	if got := s.agentTerminal(ctx, getUserID(ctx), 7, true); got != nil {
		t.Errorf("with nothing kept = %+v", got)
	}
}
