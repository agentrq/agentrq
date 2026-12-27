// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
)

// A client whose network went away without a word has its old push stream
// still open on the server. It gets the stream back, but only signed in to the
// workspace the session is of: another workspace's token, or none, naming the
// same session leaves the stream where it is.
func TestSession_StreamIsTakenOverOnlyInItsOwnWorkspace(t *testing.T) {
	const otherWorkspace int64 = 778
	p := startProcess(t, streamTokens)
	t.Cleanup(func() { p.manager.Remove(otherWorkspace) })
	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	session := initialize(t, p, token)
	dead := p.open(t, token, session)

	other := mintWorkspaceToken(t, monoflake.ID(otherWorkspace).String(), "access")
	if resp := p.get(t, other, session); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("another workspace's token got %d for the session, want 404", resp.StatusCode)
	}
	if resp := p.get(t, "", session); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token got %d for the session, want 401", resp.StatusCode)
	}
	push := func(text string) {
		p.manager.Get(streamWorkspace, streamUser).SendChannelNotification(context.Background(), 1, text)
	}
	push("still on the first")
	if line := next(t, dead); !strings.Contains(line, "still on the first") {
		t.Fatalf("the first stream carried %q", line)
	}

	back := p.open(t, token, session) // its old stream answers no ping
	push("back on the second")
	for line := next(t, back); !strings.Contains(line, "back on the second"); line = next(t, back) {
		if !strings.Contains(line, `"method":"ping"`) {
			t.Fatalf("the second stream carried %q", line)
		}
	}
}

func next(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case line := <-lines:
		return line
	case <-time.After(5 * time.Second):
		t.Fatal("the stream carried nothing")
		return ""
	}
}
