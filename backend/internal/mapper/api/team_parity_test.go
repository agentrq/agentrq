// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// The Teams add-on renders its routes with its own copy of the team views
// and mappers, teamapi. These tests hold the copy to the server's: for the
// same input, a struct the server renders comes out byte for byte, and a
// body the server hands the add-on, changed as JSON, decodes to the same
// value.

// parityAt is an instant with nanoseconds, in a zone other than UTC.
var parityAt = time.Date(2026, 12, 20, 10, 11, 12, 345678900, time.FixedZone("x", 5*3600+1800))

// sameBytes fails unless the server's rendering and the add-on's are byte
// for byte the same.
func sameBytes(t *testing.T, what string, core, addOn []byte) {
	t.Helper()
	if !bytes.Equal(core, addOn) {
		t.Errorf("%s renders\n %s\nin the add-on, the server's\n %s", what, addOn, core)
	}
}

// sameJSON fails unless the server's rendering and the add-on's decode to
// the same value; their keys' order may differ.
func sameJSON(t *testing.T, what string, core, addOn []byte) {
	t.Helper()
	var c, a any
	if err := json.Unmarshal(core, &c); err != nil {
		t.Fatalf("%s: the server's rendering %s: %v", what, core, err)
	}
	if err := json.Unmarshal(addOn, &a); err != nil {
		t.Fatalf("%s: the add-on's rendering %s: %v", what, addOn, err)
	}
	if !reflect.DeepEqual(c, a) {
		t.Errorf("%s renders\n %s\nin the add-on, the server's\n %s", what, addOn, core)
	}
}

// marshal is v's JSON.
func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTeamAPIRendersTeamsAsCore(t *testing.T) {
	teams := []entity.Team{{ID: 1, Name: "core & <ops>", Version: 4, MemberCount: 2, CreatedAt: parityAt}, {ID: 2}}
	sameBytes(t, "a team", FromTeamEntityToHTTPResponse(teams[0]), teamapi.FromTeamEntityToHTTPResponse(teams[0]))
	for name, es := range map[string][]entity.Team{"none": nil, "empty": {}, "some": teams} {
		sameBytes(t, "teams "+name, FromTeamEntitiesToHTTPResponse(es), teamapi.FromTeamEntitiesToHTTPResponse(es))
	}
	for name, e := range map[string]entity.TeamMembers{
		"none": {Version: 2}, "empty": {Members: []entity.TeamMember{}},
		"some": {Members: []entity.TeamMember{{UserID: 2, Name: "Bob", Email: "b@x.io", Picture: "p", JoinedAt: parityAt}, {UserID: 3}}, Version: 3},
	} {
		sameBytes(t, "members "+name, FromTeamMembersEntityToHTTPResponse(e), teamapi.FromTeamMembersEntityToHTTPResponse(e))
	}
	for _, v := range []int64{0, 7} {
		sameBytes(t, "a version", FromTeamVersionToHTTPResponse(v), teamapi.FromTeamVersionToHTTPResponse(v))
	}
	verr := &entity.TeamVersionError{Version: 8}
	sameBytes(t, "a conflict", FromTeamVersionErrorToHTTPResponse(verr), teamapi.FromTeamVersionErrorToHTTPResponse(verr))
	for name, e := range map[string]entity.TeamActivities{
		"none": {Version: 2}, "empty": {Activities: []entity.TeamActivity{}},
		"some": {Version: 9, Activities: []entity.TeamActivity{
			{ID: 5, Action: "member.removed", Actor: entity.TeamOwner{UserID: 1, Name: "Alice", Picture: "a"}, Target: entity.TeamOwner{UserID: 2, Name: "Bob"},
				Details: map[string]string{}, CreatedAt: parityAt},
			{ID: 6, Action: "workspace.shared", Actor: entity.TeamOwner{UserID: 1}, TargetWorkspaceID: 4, Details: map[string]string{"from": "a", "to": "<b>"}, CreatedAt: parityAt},
			{ID: 7, Action: "member.invited", TargetEmail: "d@x.io"},
		}},
	} {
		sameBytes(t, "activities "+name, FromTeamActivitiesEntityToHTTPResponse(e), teamapi.FromTeamActivitiesEntityToHTTPResponse(e))
	}
	for _, e := range []entity.TeamWorkspaceTexts{{}, {TeamID: 1, TeamWorkspaceID: 5, Name: "api", Mission: "m", SelfLearningLoopNote: "n", UpdatedAt: parityAt, Version: 3}} {
		sameBytes(t, "a team workspace", FromTeamWorkspaceTextsEntityToHTTPResponse(e), teamapi.FromTeamWorkspaceTextsEntityToHTTPResponse(e))
	}
}

func TestTeamAPIRendersInvitationsAsCore(t *testing.T) {
	invs := []entity.TeamInvitation{
		{ID: 3, TeamID: 1, TeamName: "core", Email: "d@x.io", InvitedBy: 2, InvitedByName: "Bob", CreatedAt: parityAt, ExpiresAt: parityAt.Add(time.Hour)},
		{ID: 4},
	}
	for name, es := range map[string][]entity.TeamInvitation{"none": nil, "empty": {}, "some": invs} {
		sameBytes(t, "invitations "+name, FromTeamInvitationEntitiesToHTTPResponse(es), teamapi.FromTeamInvitationEntitiesToHTTPResponse(es))
		e := entity.TeamInvitations{Invitations: es, Version: 5}
		sameBytes(t, "a team's invitations "+name, FromTeamInvitationsEntityToHTTPResponse(e), teamapi.FromTeamInvitationsEntityToHTTPResponse(e))
	}
	for _, e := range []entity.CreateTeamInvitationResponse{{Invitation: invs[0], EmailSent: true, Link: "https://rq/invite#t", Version: 5}, {Invitation: invs[1]}} {
		sameBytes(t, "a new invitation", FromCreateTeamInvitationEntityToHTTPResponse(e), teamapi.FromCreateTeamInvitationEntityToHTTPResponse(e))
	}
	for _, e := range []entity.TeamInvitationPreview{{TeamID: 1, TeamName: "core", InvitedByName: "Bob", Email: "d***@x.io", EmailMatches: true, ExpiresAt: parityAt}, {}} {
		sameBytes(t, "a preview", FromTeamInvitationPreviewEntityToHTTPResponse(e), teamapi.FromTeamInvitationPreviewEntityToHTTPResponse(e))
	}
}

func TestTeamAPIRendersSharesAsCore(t *testing.T) {
	shares := []entity.WorkspaceShare{
		{TeamID: 1, TeamName: "core", WorkspaceID: 4, SharedParts: entity.SharedParts{Tasks: true, Memory: true, AutoOptInSkills: true, TeamMission: true, TeamSelfLearningNote: true},
			CreatedAt: parityAt, UpdatedAt: parityAt.Add(time.Second), Version: 6},
		{TeamID: 2, WorkspaceID: 5, SharedParts: entity.SharedParts{KeepTeamMission: true}},
	}
	for _, e := range shares {
		sameBytes(t, "a share", FromWorkspaceShareEntityToHTTPResponse(e), teamapi.FromWorkspaceShareEntityToHTTPResponse(e))
	}
	for name, es := range map[string][]entity.WorkspaceShare{"none": nil, "empty": {}, "some": shares} {
		sameBytes(t, "shares "+name, FromWorkspaceShareEntitiesToHTTPResponse(es), teamapi.FromWorkspaceShareEntitiesToHTTPResponse(es))
	}
	docShares := []entity.PanoDocShare{{TeamID: 1, TeamName: "core", DocID: 9, CreatedAt: parityAt, Version: 3}, {TeamID: 2, DocID: 10}}
	for _, e := range docShares {
		sameBytes(t, "a doc's share", FromPanoDocShareEntityToHTTPResponse(e), teamapi.FromPanoDocShareEntityToHTTPResponse(e))
	}
	for name, es := range map[string][]entity.PanoDocShare{"none": nil, "empty": {}, "some": docShares} {
		sameBytes(t, "a doc's shares "+name, FromPanoDocShareEntitiesToHTTPResponse(es), teamapi.FromPanoDocShareEntitiesToHTTPResponse(es))
	}
}

func TestTeamAPIRendersTeamPanoDocsAsCore(t *testing.T) {
	var docs []entity.TeamPanoDoc
	// Every color, and one past them.
	for c := uint8(0); c <= uint8(len(entity.PanoColors)); c++ {
		docs = append(docs, entity.TeamPanoDoc{PanoDoc: entity.TeamListedPanoDoc{
			ID: 500 + int64(c), CreatedAt: parityAt, UpdatedAt: parityAt.Add(time.Hour), Title: "Plan <b>", Excerpt: "steps & more",
			TTLDays: 30, ExpiresAt: parityAt.Add(30 * 24 * time.Hour), Color: c, ChecklistDone: 1, ChecklistTotal: 3, Version: 4,
		}, OwnerID: 7, OwnerName: "Alice", OwnerPicture: "a.png"})
	}
	docs = append(docs, entity.TeamPanoDoc{OwnerID: 8})
	for name, es := range map[string][]entity.TeamPanoDoc{"none": nil, "empty": {}, "some": docs} {
		sameBytes(t, "a team's docs "+name, FromTeamPanoDocEntitiesToHTTPResponse(es), teamapi.FromTeamPanoDocEntitiesToHTTPResponse(es))
	}
}

// A shared doc's body is the owner's, changed as JSON: the same doc as the
// server's, without comments, linked tasks or writers, its files linked
// through the team.
func TestTeamAPIRendersAPanoDocBodyAsCore(t *testing.T) {
	full := entity.PanoDoc{
		ID: 500, CreatedAt: parityAt, UpdatedAt: parityAt.Add(time.Hour), Title: "Plan <b>", Excerpt: "steps", Markdown: "![chart](chart.png)",
		CreatedByWorkspaceID: 7, UpdatedByWorkspaceID: 8, TTLDays: 30, ExpiresAt: parityAt.Add(30 * 24 * time.Hour), Color: entity.PanoColor(2),
		ChecklistDone: 1, ChecklistTotal: 3, Version: 4,
		Files: []entity.PanoFile{
			{ID: 600, CreatedAt: parityAt, WorkspaceID: 7, Filename: "chart.png", MimeType: "image/png", SizeBytes: 3, URL: "/storage/public"},
			{ID: 602, CreatedAt: parityAt, Filename: "b.png", MimeType: "image/png"},
		},
		Attachments: []entity.PanoFile{{ID: 601, CreatedAt: parityAt, WorkspaceID: 7, Filename: "notes.txt", MimeType: "text/plain", URL: "/storage/public2"}},
		Comments:    []entity.PanoComment{{ID: 700, CreatedAt: parityAt, WorkspaceID: 7, Body: "private"}},
		Tasks:       []entity.PanoDocTask{{TaskID: 9, WorkspaceID: 7, Status: "ongoing"}},
	}
	empty := entity.PanoDoc{ID: 501, Title: "bare", Files: []entity.PanoFile{}, Attachments: []entity.PanoFile{}}
	for name, d := range map[string]entity.PanoDoc{"a full doc": full, "a doc without files": {ID: 502, Title: "none", CreatedByWorkspaceID: 3}, "a doc with empty files": empty} {
		for _, e := range []entity.TeamPanoDocBody{
			{Doc: FromPanoDocEntityToHTTPResponse(d), TeamID: 10, OwnerID: 1, OwnerName: "Alice", OwnerPicture: "a.png"},
			{Doc: FromPanoDocEntityToHTTPResponse(d), TeamID: 11, OwnerID: 2},
		} {
			sameJSON(t, name, FromTeamPanoDocBodyToHTTPResponse(e), teamapi.FromTeamPanoDocBodyToHTTPResponse(e))
		}
	}
}

func TestTeamAPIRendersTeamWorkspacesAsCore(t *testing.T) {
	ws := []entity.TeamWorkspace{
		{ID: 2, Name: "api fork", ForkOfID: 1, TeamWorkspaceID: 9, SharedName: "api", OwnerID: 3, OwnerName: "Bob", OwnerPicture: "b", Tasks: true},
		{ID: 1, Name: "api", SharedName: "api"},
	}
	for _, w := range ws {
		sameBytes(t, "an owner", marshal(t, FromTeamWorkspaceEntityToOwnerView(w)), marshal(t, teamapi.FromTeamWorkspaceEntityToOwnerView(w)))
		sameBytes(t, "a workspace", marshal(t, FromTeamWorkspaceEntityToView(w)), marshal(t, teamapi.FromTeamWorkspaceEntityToView(w)))
	}
	for name, es := range map[string][]entity.TeamWorkspace{"none": nil, "empty": {}, "some": ws} {
		sameBytes(t, "workspaces "+name, FromTeamWorkspaceEntitiesToHTTPResponse(es), teamapi.FromTeamWorkspaceEntitiesToHTTPResponse(es))
	}
}

func TestTeamAPIRendersTeammateMemoriesAsCore(t *testing.T) {
	ms := []entity.TeammateMemory{
		{TeamID: 1, UserID: 2, Name: "Bob", Picture: "b", WorkspaceID: 3, UpdatedAt: &parityAt, Included: true},
		{UserID: 4, WorkspaceID: 5},
	}
	for _, m := range ms {
		sameBytes(t, "a teammate", FromTeammateMemoryEntityToHTTPResponse(m), teamapi.FromTeammateMemoryEntityToHTTPResponse(m))
	}
	for name, es := range map[string][]entity.TeammateMemory{"none": nil, "empty": {}, "some": ms} {
		sameBytes(t, "teammates "+name, FromTeammateMemoryEntitiesToHTTPResponse(es), teamapi.FromTeammateMemoryEntitiesToHTTPResponse(es))
	}
}

// parityTasks are tasks as the owner's REST list renders them: one with
// every kind of field, one bare and one whose lists are empty, not nil.
func parityTasks() []entity.Task {
	return []entity.Task{richTask(), {ID: 12, Title: "bare"}, {ID: 13, Attachments: []entity.Attachment{}, Messages: []entity.Message{{ID: 23, Attachments: []entity.Attachment{}}}}}
}

func TestTeamAPIRendersTeamTasksAsCore(t *testing.T) {
	w := entity.TeamWorkspace{ID: 4, Name: "api", SharedName: "API", OwnerID: 3, OwnerName: "Bob", OwnerPicture: "b.png", TeamWorkspaceID: 9, Tasks: true}
	var ts []entity.TeamTask
	for _, task := range parityTasks() {
		v := FromEntityTaskToView(task)
		raw := marshal(t, v)
		var in map[string]json.RawMessage
		if err := json.Unmarshal(raw, &in); err != nil {
			t.Fatal(err)
		}
		before := string(marshal(t, in))
		got, err := teamapi.FromTaskViewToTeamTaskView(in, w, 10)
		if err != nil {
			t.Fatal(err)
		}
		sameJSON(t, "task "+v.ID, marshal(t, FromTaskViewToTeamTaskView(v, w, 10)), marshal(t, got))
		if after := string(marshal(t, in)); after != before {
			t.Errorf("task %s: the server's task was changed to %s", v.ID, after)
		}
		ts = append(ts, entity.TeamTask{Task: raw, Workspace: w}, entity.TeamTask{Task: raw, Workspace: entity.TeamWorkspace{ID: 5}})
	}
	for name, es := range map[string][]entity.TeamTask{"none": nil, "empty": {}, "some": ts} {
		sameJSON(t, "tasks "+name, FromTeamTaskEntitiesToHTTPResponse(es, 10), teamapi.FromTeamTaskEntitiesToHTTPResponse(es, 10))
	}
}

func TestTeamAPIRendersATeamTaskPageAsCore(t *testing.T) {
	w := entity.TeamWorkspace{ID: 4, Name: "api fork", ForkOfID: 2, SharedName: "API", OwnerID: 3, OwnerName: "Bob", TeamWorkspaceID: 9}
	plan := FromGetTaskPlanResponseEntityToHTTPResponse(&entity.GetTaskPlanResponse{Plan: &entity.TaskPlan{
		ID: 31, Content: "# Plan", Version: 2, CreatedAt: parityAt, UpdatedAt: parityAt.Add(time.Minute)}})
	noPlan := FromGetTaskPlanResponseEntityToHTTPResponse(&entity.GetTaskPlanResponse{})
	secs := int64(90)
	for _, task := range parityTasks() {
		details := map[string]*entity.GetTaskResponse{
			"a full page": {
				Task:             task,
				StateTransitions: []entity.TaskStateTransition{{FromState: "notstarted", ToState: "ongoing", CreatedAt: parityAt}},
				Timing:           entity.TaskTiming{StartedAt: &parityAt, StartToCloseSeconds: &secs, WorkedSeconds: 90},
				AgentDraft:       &entity.AgentDraft{Turn: 2, Text: "draft", Thought: "hm"},
			},
			"a page with no transitions":    {Task: task},
			"a page with empty transitions": {Task: task, StateTransitions: []entity.TaskStateTransition{}},
			"a page with Pano docs":         {Task: task, PanoDocs: []entity.PanoDoc{{ID: 41, Title: "doc"}}},
		}
		for name, detail := range details {
			var body map[string]json.RawMessage
			if err := json.Unmarshal(FromGetTaskResponseEntityToHTTPResponse(detail), &body); err != nil {
				t.Fatal(err)
			}
			if name != "a page with Pano docs" {
				// As team mode reads it: without the owner's Pano docs.
				delete(body, "panoDocs")
			}
			raw := marshal(t, body)
			for planName, p := range map[string][]byte{"a plan": plan, "no plan": nil, "a null plan": noPlan} {
				d := entity.TeamTaskDetail{Detail: raw, Plan: p, Workspace: w}
				sameJSON(t, name+" with "+planName, FromTeamTaskDetailEntityToHTTPResponse(d, 10), teamapi.FromTeamTaskDetailEntityToHTTPResponse(d, 10))
			}
		}
	}
}

func TestTeamAPIRendersTeamSkillsAsCore(t *testing.T) {
	files := []entity.TeamSkillFile{
		{Path: "SKILL.md", SizeBytes: 12, UpdatedAt: parityAt, Version: 3},
		{Path: "ref/a <b>.md", SizeBytes: 0, UpdatedAt: parityAt.Add(time.Second), Content: "body", URL: "/x", Version: 0},
	}
	skill := func(fs []entity.TeamSkillFile, ws []int64) entity.TeamSkill {
		return entity.TeamSkill{Skill: entity.TeamSkillInfo{
			ID: 50, CreatedAt: parityAt, UpdatedAt: parityAt.Add(time.Hour), Name: "deploy", Description: "Ships & <checks>",
			SourceType: "github", SourceRepo: "o/r", SourceRef: "main", SourceCommit: "abc", SourcePath: "skills/deploy",
			LocallyModified: true, FileCount: len(fs), TotalBytes: 12, Enabled: true, WorkspaceIDs: ws, WorkspaceEnabled: ws != nil, Files: fs,
		}, TeamID: 1, TeamWorkspaceID: 9, TeamWorkspaceName: "api", On: true, Clash: ws != nil}
	}
	skills := []entity.TeamSkill{skill(files, []int64{4, 5}), skill(nil, nil), skill([]entity.TeamSkillFile{}, []int64{}), {}}
	for _, s := range skills {
		sameBytes(t, "a team skill", FromTeamSkillEntityToHTTPResponse(&s), teamapi.FromTeamSkillEntityToHTTPResponse(&s))
		for _, f := range append([]entity.TeamSkillFile{{}}, files...) {
			rs := &entity.TeamSkillFileResponse{Skill: s, File: f}
			sameBytes(t, "a team skill's file", FromTeamSkillFileResponseEntityToHTTPResponse(rs), teamapi.FromTeamSkillFileResponseEntityToHTTPResponse(rs))
		}
	}
	for name, es := range map[string][]entity.TeamSkill{"none": nil, "empty": {}, "some": skills} {
		sameBytes(t, "team skills "+name, FromTeamSkillEntitiesToHTTPResponse(es), teamapi.FromTeamSkillEntitiesToHTTPResponse(es))
	}
	refs := []entity.TeamWorkspaceRef{{ID: 9, Name: "api", TeamID: 1, TeamName: "core"}, {}}
	for name, rs := range map[string]*entity.WorkspaceTeamSkillsResponse{
		"none": {}, "empty": {Skills: []entity.TeamSkill{}, TeamWorkspaces: []entity.TeamWorkspaceRef{}}, "some": {Skills: skills, TeamWorkspaces: refs},
	} {
		sameBytes(t, "a workspace's team skills "+name, FromWorkspaceTeamSkillsResponseEntityToHTTPResponse(rs), teamapi.FromWorkspaceTeamSkillsResponseEntityToHTTPResponse(rs))
	}
	for name, rs := range map[string]*entity.ImportTeamSkillsResponse{
		"nothing": {},
		"an import": {Imported: skills, Skipped: []entity.TeamSkillImportSkip{{Name: "x", Path: "p", Reason: "too big"}, {Reason: "no SKILL.md"}},
			SourceRepo: "o/r", SourceRef: "main", SourceCommit: "abc"},
		"a list": {Imported: []entity.TeamSkill{}, Skipped: []entity.TeamSkillImportSkip{}, TooLarge: true,
			Candidates: []entity.TeamSkillImportCandidate{{Name: "a", Path: "skills/a", SkillBytes: 1 << 40, Reason: "large"}, {Name: "b"}}},
		"empty candidates": {Candidates: []entity.TeamSkillImportCandidate{}},
	} {
		sameBytes(t, "an import "+name, FromImportTeamSkillsResponseEntityToHTTPResponse(rs), teamapi.FromImportTeamSkillsResponseEntityToHTTPResponse(rs))
	}
}

// The request bodies a team route reads decode to the same request.
func TestTeamAPIReadsTeamRequestsAsCore(t *testing.T) {
	bodies := []string{`{}`, `{`, `null`, `[]`, `{"name":"core","version":3}`, `{"version":"3"}`, `{"email":"d@x.io","version":2}`, `{"token":"t"}`,
		`{"workspaceId":"00000000004","assignee":"agent"}`, `{"included":true}`, `{"included":false}`,
		`{"version":1,"tasks":false,"memory":true,"autoOptInSkills":false,"teamMission":false,"teamSelfLearningNote":true}`, `{"version":1,"skills":false}`,
		`{"version":2,"mission":"m","selfLearningLoopNote":"n","fromWorkspaceId":"00000000004"}`, `{"fromWorkspaceId":"!"}`, `{"mission":"m"}`}
	pairs := []func() (any, any){
		func() (any, any) { return &view.TeamNameRequest{}, &teamapi.TeamNameRequest{} },
		func() (any, any) { return &view.TeamVersionRequest{}, &teamapi.TeamVersionRequest{} },
		func() (any, any) { return &view.CreateTeamInvitationRequest{}, &teamapi.CreateTeamInvitationRequest{} },
		func() (any, any) { return &view.TeamInvitationTokenRequest{}, &teamapi.TeamInvitationTokenRequest{} },
		func() (any, any) { return &view.CloneTeamTaskRequest{}, &teamapi.CloneTeamTaskRequest{} },
		func() (any, any) { return &view.SetTeammateMemoryRequest{}, &teamapi.SetTeammateMemoryRequest{} },
		func() (any, any) { return &view.ShareWorkspaceRequest{}, &teamapi.ShareWorkspaceRequest{} },
		func() (any, any) { return &view.SetTeamWorkspaceRequest{}, &teamapi.SetTeamWorkspaceRequest{} },
	}
	for _, body := range bodies {
		for _, pair := range pairs {
			c, a := pair()
			cOK, aOK := FromHTTPRequestToTeamRequestView([]byte(body), c), teamapi.FromHTTPRequestToTeamRequestView([]byte(body), a)
			if cOK != aOK {
				t.Errorf("%s into %T reads %v in the add-on, %v in the server", body, a, aOK, cOK)
			}
			sameBytes(t, body+" read into "+reflect.TypeOf(a).String(), marshal(t, c), marshal(t, a))
		}
		var crq view.ShareWorkspaceRequest
		var arq teamapi.ShareWorkspaceRequest
		_, _ = FromHTTPRequestToTeamRequestView([]byte(body), &crq), teamapi.FromHTTPRequestToTeamRequestView([]byte(body), &arq)
		if c, a := FromShareWorkspaceRequestViewToSharedPartsEntity(crq), teamapi.FromShareWorkspaceRequestViewToSharedPartsEntity(arq); c != a {
			t.Errorf("share %s reads %+v in the add-on, %+v in the server", body, a, c)
		}
		var cset view.SetTeamWorkspaceRequest
		var aset teamapi.SetTeamWorkspaceRequest
		_, _ = FromHTTPRequestToTeamRequestView([]byte(body), &cset), teamapi.FromHTTPRequestToTeamRequestView([]byte(body), &aset)
		c, cOK := FromSetTeamWorkspaceRequestViewToEntity(5, cset)
		a, aOK := teamapi.FromSetTeamWorkspaceRequestViewToEntity(5, aset)
		if c != a || cOK != aOK {
			t.Errorf("team workspace %s reads %+v %v in the add-on, %+v %v in the server", body, a, aOK, c, cOK)
		}
	}
}

// parityRequest is one request to a team skill route.
type parityRequest struct{ name, target, body string }

// sameRequests maps each request on route with the server's mapper and the
// add-on's, and fails unless they read it the same.
func sameRequests[T any](t *testing.T, route string, core, addOn func(fiber.Ctx) *T, rqs []parityRequest) {
	t.Helper()
	for _, rq := range rqs {
		t.Run(rq.name, func(t *testing.T) {
			got := mapRequest(t, route, jsonRequest(rq.target, rq.body), func(c fiber.Ctx) [2]*T { return [2]*T{core(c), addOn(c)} })
			if !reflect.DeepEqual(got[0], got[1]) {
				t.Errorf("read %+v in the add-on, %+v in the server", got[1], got[0])
			}
		})
	}
}

func TestTeamAPIReadsTeamSkillRequestsAsCore(t *testing.T) {
	ws, tw, sk := b62(4), b62(9), b62(50)
	sameRequests(t, "/workspaces/:id/team-skills", FromHTTPRequestToWorkspaceTeamSkillsRequestEntity, teamapi.FromHTTPRequestToWorkspaceTeamSkillsRequestEntity, []parityRequest{
		{"a workspace", "/workspaces/" + ws + "/team-skills", ""},
		{"a query", "/workspaces/" + ws + "/team-skills?q=de%20ploy", ""},
		{"a bad workspace", "/workspaces/!/team-skills", ""},
	})
	sameRequests(t, "/workspaces/:id/team-skills/:skillId", FromHTTPRequestToSetWorkspaceTeamSkillRequestEntity, teamapi.FromHTTPRequestToSetWorkspaceTeamSkillRequestEntity, []parityRequest{
		{"on", "/workspaces/" + ws + "/team-skills/" + sk, `{"on":true}`},
		{"off", "/workspaces/" + ws + "/team-skills/" + sk, `{"on":false}`},
		{"no on", "/workspaces/" + ws + "/team-skills/" + sk, `{}`},
		{"not JSON", "/workspaces/" + ws + "/team-skills/" + sk, `{`},
		{"a bad skill", "/workspaces/" + ws + "/team-skills/!", `{"on":true}`},
		{"a bad workspace", "/workspaces/!/team-skills/" + sk, `{"on":true}`},
	})
	sameRequests(t, "/workspaces/:id/skills/:name/give", FromHTTPRequestToGiveSkillToTeamRequestEntity, teamapi.FromHTTPRequestToGiveSkillToTeamRequestEntity, []parityRequest{
		{"a skill", "/workspaces/" + ws + "/skills/de%20ploy/give", `{"teamWorkspaceId":"` + tw + `"}`},
		{"a bad name", "/workspaces/" + ws + "/skills/%zz/give", `{"teamWorkspaceId":"` + tw + `"}`},
		{"no team workspace", "/workspaces/" + ws + "/skills/deploy/give", `{}`},
		{"a bad team workspace", "/workspaces/" + ws + "/skills/deploy/give", `{"teamWorkspaceId":"!"}`},
		{"not JSON", "/workspaces/" + ws + "/skills/deploy/give", `{`},
		{"a bad workspace", "/workspaces/!/skills/deploy/give", `{"teamWorkspaceId":"` + tw + `"}`},
	})
	base := "/teams/" + b62(1) + "/team-workspaces/" + tw + "/skills"
	routes := map[string][]parityRequest{
		"/teams/:teamId/team-workspaces/:teamWorkspaceId/skills": {
			{"the list", base, `{"content":"---\nname: x\n---"}`},
			{"a bad team", "/teams/!/team-workspaces/" + tw + "/skills", `{"content":"x"}`},
			{"a bad team workspace", "/teams/" + b62(1) + "/team-workspaces/!/skills", `{"content":"x"}`},
			{"not JSON", base, `{`},
		},
		"/teams/:teamId/team-workspaces/:teamWorkspaceId/skills/:skillId": {
			{"a skill", base + "/" + sk, `{}`},
			{"a bad skill", base + "/!", `{}`},
		},
		"/teams/:teamId/team-workspaces/:teamWorkspaceId/skills/:skillId/files/*": {
			{"a file", base + "/" + sk + "/files/ref/a%20b.md", `{"content":"x","version":3}`},
			{"an encoded slash", base + "/" + sk + "/files/ref%2Fa.md", `{"content":"x"}`},
			{"a bad path", base + "/" + sk + "/files/%zz", `{"content":"x"}`},
			{"a version as text", base + "/" + sk + "/files/a.md", `{"content":"x","version":"3"}`},
		},
	}
	for route, rqs := range routes {
		sameRequests(t, route, FromHTTPRequestToTeamSkillsRequestEntity, teamapi.FromHTTPRequestToTeamSkillsRequestEntity, rqs)
		sameRequests(t, route, FromHTTPRequestToSaveTeamSkillFileRequestEntity, teamapi.FromHTTPRequestToSaveTeamSkillFileRequestEntity, rqs)
	}
	sameRequests(t, "/teams/:teamId/team-workspaces/:teamWorkspaceId/skills/import", FromHTTPRequestToImportTeamSkillsRequestEntity, teamapi.FromHTTPRequestToImportTeamSkillsRequestEntity, []parityRequest{
		{"an import", base + "/import", `{"url":"https://github.com/o/r","overwrite":true,"skills":["a","b"]}`},
		{"a list", base + "/import", `{"url":"https://gitlab.com/o/r","list":true,"skills":[]}`},
		{"no url", base + "/import", `{"overwrite":true}`},
		{"not JSON", base + "/import", `{`},
		{"a bad team", "/teams/!/team-workspaces/" + tw + "/skills/import", `{"url":"https://github.com/o/r"}`},
	})
}
