// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mustafaturan/monoflake"
)

type toldServers struct{ told []string }

func (s *toldServers) UpdateMetadata(workspaceID int64, name, description, _ string) {
	s.told = append(s.told, monoflake.ID(workspaceID).String()+" "+name+" / "+description)
}

// A workspace renamed here is renamed on its running server too.
func TestUpdateWorkspaceTellsTheRunningServer(t *testing.T) {
	name, desc := "renamed", "a new mission"
	servers := &toldServers{}
	srv := &WorkspaceServer{crud: &mockServerCrud{}, servers: servers}
	res, _, _ := srv.handleUpdateWorkspace(authedContext(), nil, UpdateWorkspaceParams{ID: base62(testWorkspace), Name: &name, Description: &desc})
	if res.IsError {
		t.Fatalf("update failed: %s", toolText(res))
	}
	if want := []string{base62(testWorkspace) + " renamed / a new mission"}; !slices.Equal(servers.told, want) {
		t.Errorf("told %q, want %q", servers.told, want)
	}

	// A refused one is not.
	servers.told = nil
	srv.crud = &updateFailingCrud{}
	if res, _, _ = srv.handleUpdateWorkspace(authedContext(), nil, UpdateWorkspaceParams{ID: base62(testWorkspace), Name: &name}); !res.IsError || len(servers.told) != 0 {
		t.Errorf("a failed update told %q", servers.told)
	}
}

// New hands the server the running workspace servers app.go passes it.
func TestNew_WiresTheServers(t *testing.T) {
	h, err := New(Params{Mux: http.NewServeMux(), Servers: &toldServers{}})
	if err != nil {
		t.Fatal(err)
	}
	if h.(*handler).coremcpServer.servers == nil {
		t.Error("servers not wired")
	}
}
