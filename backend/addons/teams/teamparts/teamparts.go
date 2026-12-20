// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamparts is the parts the Teams add-on gives the server: seats
// open invitations hold, the consent page's team names, team workspace
// texts, team memory, shared Pano docs, Git Sync and workspace skills.
package teamparts

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamview"
)

// Repository is what team parts read.
type Repository interface {
	InvitedEmails(ctx context.Context, now time.Time) ([]string, error)
	ListWorkspaceTeamNames(ctx context.Context, userID int64) ([]teamrepo.WorkspaceTeamName, error)
	ListWorkspaceTeamTexts(ctx context.Context, workspaceID int64) ([]teamrepo.TeamWorkspaceTexts, error)
	SharedPanoDocOwner(ctx context.Context, userID, docID int64) (teamrepo.PanoDocOwner, error)
	teamview.Peers
	CanReadWorkspaceInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
}

// Parts are the Teams add-on's parts: open invitations hold their seats, the
// consent page names the teams each workspace is shared with, and a
// workspace's agent may read its team workspace's mission and note, and an
// account may read a Pano doc shared with a team it is in, and a team
// workspace's agents read each other's memory.
func Parts(repo Repository) addon.Parts {
	return addon.Parts{
		ReservedSeats:   repo.InvitedEmails,
		ConsentLabels:   &addon.ConsentLabels{Labels: teamNames(repo), Unnamed: "a team", Find: "team"},
		WorkspaceTexts:  teamTexts(repo),
		PanoAccess:      sharedPanoOwner(repo),
		WorkspaceMemory: teamMemory(repo),
	}
}

// The words an agent reads of its team workspace's memory.
const (
	// memoryName is a workspace's memory index, as the server names it.
	memoryName = "memory.md"
	// IndexHeader starts a team workspace's memory index.
	IndexHeader = "This is a shared team memory for this workspace, each user's agent built its own memory:"
	notTeammate = "no team this workspace is shared with has that workspace: load memory.md for the ones it has"
	readOnly    = "a teammate's memory is read-only: save to your own memory instead"
	loadName    = "In a workspace shared with a team the index lists each member's memory as <workspaceId>/memory.md, which this reads."
	saveName    = "In a workspace shared with a team that name is refused: give your own index in full, as <workspaceId>/memory.md."
	saveDetails = "In a workspace shared with a team, memory.md is the team's index and saving it is refused: load <workspaceId>/memory.md, the one the index marks as yours, and save under that full name with the version it shows."
)

// teamMemory is a team workspace's memory: each member's workspace there,
// less the teammates its owner left out, read as their owner, with an index
// of them in place of memory.md.
func teamMemory(repo Repository) *addon.WorkspaceMemory {
	return &addon.WorkspaceMemory{
		Peers: func(ctx context.Context, userID, workspaceID int64) ([]addon.MemoryPeer, error) {
			peers, err := teamview.MemoryPeers(ctx, repo, userID, workspaceID)
			if err != nil {
				return nil, err
			}
			out := make([]addon.MemoryPeer, len(peers))
			for i, p := range peers {
				out[i] = memoryPeer(p)
			}
			return out, nil
		},
		Index:    teamIndex,
		Readable: readablePeer(repo),
		NotPeer:  notTeammate,
		ReadOnly: readOnly,
		IndexBuilt: func(own string) string {
			return fmt.Sprintf("memory.md here is the team's index, built at each load: load %s, your own, and save under that name with the version it shows", own)
		},
		LoadName: loadName, SaveName: saveName, SaveDetails: saveDetails,
	}
}

func memoryPeer(p teamrepo.TeamWorkspacePeer) addon.MemoryPeer {
	return addon.MemoryPeer{WorkspaceID: p.WorkspaceID, UserID: p.UserID, OwnerName: p.OwnerName}
}

// readablePeer is the member's workspace the agent may read, by id: one of
// its workspace's memory peers, which CanReadWorkspaceInTeam allows its
// owner to read in that team; addon.ErrNotFound otherwise.
func readablePeer(repo Repository) func(context.Context, int64, int64, int64) (addon.MemoryPeer, error) {
	return func(ctx context.Context, userID, workspaceID, peerID int64) (addon.MemoryPeer, error) {
		peers, err := teamview.MemoryPeers(ctx, repo, userID, workspaceID)
		if err != nil {
			return addon.MemoryPeer{}, err
		}
		for _, p := range peers {
			if p.WorkspaceID != peerID {
				continue
			}
			ok, err := repo.CanReadWorkspaceInTeam(ctx, userID, p.TeamID, p.WorkspaceID)
			if err != nil {
				return addon.MemoryPeer{}, err
			}
			if ok {
				return memoryPeer(p), nil
			}
		}
		return addon.MemoryPeer{}, addon.ErrNotFound
	}
}

// teamIndex is the memory index of a team workspace, a line per member's
// workspace, by owner, the agent's own marked.
func teamIndex(peers []addon.MemoryPeer, own int64) string {
	peers = slices.Clone(peers)
	sort.SliceStable(peers, func(i, j int) bool {
		a, b := strings.ToLower(peers[i].OwnerName), strings.ToLower(peers[j].OwnerName)
		if a != b {
			return a < b
		}
		return peers[i].WorkspaceID < peers[j].WorkspaceID
	})
	var b strings.Builder
	b.WriteString(IndexHeader)
	for _, p := range peers {
		owner := p.OwnerName
		if owner == "" {
			owner = "A member"
		}
		fmt.Fprintf(&b, "\n%s: %s/%s", owner, monoflake.ID(p.WorkspaceID).String(), memoryName)
		if p.WorkspaceID == own {
			b.WriteString(" (your actual memory that you can update)")
		}
	}
	return b.String() + "\n"
}

// sharedPanoOwner is the owner of a Pano doc shared with a team the account
// is in; addon.ErrNotFound when it is not.
func sharedPanoOwner(repo Repository) func(context.Context, int64, int64) (int64, error) {
	return func(ctx context.Context, userID, docID int64) (int64, error) {
		o, err := repo.SharedPanoDocOwner(ctx, userID, docID)
		return o.UserID, err
	}
}

// teamNames names the teams each of an account's workspaces is shared with,
// by workspace id.
func teamNames(repo Repository) func(context.Context, int64) (map[int64][]string, error) {
	return func(ctx context.Context, userID int64) (map[int64][]string, error) {
		shares, err := repo.ListWorkspaceTeamNames(ctx, userID)
		if err != nil {
			return nil, err
		}
		names := make(map[int64][]string, len(shares))
		for _, s := range shares {
			names[s.WorkspaceID] = append(names[s.WorkspaceID], s.TeamName)
		}
		return names, nil
	}
}

// teamTexts are the missions and notes of the team workspaces a workspace is
// shared into, each in its team.
func teamTexts(repo Repository) func(context.Context, int64) ([]addon.WorkspaceText, error) {
	return func(ctx context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
		rows, err := repo.ListWorkspaceTeamTexts(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		var out []addon.WorkspaceText
		for _, t := range rows {
			out = append(out, addon.WorkspaceText{
				GroupID: t.TeamID, GroupName: t.TeamName, SourceID: t.TeamWorkspaceID, SourceName: t.Name,
				Mission: t.Mission, SelfLearningLoopNote: t.SelfLearningLoopNote,
				MissionInUse: t.MissionInUse, SelfLearningLoopNoteInUse: t.SelfLearningLoopNoteInUse,
			})
		}
		return out, nil
	}
}
