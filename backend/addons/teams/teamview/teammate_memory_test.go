// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamview

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/mustafaturan/monoflake"
)

// unreadable is the [team, workspace] pairs CanReadWorkspaceInTeam refuses.
var unreadable = map[*fake]map[[2]int64]bool{}

// memoryReads is the owner reads the fake was asked for, as "user/workspace/name".
var memoryReads = map[*fake][]string{}

func (f *fake) CanReadWorkspaceInTeam(_ context.Context, userID, teamID, workspaceID int64) (bool, error) {
	if err := f.err("CanReadWorkspaceInTeam"); err != nil {
		return false, err
	}
	return userID == 2 && !unreadable[f][[2]int64{teamID, workspaceID}], nil
}

func (r hostReads) Memories(_ context.Context, workspaceID int64) (json.RawMessage, error) {
	memoryReads[r.f] = append(memoryReads[r.f], read(workspaceID))
	if err := r.f.err("Memories"); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"memories":[{"id":"` + monoflake.ID(7).String() + `","name":"memory.md","sizeBytes":5}]}`), nil
}

func (r hostReads) Memory(_ context.Context, workspaceID int64, name string) (json.RawMessage, error) {
	memoryReads[r.f] = append(memoryReads[r.f], read(workspaceID, name))
	if err := r.f.err("Memory"); err != nil {
		return nil, err
	}
	if r.f.garbled == "Memory" {
		return json.RawMessage(`{"memory":`), nil
	}
	return json.RawMessage(`{"memory":{"id":"` + monoflake.ID(7).String() + `","name":"` + name + `","content":"notes"}}`), nil
}

// read is a read of a workspace's memories, or of one of them.
func read(workspaceID int64, name ...string) string {
	s := monoflake.ID(workspaceID).String()
	for _, n := range name {
		s += "/" + n
	}
	return s
}

// A teammate's memories are read from the teammate's own workspace, as its
// owner reads them, and a read of one is counted.
func TestReadTeammateMemory(t *testing.T) {
	f, c := newFake()
	ctx := context.Background()
	list, err := c.ListTeammateMemoryNames(ctx, 2, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(list), `"name":"memory.md"`) {
		t.Fatalf("list = %s, want alice's memory.md", list)
	}
	got, err := c.GetTeammateMemory(ctx, 2, 200, 100, "memory.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"content":"notes"`) {
		t.Fatalf("memory = %s, want alice's notes", got)
	}
	want := []string{read(100), read(100, "memory.md")}
	if !reflect.DeepEqual(memoryReads[f], want) {
		t.Fatalf("owner reads %v, want %v", memoryReads[f], want)
	}
	if len(f.counted) != 1 {
		t.Fatalf("published %v, want one view", f.counted)
	}
	ev := f.counted[0]
	if ev.Action != teamentity.CountTeammateMemoryView || ev.UserID != 2 || ev.WorkspaceID != 200 {
		t.Fatalf("event = %+v, want a teammate memory view by 2 in 200", ev)
	}
}

// Leaving a teammate out of the agent's index does not hide their memory
// from the person.
func TestReadExcludedTeammateMemory(t *testing.T) {
	_, c := newFake()
	ctx := context.Background()
	if _, err := c.SetTeammateMemory(ctx, 2, 200, 3, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetTeammateMemory(ctx, 2, 200, 300, "memory.md"); err != nil {
		t.Fatalf("read carol's memory after leaving her out: %v", err)
	}
}

// A teammate's workspace the team does not let the caller read is not found.
func TestReadTeammateMemoryChecksTheTeam(t *testing.T) {
	f, c := newFake()
	unreadable[f] = map[[2]int64]bool{{10, 100}: true}
	if _, err := c.GetTeammateMemory(context.Background(), 2, 200, 100, "memory.md"); !errors.Is(err, addon.ErrNotFound) {
		t.Fatalf("alice's 100, unreadable in team 10: %v, want not found", err)
	}
}

// Only a teammate's workspace in this team workspace is read: not the
// caller's own, not another team workspace's, not someone else's from
// a workspace that is not the caller's.
func TestReadTeammateMemoryOnlyOfTeammates(t *testing.T) {
	f, c := newFake()
	ctx := context.Background()
	for _, tc := range []struct {
		name                string
		user, workspace, of int64
	}{
		{"own workspace", 2, 200, 200},
		{"another team workspace", 2, 200, 400},
		{"not in the team", 2, 200, 999},
		{"someone else's workspace", 3, 200, 100},
	} {
		if _, err := c.ListTeammateMemoryNames(ctx, tc.user, tc.workspace, tc.of); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("list, %s: %v, want not found", tc.name, err)
		}
		if _, err := c.GetTeammateMemory(ctx, tc.user, tc.workspace, tc.of, "memory.md"); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("get, %s: %v, want not found", tc.name, err)
		}
	}
	if len(memoryReads[f]) != 0 || len(f.counted) != 0 {
		t.Fatalf("read %v and published %v for no teammate", memoryReads[f], f.counted)
	}
}

// Every failure is passed on, as it is, and nothing is counted.
func TestReadTeammateMemoryFailures(t *testing.T) {
	ctx := context.Background()
	for _, fail := range []string{"OwnWorkspace", "ListTeamPeerWorkspaces", "CanReadWorkspaceInTeam", "Memories", "Memory"} {
		f, c := newFake()
		f.fail = fail
		_, errList := c.ListTeammateMemoryNames(ctx, 2, 200, 100)
		_, errGet := c.GetTeammateMemory(ctx, 2, 200, 100, "memory.md")
		if fail != "Memory" && !errors.Is(errList, errBoom) {
			t.Errorf("list, %s: %v, want %v", fail, errList, errBoom)
		}
		if fail != "Memories" && !errors.Is(errGet, errBoom) {
			t.Errorf("get, %s: %v, want %v", fail, errGet, errBoom)
		}
		if errGet != nil && len(f.counted) != 0 {
			t.Errorf("%s: published %v after a failure", fail, f.counted)
		}
	}
}
