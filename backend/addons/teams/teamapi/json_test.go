// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// sameJSON fails unless got and want decode to the same value.
func sameJSON(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %s is not JSON: %v", what, got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want %s is not JSON: %v", what, want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s renders\n %s\nwant\n %s", what, got, want)
	}
}

// object is raw, an object's JSON, as its fields.
func object(t *testing.T, raw string) map[string]json.RawMessage {
	t.Helper()
	var v map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// w is a team workspace with every field set.
var w = teamentity.TeamWorkspace{ID: 4, Name: "api fork", ForkOfID: 2, TeamWorkspaceID: 9, SharedName: "API", OwnerID: 3, OwnerName: "Bob", OwnerPicture: "b.png", Tasks: true}

const (
	ownerJSON     = `{"userId":"00000000003","name":"Bob","picture":"b.png"}`
	workspaceJSON = `{"id":"00000000004","name":"api fork","sharedName":"API","owner":` + ownerJSON +
		`,"forkOfId":"00000000002","teamWorkspaceId":"00000000009","tasks":true}`
	taskBase = "/api/v1/teams/0000000000A/tasks/T/attachments/"
)

// A team's task is the server's, field for field, with its owner, its shared
// name and every file linked through the team; the server's is unchanged.
func TestTeamTaskLinksEveryFileThroughTheTeam(t *testing.T) {
	raw := `{"id":"T","title":"<ship>","sortOrder":1.5,"metadata":{"big":12345678901234567,"z":[1,null]},"later":{"field":true},
		"attachments":[{"id":"a","filename":"a.png","url":"/storage/a"},{"id":"b","filename":"b.png"}],
		"messages":[{"id":"m","text":"see","attachments":[{"id":"c","url":"/storage/c"}]},{"id":"n","attachments":[]},{"id":"o","attachments":null}]}`
	in := object(t, raw)
	before, _ := json.Marshal(in)
	got, err := FromTaskViewToTeamTaskView(in, w, 10)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	sameJSON(t, "the task", b, `{"id":"T","title":"<ship>","sortOrder":1.5,"metadata":{"big":12345678901234567,"z":[1,null]},"later":{"field":true},
		"attachments":[{"id":"a","filename":"a.png","url":"`+taskBase+`a"},{"id":"b","filename":"b.png","url":"`+taskBase+`b"}],
		"messages":[{"id":"m","text":"see","attachments":[{"id":"c","url":"`+taskBase+`c"}]},{"id":"n"},{"id":"o"}],
		"owner":`+ownerJSON+`,"sharedName":"API"}`)
	if after, _ := json.Marshal(in); string(after) != string(before) {
		t.Errorf("the server's task was changed to %s", after)
	}
	// The number past float64's precision is the server's, digit for digit.
	if m := object(t, string(got["metadata"])); string(m["big"]) != "12345678901234567" {
		t.Errorf("metadata is %s", got["metadata"])
	}
}

// A null in a task's list of files is a file with no id, linked as one, as
// the server reads it.
func TestTeamTaskNullFileIsOneWithNoID(t *testing.T) {
	got, err := FromTaskViewToTeamTaskView(object(t, `{"id":"T","attachments":[null,{"id":"a"}]}`), w, 10)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	sameJSON(t, "the task", b, `{"id":"T","attachments":[{"url":"`+taskBase+`"},{"id":"a","url":"`+taskBase+`a"}],"owner":`+ownerJSON+`,"sharedName":"API"}`)
}

// A task with no files, or with empty or null lists of them, has none, as
// the server renders it.
func TestTeamTaskWithoutFilesHasNone(t *testing.T) {
	for _, raw := range []string{`{"id":"T"}`, `{"id":"T","attachments":[],"messages":[]}`, `{"id":"T","attachments":null,"messages":null}`} {
		got, err := FromTaskViewToTeamTaskView(object(t, raw), teamentity.TeamWorkspace{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got)
		sameJSON(t, raw, b, `{"id":"T","owner":{"userId":"00000000000","name":"","picture":""},"sharedName":""}`)
	}
}

// A task whose files cannot be read is refused, and a list sends it without
// its files, never with their public links. An id that is not a string is
// none, as the server reads it.
func TestTeamTaskWithUnreadableFilesHasNone(t *testing.T) {
	for _, raw := range []string{`{"id":"T","attachments":{"id":"a"}}`, `{"id":"T","messages":[{"attachments":"a"}]}`, `{"id":"T","messages":{}}`} {
		if _, err := FromTaskViewToTeamTaskView(object(t, raw), w, 10); err == nil {
			t.Errorf("%s was read", raw)
		}
	}
	got := FromTeamTaskEntitiesToHTTPResponse([]teamentity.TeamTask{
		{Task: json.RawMessage(`{"id":"T","title":"x","attachments":{"url":"/storage/a"},"messages":[{"id":"m"}]}`), Workspace: w},
	}, 10)
	sameJSON(t, "the list", got, `{"tasks":[{"id":"T","title":"x","owner":`+ownerJSON+`,"sharedName":"API"}]}`)
	sameJSON(t, "no tasks", FromTeamTaskEntitiesToHTTPResponse(nil, 10), `{"tasks":[]}`)
	got = FromTeamTaskEntitiesToHTTPResponse([]teamentity.TeamTask{{Task: json.RawMessage(`{"id":7,"attachments":[{"id":7,"url":"/storage/a"}]}`)}}, 10)
	sameJSON(t, "a task with numbers for ids", got, `{"tasks":[{"id":7,"attachments":[{"id":7,"url":"/api/v1/teams/0000000000A/tasks//attachments/"}],`+
		`"owner":{"userId":"00000000000","name":"","picture":""},"sharedName":""}]}`)
}

// A teammate's task page is the owner's, field for field, with the team's
// links, the workspace, its owner and the plan; null where the server's is.
func TestTeamTaskPageIsTheOwnersWithItsWorkspace(t *testing.T) {
	detail := `{"task":{"id":"T","attachments":[{"id":"a","url":"/storage/a"}]},"timing":{"workedSeconds":3},"agentDraft":{"turn":1,"text":"d"},"later":1}`
	plan := `{"id":"T","content":"# Plan","version":2}`
	for what, c := range map[string]struct {
		detail, plan, want string
	}{
		"a plan": {detail, `{"plan":` + plan + `}`, `{"task":{"id":"T","attachments":[{"id":"a","url":"` + taskBase + `a"}]},"timing":{"workedSeconds":3},` +
			`"agentDraft":{"turn":1,"text":"d"},"later":1,"stateTransitions":null,"workspace":` + workspaceJSON + `,"owner":` + ownerJSON + `,"plan":` + plan + `}`},
		"no plan": {`{"task":{"id":"T"},"stateTransitions":[]}`, "",
			`{"task":{"id":"T"},"stateTransitions":[],"workspace":` + workspaceJSON + `,"owner":` + ownerJSON + `,"plan":null}`},
		"a null plan": {`{"task":{"id":"T"},"stateTransitions":[{"toState":"ongoing"}]}`, `{"plan":null}`,
			`{"task":{"id":"T"},"stateTransitions":[{"toState":"ongoing"}],"workspace":` + workspaceJSON + `,"owner":` + ownerJSON + `,"plan":null}`},
		"no page": {`null`, "",
			`{"stateTransitions":null,"workspace":` + workspaceJSON + `,"owner":` + ownerJSON + `,"plan":null}`},
		"unreadable files": {`{"task":{"id":"T","attachments":"/storage/a","messages":[]},"stateTransitions":null}`, `{}`,
			`{"task":{"id":"T"},"stateTransitions":null,"workspace":` + workspaceJSON + `,"owner":` + ownerJSON + `,"plan":null}`},
	} {
		d := teamentity.TeamTaskDetail{Detail: json.RawMessage(c.detail), Workspace: w}
		if c.plan != "" {
			d.Plan = json.RawMessage(c.plan)
		}
		sameJSON(t, what, FromTeamTaskDetailEntityToHTTPResponse(d, 10), c.want)
	}
}

// A shared doc is the owner's, field for field, without its comments, linked
// tasks or writers, each file linked through the team and naming no
// workspace; an owner's empty name and picture are left out.
func TestTeamPanoDocIsTheOwnersAsTheTeamReadsIt(t *testing.T) {
	const fileBase = "/api/v1/teams/0000000000A/pano/D/files/"
	doc := `{"doc":{"id":"D","title":"<plan>","markdown":"x","createdByWorkspaceId":"w1","updatedByWorkspaceId":"w2","later":[1],
		"files":[{"id":"f","filename":"a.png","url":"/storage/a","workspaceId":"w1"},{"id":"g","filename":"b.png"}],
		"attachments":[{"id":"h","url":"/storage/h","workspaceId":"w2"}],
		"comments":[{"id":"c","body":"private"}],"tasks":[{"taskId":"t"}]}}`
	sameJSON(t, "the doc", FromTeamPanoDocBodyToHTTPResponse(teamentity.TeamPanoDocBody{Doc: json.RawMessage(doc), TeamID: 10, OwnerID: 1, OwnerName: "Alice", OwnerPicture: "a.png"}),
		`{"doc":{"id":"D","title":"<plan>","markdown":"x","later":[1],
		"files":[{"id":"f","filename":"a.png","url":"`+fileBase+`f"},{"id":"g","filename":"b.png","url":"`+fileBase+`g"}],
		"attachments":[{"id":"h","url":"`+fileBase+`h"}],
		"ownerId":"00000000001","ownerName":"Alice","ownerPicture":"a.png"}}`)
	sameJSON(t, "a doc without files", FromTeamPanoDocBodyToHTTPResponse(teamentity.TeamPanoDocBody{
		Doc: json.RawMessage(`{"doc":{"id":"D","files":[],"attachments":null,"ownerName":"Eve"}}`), TeamID: 10, OwnerID: 2}),
		`{"doc":{"id":"D","ownerId":"00000000002"}}`)
	sameJSON(t, "a doc whose files cannot be read", FromTeamPanoDocBodyToHTTPResponse(teamentity.TeamPanoDocBody{
		Doc: json.RawMessage(`{"doc":{"id":"D","title":"t","files":{"url":"/storage/a"},"attachments":[{"id":3,"url":"/storage/b"}]}}`), TeamID: 10, OwnerID: 2}),
		`{"doc":{"id":"D","title":"t","attachments":[{"id":3,"url":"`+fileBase+`"}],"ownerId":"00000000002"}}`)
	sameJSON(t, "a body that is no doc", FromTeamPanoDocBodyToHTTPResponse(teamentity.TeamPanoDocBody{Doc: json.RawMessage(`[]`), TeamID: 10, OwnerID: 2}),
		`{"doc":{"ownerId":"00000000002"}}`)
}

// A doc's color past the ones named is yellow, as the server reads it.
func TestTeamPanoDocColorPastTheNamedIsYellow(t *testing.T) {
	for c, want := range map[uint8]string{0: "yellow", 6: "amber", 7: "yellow", 255: "yellow"} {
		if got := panoColor(c); got != want {
			t.Errorf("color %d is %q, want %q", c, got, want)
		}
	}
}

// A skill renders as the server's skill routes render one: its ids, and the
// workspaces it is on, as base62, and its files without their versions.
func TestSkillRendersAsTheServersSkillRoutesDo(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	got, err := json.Marshal(fromSkillEntity(teamentity.Skill{
		ID: 10, CreatedAt: at, UpdatedAt: at, Name: "deploy", Description: "Ship it.", SourceType: "github",
		SourceRepo: "o/r", SourceRef: "main", SourceCommit: "abc", SourcePath: "skills/deploy", LocallyModified: true,
		FileCount: 1, TotalBytes: 5, Enabled: true, WorkspaceIDs: []int64{3, 4}, WorkspaceEnabled: true,
		Files: []teamentity.SkillFile{{Path: "SKILL.md", SizeBytes: 5, UpdatedAt: at, Version: 2}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, "the skill", got, `{"id":"0000000000A","createdAt":"2026-12-01T09:00:00Z","updatedAt":"2026-12-01T09:00:00Z",
		"name":"deploy","description":"Ship it.","sourceType":"github","sourceRepo":"o/r","sourceRef":"main","sourceCommit":"abc",
		"sourcePath":"skills/deploy","locallyModified":true,"fileCount":1,"totalBytes":5,"enabled":true,
		"workspaceIds":["00000000003","00000000004"],"workspaceEnabled":true,
		"files":[{"path":"SKILL.md","sizeBytes":5,"updatedAt":"2026-12-01T09:00:00Z"}]}`)
}
