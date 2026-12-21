// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// failingPeers is repo with workspace 200's two peers, whose memory
// exclusions or read check fail as asked.
type failingPeers struct {
	repo
	exclusions, check error
}

func (f failingPeers) ListTeamPeerWorkspaces(context.Context, int64) ([]teamrepo.TeamWorkspacePeer, error) {
	return []teamrepo.TeamWorkspacePeer{
		{TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: 200, UserID: 2, OwnerName: "bob"},
		{TeamID: 7, TeamWorkspaceID: 8, WorkspaceID: 31, UserID: 1, OwnerName: "Alice"},
	}, nil
}

func (f failingPeers) ListMemoryExclusions(context.Context, int64, int64) ([]int64, error) {
	return nil, f.exclusions
}

func (f failingPeers) CanReadWorkspaceInTeam(context.Context, int64, int64, int64) (bool, error) {
	return false, f.check
}

// A team memory's failed exclusions read fails the index and a teammate's
// read; a failed read check fails the teammate's read.
func TestATeamMemoryReportsItsFailures(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	mem := Parts(failingPeers{exclusions: boom}).WorkspaceMemory
	if _, err := mem.Peers(ctx, 2, 200); !errors.Is(err, boom) {
		t.Errorf("the index, the exclusions: %v", err)
	}
	if _, err := mem.Readable(ctx, 2, 200, 31); !errors.Is(err, boom) {
		t.Errorf("a teammate's, the exclusions: %v", err)
	}
	mem = Parts(failingPeers{check: boom}).WorkspaceMemory
	if _, err := mem.Readable(ctx, 2, 200, 31); !errors.Is(err, boom) {
		t.Errorf("a teammate's, the check: %v", err)
	}
}

// One owner with two shared workspaces of the name is two lines, by
// workspace.
func TestATeamMemoryIndexOrdersOneOwnersWorkspaces(t *testing.T) {
	index := Parts(repo{}).WorkspaceMemory.Index
	got := index([]addon.MemoryPeer{{WorkspaceID: 41, OwnerName: "Ann"}, {WorkspaceID: 40, OwnerName: "ann"}}, 10)
	want := IndexHeader + "\nann: " + monoflake.ID(40).String() + "/memory.md\nAnn: " + monoflake.ID(41).String() + "/memory.md\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A member whose account has no name is listed as a member, and the
// agent's own is still marked.
func TestATeamMemoryIndexNamesAnUnnamedMember(t *testing.T) {
	index := Parts(repo{}).WorkspaceMemory.Index
	got := index([]addon.MemoryPeer{{WorkspaceID: 41, OwnerName: "Bob"}, {WorkspaceID: 40}}, 40)
	want := IndexHeader + "\nA member: " + monoflake.ID(40).String() + "/memory.md (your actual memory that you can update)\nBob: " + monoflake.ID(41).String() + "/memory.md\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
