// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

type repo struct {
	err error
}

func (r repo) InvitedEmails(context.Context, time.Time) ([]string, error) {
	return []string{"new@example.com"}, r.err
}

func (r repo) ListWorkspaceTeamNames(context.Context, int64) ([]teamrepo.WorkspaceTeamName, error) {
	return []teamrepo.WorkspaceTeamName{{WorkspaceID: 1, TeamName: "Acme"}, {WorkspaceID: 2, TeamName: "Ops"}, {WorkspaceID: 1, TeamName: "Beta"}}, r.err
}

func (r repo) SharedPanoDocOwner(_ context.Context, userID, docID int64) (teamrepo.PanoDocOwner, error) {
	if r.err != nil {
		return teamrepo.PanoDocOwner{}, r.err
	}
	if userID != 2 || docID != 500 {
		return teamrepo.PanoDocOwner{}, addon.ErrNotFound
	}
	return teamrepo.PanoDocOwner{UserID: 1, Name: "Alice"}, nil
}

// A team workspace 8 of team 3: user 2's workspace 200, user 1's 100, and
// user 5's 500, which user 2 left out of its index; 100's read is checked.
func (r repo) ListTeamPeerWorkspaces(_ context.Context, workspaceID int64) ([]teamrepo.TeamWorkspacePeer, error) {
	if workspaceID != 200 {
		return nil, r.err
	}
	return []teamrepo.TeamWorkspacePeer{
		{TeamID: 3, TeamWorkspaceID: 8, WorkspaceID: 200, UserID: 2, OwnerName: "bob"},
		{TeamID: 3, TeamWorkspaceID: 8, WorkspaceID: 100, UserID: 1, OwnerName: "Alice"},
		{TeamID: 3, TeamWorkspaceID: 8, WorkspaceID: 500, UserID: 5, OwnerName: "Erin"},
	}, r.err
}

func (r repo) ListMemoryExclusions(context.Context, int64, int64) ([]int64, error) {
	return []int64{5}, nil
}

func (r repo) CanReadWorkspaceInTeam(_ context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return userID == 2 && teamID == 3 && workspaceID == 100, nil
}

func (r repo) ListWorkspaceTeamTexts(_ context.Context, workspaceID int64) ([]teamrepo.TeamWorkspaceTexts, error) {
	if workspaceID != 7 {
		return nil, errors.New("asked for another workspace")
	}
	return []teamrepo.TeamWorkspaceTexts{
		{TeamWorkspaceID: 5, TeamID: 3, TeamName: "core", Name: "api", Mission: "m", SelfLearningLoopNote: "n", OwnMission: true, MissionInUse: true},
		{TeamWorkspaceID: 6, TeamID: 4, TeamName: "web", Name: "site", SelfLearningLoopNoteInUse: true},
	}, r.err
}

// Each team workspace's texts in its team, as the workspace page names
// them; invitations' addresses and team names as the repository has them.
func TestParts(t *testing.T) {
	ctx := context.Background()
	p := Parts(repo{})
	texts, err := p.WorkspaceTexts(ctx, 7)
	want := []addon.WorkspaceText{
		{GroupID: 3, GroupName: "core", SourceID: 5, SourceName: "api", Mission: "m", SelfLearningLoopNote: "n", MissionInUse: true},
		{GroupID: 4, GroupName: "web", SourceID: 6, SourceName: "site", SelfLearningLoopNoteInUse: true},
	}
	if err != nil || !reflect.DeepEqual(texts, want) {
		t.Errorf("texts %+v, %v", texts, err)
	}
	if seats, err := p.ReservedSeats(ctx, time.Now()); err != nil || !reflect.DeepEqual(seats, []string{"new@example.com"}) {
		t.Errorf("seats %v, %v", seats, err)
	}
	names, err := p.ConsentLabels.Labels(ctx, 42)
	if err != nil || !reflect.DeepEqual(names, map[int64][]string{1: {"Acme", "Beta"}, 2: {"Ops"}}) || p.ConsentLabels.Unnamed != "a team" || p.ConsentLabels.Find != "team" {
		t.Errorf("labels %v, %v, %+v", names, err, p.ConsentLabels)
	}
	// A doc shared with one of the account's teams is read as its owner;
	// any other is not the add-on's to give.
	if owner, err := p.PanoAccess(ctx, 2, 500); err != nil || owner != 1 {
		t.Errorf("a shared doc: owner %d, %v", owner, err)
	}
	if _, err := p.PanoAccess(ctx, 2, 501); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a doc not shared: %v", err)
	}
	// A team workspace's memory: the members' workspaces less those left
	// out, an index of them by owner with the agent's own marked, and a
	// read of one the owner may read.
	mem := p.WorkspaceMemory
	peers, err := mem.Peers(ctx, 2, 200)
	if err != nil || !reflect.DeepEqual(peers, []addon.MemoryPeer{{WorkspaceID: 200, UserID: 2, OwnerName: "bob"}, {WorkspaceID: 100, UserID: 1, OwnerName: "Alice"}}) {
		t.Errorf("peers %+v, %v", peers, err)
	}
	if got := mem.Index(peers, 200); got != IndexHeader+"\nAlice: 0000000001c/memory.md\nbob: 0000000003E/memory.md (your actual memory that you can update)\n" {
		t.Errorf("index %q", got)
	}
	if p, err := mem.Readable(ctx, 2, 200, 100); err != nil || p.UserID != 1 {
		t.Errorf("a teammate's: %+v, %v", p, err)
	}
	for _, other := range []int64{500, 999} {
		if _, err := mem.Readable(ctx, 2, 200, other); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("workspace %d: %v", other, err)
		}
	}
	if got := mem.IndexBuilt("x/memory.md"); got != "memory.md here is the team's index, built at each load: load x/memory.md, your own, and save under that name with the version it shows" {
		t.Errorf("index refusal %q", got)
	}
	boom := errors.New("boom")
	p = Parts(repo{err: boom})
	if _, err := p.WorkspaceMemory.Peers(ctx, 2, 200); !errors.Is(err, boom) {
		t.Errorf("a failed peers read: %v", err)
	}
	if _, err := p.WorkspaceMemory.Readable(ctx, 2, 200, 100); !errors.Is(err, boom) {
		t.Errorf("a failed readable check: %v", err)
	}
	if _, err := p.PanoAccess(ctx, 2, 500); !errors.Is(err, boom) {
		t.Errorf("a failed share read: %v", err)
	}
	if _, err := p.WorkspaceTexts(ctx, 7); !errors.Is(err, boom) {
		t.Errorf("a failed texts read: %v", err)
	}
	if _, err := p.ConsentLabels.Labels(ctx, 42); !errors.Is(err, boom) {
		t.Errorf("a failed names read: %v", err)
	}
}
