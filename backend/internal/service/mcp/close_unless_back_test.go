// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import "testing"

// Only a session whose client is still on the stream that was tried is closed.
func TestCloseUnlessBack(t *testing.T) {
	s := &httpSession{done: make(chan struct{}), opened: 2}
	s.session = newServerSession(NewServer(&Implementation{Name: "test"}, nil), "id", s, nil)
	if s.session.CloseUnlessBack(1) || s.isClosed() || s.session.isClosed() {
		t.Fatal("a session whose client is back on another stream was closed")
	}
	if !s.session.CloseUnlessBack(2) || !s.isClosed() || !s.session.isClosed() {
		t.Fatal("a session whose client is gone was left open")
	}
	if !s.session.CloseUnlessBack(2) {
		t.Fatal("closing it again says it was left open")
	}
}
