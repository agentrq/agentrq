// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import "testing"

// A running server is told what its workspace is called; none is built for one
// that has none.
func TestManagerUpdateMetadataTellsOnlyARunningServer(t *testing.T) {
	built := 0
	m := NewManager(func(int64, string) *WorkspaceServer {
		built++
		return &WorkspaceServer{name: "old"}
	})
	m.UpdateMetadata(7, "new", "desc", "icon")
	if built != 0 {
		t.Fatalf("%d servers built", built)
	}
	srv := m.Get(7, "user")
	m.UpdateMetadata(7, "new", "desc", "icon")
	if srv.name != "new" || srv.description != "desc" || srv.icon != "icon" {
		t.Errorf("server holds %q / %q / %q", srv.name, srv.description, srv.icon)
	}
}
