// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"strings"
	"testing"
)

// task adds a task of the owner's to a workspace, by its API, and answers its
// id; more are fields of it, as JSON.
func (s *served) task(ws int64, title, more string) string {
	s.t.Helper()
	id, _ := at(s.ok(owners[ws], "POST", "/workspaces/"+b62(ws)+"/tasks", `{"task":{"title":`+quoted(title)+`,"createdBy":"human","assignee":"human"`+more+`}}`), "task", "id").(string)
	if id == "" {
		s.t.Fatalf("task %s has no id", title)
	}
	return id
}

// fileLinks is the link of each file of a task, its own then its messages'.
func fileLinks(task any) []string {
	out := each(task, "url", "attachments")
	messages, _ := at(task, "messages").([]any)
	for _, m := range messages {
		out = append(out, each(m, "url", "attachments")...)
	}
	return out
}

// A shared task's change reaches its owner's pages as the server's own
// event, with the task's own file links, and every member's as the team's,
// built from the same task, its file links the team's. A change of a task
// the team does not read reaches its owner alone.
func TestServer_ASharedTasksChangesReachTheTeamsPages(t *testing.T) {
	s := serve(t, serving{})
	alices, bobs, davesPage := s.open(alice), s.open(bob), s.open(dave)
	id := s.task(alpha, "ship it", `,"attachments":[{"filename":"a.txt","mimeType":"text/plain","data":"YQ=="}]`)
	alices.wait("task.created@", "team.task.created@core")
	bobs.wait("team.task.created@core")
	if text, refused := s.Agent(alice, alpha).Tool("task", "reply", map[string]any{"taskId": id, "text": "see",
		"attachments": []map[string]any{{"filename": "b.txt", "mimeType": "text/plain", "data": "Yg=="}}}); refused {
		t.Fatalf("the agent's reply: %s", text)
	}
	alices.wait("task.updated@", "reply.received@", "team.reply.received@core")
	bobs.wait("team.reply.received@core")

	path := "/workspaces/" + b62(alpha) + "/tasks/" + id
	s.ok(alice, "PATCH", path+"/title", `{"title":{"value":"shipped"}}`)
	// Her own come twice, as the route answers her and as the change's.
	hers := alices.wait("task.updated@", "task.updated@", "team.task.updated@core")
	teams := bobs.wait("team.task.updated@core")
	for _, e := range append(hers, teams...) {
		links := fileLinks(e.Payload)
		for _, l := range links {
			if team := strings.HasPrefix(l, "/api/v1"+teamPath("/tasks/"+id+"/attachments/")); team != (e.TeamID != "") {
				t.Errorf("%s of the team %q links to %s", e.Type, e.TeamID, l)
			}
		}
		if e.TeamID != "" && len(links) != 2 {
			t.Errorf("%s links to %v, want both files", e.Type, links)
		}
		if at(e.Payload, "id") != id || at(e.Payload, "title") != "shipped" {
			t.Errorf("%s carries %v", e.Type, e.Payload)
		}
	}
	if p := teams[0].Payload; at(p, "sharedName") != "alpha" || at(p, "owner", "name") != "Alice" {
		t.Errorf("Bob's event carries %v", p)
	}

	// gamma is shared with nobody, and a task moved there is Alice's alone.
	secret := s.task(gamma, "secret", "")
	s.ok(alice, "PATCH", path+"/workspace", `{"workspace":{"value":"`+b62(gamma)+`"}}`)
	s.ok(alice, "PATCH", "/workspaces/"+b62(gamma)+"/tasks/"+id+"/title", `{"title":{"value":"hidden"}}`)
	s.ok(alice, "DELETE", "/workspaces/"+b62(gamma)+"/tasks/"+secret, "")

	// A task is read as its change is sent, so it goes only once Bob is told
	// of it.
	last := s.task(alpha, "the last", "")
	told := bobs.wait("team.task.created@core")
	s.ok(alice, "DELETE", "/workspaces/"+b62(alpha)+"/tasks/"+last, "")
	for _, e := range append(told, bobs.wait("team.task.deleted@core")...) {
		if at(e.Payload, "id") != last {
			t.Errorf("Bob is told of %v", e)
		}
	}

	// Dave, in another team, was told of none of it.
	s.task(daves, "his own", "")
	davesPage.wait("task.created@")
}
