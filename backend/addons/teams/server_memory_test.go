// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon/servertest"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
)

// In a workspace shared with teams, memory.md is the index of its team
// workspaces: every workspace in the team workspace of each of its shares,
// once, by owner, the agent's own marked. A member's memory reads by its
// workspace's id, only while a team lets the owner read it, and never
// writes; the agent's own memory still reads and writes, plainly or by its
// own id. A workspace in no team keeps its own memory.md.
func TestServer_ATeamWorkspacesMemoryIsAnIndexOfItsMembers(t *testing.T) {
	const (
		carol, erin                    = int64(482467435371298820), int64(482467435371298821)
		api, fork                      = int64(10), int64(20)
		aliceAPI, carolWeb, carolOld   = int64(31), int64(32), int64(33)
		daveAPI, erinAPI               = int64(34), int64(35)
		one, two                       = int64(71), int64(72)
		readOnly, notTeammate, notYet  = "a teammate's memory is read-only: save to your own memory instead", "no team this workspace is shared with has that workspace", "No memory saved under"
		marked, member, memory, notes  = "/memory.md (your actual memory that you can update)\n", "/memory.md\n", "/memory.md", "/notes.md"
		listsBob, listsAlice, listsAny = "Bob: ", "alice: ", "A member: "
	)
	s := serve(t, serving{empty: true})
	for id, name := range map[int64]string{bob: "Bob", alice: "alice", carol: "Carol", dave: "Dave", erin: "erin"} {
		s.AddUser(id, name)
	}
	s.exec("UPDATE users SET name = '' WHERE id = ?", erin)
	agents := map[int64]*servertest.Agent{}
	for _, w := range []struct {
		id, owner  int64
		name, memo string
	}{{api, bob, "api", "mine"}, {fork, bob, "api fork", ""}, {aliceAPI, alice, "API", "alice's"}, {carolWeb, carol, "web", "web's"},
		{carolOld, carol, "api old", ""}, {daveAPI, dave, "api", "dave's"}, {erinAPI, erin, " Api ", ""}} {
		s.AddWorkspace(w.id, w.owner, w.name)
		if w.id == fork {
			s.exec("UPDATE workspaces SET fork_of_id = ? WHERE id = ?", api, fork)
		}
		agents[w.id] = s.Agent(w.owner, w.id)
		if w.memo != "" {
			if text, refused := agents[w.id].Tool("memory", "save", map[string]any{"content": w.memo}); refused {
				t.Fatal(text)
			}
		}
	}
	s.exec("UPDATE workspaces SET archived_at = CURRENT_TIMESTAMP WHERE id = ?", carolOld)

	s.rows(&teammodel.Team{ID: one, Name: "one", Version: 1}, &teammodel.Team{ID: two, Name: "two", Version: 1})
	for i, m := range [][2]int64{{one, bob}, {one, alice}, {one, carol}, {two, bob}, {two, erin}} {
		s.rows(&teammodel.TeamMember{ID: int64(100 + i), TeamID: m[0], UserID: m[1]})
	}
	// Team workspaces: 1 is team one's api, 2 its web, 3 team two's api.
	for i, w := range [][2]any{{one, "api"}, {one, "web"}, {two, "api"}} {
		s.rows(&teammodel.TeamWorkspace{ID: int64(1 + i), TeamID: w[0].(int64), Name: w[1].(string), NameKey: w[1].(string), Version: 1})
	}
	for i, sh := range [][4]int64{{one, api, bob, 1}, {one, aliceAPI, alice, 1}, {one, carolWeb, carol, 2}, {one, carolOld, carol, 1}, {two, api, bob, 3}, {two, erinAPI, erin, 3}} {
		s.rows(&teammodel.WorkspaceShare{ID: int64(200 + i), TeamID: sh[0], WorkspaceID: sh[1], UserID: sh[2], TeamWorkspaceID: sh[3]})
	}

	load := func(ws int64, name string) (string, bool) {
		t.Helper()
		return agents[ws].Tool("memory", "load", map[string]any{"name": name})
	}
	wantIndex := func(when string, ws int64, lines ...string) {
		t.Helper()
		want := teamparts.IndexHeader + "\n" + strings.Join(lines, "")
		if got, refused := load(ws, "memory.md"); refused || !strings.HasPrefix(got, want) || strings.Count(got, memory) != len(lines) {
			t.Errorf("%s the index of %d reads %v\n%s\nwant\n%s", when, ws, refused, got, want)
		}
	}
	refuses := func(ws int64, action, name, content, want string) {
		t.Helper()
		p := map[string]any{"name": name}
		if content != "" {
			p["content"] = content
		}
		if got, refused := agents[ws].Tool("memory", action, p); !refused || !strings.Contains(got, want) {
			t.Errorf("%s %s answered %v %q, want a refusal of %q", action, name, refused, got, want)
		}
	}

	erins, alices, bobs := listsAny+b62(erinAPI)+member, listsAlice+b62(aliceAPI)+member, listsBob+b62(api)+marked
	wantIndex("at first", api, erins, alices, bobs)
	wantIndex("at first", fork, erins, alices, bobs)

	// The index is never saved: a plain save names the agent's own memory to
	// save instead, which saves at the version its load shows.
	refuses(fork, "save", "memory.md", "x", b62(api)+memory)
	if got, _ := load(api, b62(api)+memory); !strings.HasPrefix(got, "mine") {
		t.Errorf("the agent's own memory by its id reads %q", got)
	}
	if got, refused := agents[api].Tool("memory", "save", map[string]any{"name": b62(api) + memory, "content": "still mine", "version": 1}); refused {
		t.Errorf("saving the agent's own memory by its id: %s", got)
	}
	if got, refused := load(aliceAPI, b62(api)+memory); refused || !strings.HasPrefix(got, "still mine") {
		t.Errorf("a member's memory reads %v %q", refused, got)
	}
	if got, refused := load(api, b62(erinAPI)+memory); refused || !strings.HasPrefix(got, notYet) {
		t.Errorf("a member's memory never written reads %v %q", refused, got)
	}
	for _, other := range []int64{carolWeb, carolOld, daveAPI, 999} {
		refuses(api, "load", b62(other)+memory, "", notTeammate)
	}
	refuses(api, "save", b62(aliceAPI)+memory, "x", readOnly)
	refuses(api, "delete", b62(aliceAPI)+memory, "", readOnly)
	if got, refused := agents[fork].Tool("memory", "save", map[string]any{"name": b62(api) + notes, "content": "n"}); refused {
		t.Fatal(got)
	}
	if got, _ := load(api, "notes.md"); !strings.HasPrefix(got, "n\n") {
		t.Errorf("notes.md, saved by its id, reads plainly as %q", got)
	}
	if got, refused := agents[api].Tool("memory", "delete", map[string]any{"name": b62(api) + notes}); refused {
		t.Errorf("deleting by its own id: %s", got)
	}
	if got, _ := load(api, "notes.md"); !strings.HasPrefix(got, notYet) {
		t.Errorf("notes.md, deleted, reads %q", got)
	}

	// Bob leaves alice out: she is gone from his index, and her memory no
	// longer reads through it. Her own index, and Erin's choice about her,
	// are not Bob's: they change nothing for him.
	include := func(user, ws, about int64, on bool) {
		t.Helper()
		s.ok(user, "PUT", "/workspaces/"+b62(ws)+"/teammate-memories/"+b62(about), `{"included":`+strconv.FormatBool(on)+`}`)
	}
	include(bob, api, alice, false)
	include(erin, erinAPI, bob, false)
	wantIndex("without alice", api, erins, bobs)
	refuses(api, "load", b62(aliceAPI)+memory, "", notTeammate)
	if got, _ := load(aliceAPI, "memory.md"); !strings.Contains(got, listsBob+b62(api)+member) {
		t.Errorf("alice's own index lists no Bob:\n%s", got)
	}
	include(bob, api, alice, true)
	wantIndex("with alice back", api, erins, alices, bobs)

	// Out of team two, Bob no longer reads Erin's memory, though her share is
	// still listed there.
	s.exec("DELETE FROM addon_teams_members WHERE team_id = ? AND user_id = ?", two, bob)
	refuses(api, "load", b62(erinAPI)+memory, "", notTeammate)

	// Shared nowhere, memory.md is the workspace's own.
	if got, refused := load(daveAPI, "memory.md"); refused || !strings.HasPrefix(got, "dave's") {
		t.Errorf("a workspace in no team reads %v %q", refused, got)
	}
	if got, refused := agents[daveAPI].Tool("memory", "save", map[string]any{"content": "dave's too", "version": 1}); refused {
		t.Errorf("a plain save in no team: %s", got)
	}
}

// The workspace's tools tell its agent of the team in Teams' words: where a
// new skill goes, that a team skill is replaced on the version read, and
// whose memory the index lists.
func TestServer_TheToolsTellOfTheTeam(t *testing.T) {
	s := serve(t, serving{})
	agent := s.Agent(alice, alpha)
	for _, c := range []struct{ tool, action, says string }{
		{"skills", "save", "A new skill belongs to the account and is turned on in this workspace, except in a workspace shared into a team workspace, where it is the team's unless team is false. A team skill's file is replaced only on the version load showed."},
		{"skills", "save", "  version              integer  The version skills load showed for this file. Needed to replace a file of a skill shared with your team, so nobody's change is lost; leave it out to add a new file.\n" +
			"  team                 boolean  For a new skill only. A new skill in a workspace shared into a team workspace is the team's, for every teammate's agent to use and improve; false keeps it this account's.\n" +
			"  teamWorkspace        string   For a new skill only: the team workspace it belongs to, by name. Needed when this workspace is shared into more than one.\n"},
		{"memory", "load", "In a workspace shared with a team the index lists each member's memory as <workspaceId>/memory.md, which this reads."},
		{"memory", "save", "In a workspace shared with a team that name is refused: give your own index in full, as <workspaceId>/memory.md."},
		{"memory", "save", "In a workspace shared with a team, memory.md is the team's index and saving it is refused: load <workspaceId>/memory.md, the one the index marks as yours, and save under that full name with the version it shows."},
	} {
		if text, refused := agent.Tool(c.tool, "help", map[string]any{"topic": c.action}); refused || !strings.Contains(text, c.says) {
			t.Errorf("%s %s's help does not say %q:\n%s", c.tool, c.action, c.says, text)
		}
	}
}
