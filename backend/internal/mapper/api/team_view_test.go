// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// links is the url of every file of t, its own then its messages'.
func links(t view.Task) string {
	var out []string
	for _, a := range t.Attachments {
		out = append(out, a.URL)
	}
	for _, m := range t.Messages {
		for _, a := range m.Attachments {
			out = append(out, a.URL)
		}
	}
	return strings.Join(out, " ")
}

// In team mode every file of a task links to the team's route, never to its
// public link, and the task it was made from keeps its own links.
func TestTeamTaskFilesLinkThroughTheTeam(t *testing.T) {
	task := view.Task{ID: "T",
		Attachments: []view.Attachment{{ID: "a", URL: "/storage/artifacts/a"}, {ID: "b"}},
		Messages: []view.Message{
			{ID: "m", Attachments: []view.Attachment{{ID: "c", URL: "/storage/artifacts/c"}}},
			{ID: "n"},
		},
	}
	before := links(task)
	base := "/api/v1/teams/" + id62(10) + "/tasks/T/attachments/"
	want := base + "a " + base + "b " + base + "c"

	if got := links(FromTaskViewToTeamTaskView(task, entity.TeamWorkspace{}, 10).Task); got != want {
		t.Errorf("the team's task links to %q, want %q", got, want)
	}
	if got := links(task); got != before {
		t.Errorf("the task it was made from now links to %q, want %q", got, before)
	}

	var detail struct {
		Task view.Task `json:"task"`
	}
	if err := json.Unmarshal(FromTeamTaskDetailEntityToHTTPResponse(entity.TeamTaskDetail{Detail: FromGetTaskResponseEntityToHTTPResponse(&entity.GetTaskResponse{Task: entity.Task{ID: 1,
		Attachments: []entity.Attachment{{ID: "a", URL: "/storage/artifacts/a"}}}})}, 10), &detail); err != nil {
		t.Fatal(err)
	}
	if got, want := links(detail.Task), "/api/v1/teams/"+id62(10)+"/tasks/"+id62(1)+"/attachments/a"; got != want {
		t.Errorf("the task's page links to %q, want %q", got, want)
	}

	var list view.ListTeamTasksResponse
	listed, _ := json.Marshal(FromEntityTaskToView(entity.Task{ID: 1, Attachments: []entity.Attachment{{ID: "a"}}}))
	if err := json.Unmarshal(FromTeamTaskEntitiesToHTTPResponse([]entity.TeamTask{{Task: listed}}, 10), &list); err != nil || len(list.Tasks) != 1 {
		t.Fatalf("the list: %v %+v", err, list)
	}
	if got, want := links(list.Tasks[0].Task), "/api/v1/teams/"+id62(10)+"/tasks/"+id62(1)+"/attachments/a"; got != want {
		t.Errorf("the list links to %q, want %q", got, want)
	}
}

// A team's workspace, task and task page carry the shared name the team
// workspace is matched by, and never a group.
func TestTeamWorkspaceCarriesItsSharedName(t *testing.T) {
	w := entity.TeamWorkspace{ID: 2, Name: "api fork", ForkOfID: 1, SharedName: "api", OwnerID: 3, OwnerName: "Bob", OwnerPicture: "b", Tasks: true}
	b := string(FromTeamWorkspaceEntitiesToHTTPResponse([]entity.TeamWorkspace{w, {ID: 1, Name: "api", SharedName: "api"}}))
	if want := `{"workspaces":[{"id":"00000000002","name":"api fork","sharedName":"api","owner":{"userId":"00000000003","name":"Bob","picture":"b"},"forkOfId":"00000000001","tasks":true},` +
		`{"id":"00000000001","name":"api","sharedName":"api","owner":{"userId":"00000000000","name":"","picture":""},"tasks":false}]}`; b != want {
		t.Errorf("the workspaces render\n %s\nwant\n %s", b, want)
	}
	if got := FromTaskViewToTeamTaskView(view.Task{ID: "T"}, w, 10); got.SharedName != "api" || got.Owner.Name != "Bob" {
		t.Errorf("the task is %+v", got)
	}
	var detail view.GetTeamTaskResponse
	if err := json.Unmarshal(FromTeamTaskDetailEntityToHTTPResponse(entity.TeamTaskDetail{Workspace: w}, 10), &detail); err != nil ||
		detail.Workspace.SharedName != "api" || detail.Owner.Name != "Bob" {
		t.Errorf("the task page is %+v (%v)", detail, err)
	}
}

// richTask is a task with every kind of field a page shows: files, messages
// with metadata as stored (nested, numbers, markup), tool calls, a timing in
// another zone.
func richTask() entity.Task {
	at := time.Date(2026, 12, 20, 10, 11, 12, 345678900, time.FixedZone("x", 3*3600))
	var meta any
	_ = json.Unmarshal([]byte(`{"type":"a2ui","z":[1,2.5,{"b":"<i>","a":null}],"big":12345678901234567,"a":true}`), &meta)
	note := "Ship it."
	return entity.Task{
		ID: 11, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, WorkspaceID: 4, CreatedBy: "human", Assignee: "agent",
		Status: "ongoing", Title: "Title & <b>", Body: "Body \u2028 é", Response: "r", ReplyText: "rt",
		Attachments: []entity.Attachment{{ID: "a", Filename: "a.png", MimeType: "image/png", URL: "/storage/a"}},
		Messages: []entity.Message{
			{ID: 21, CreatedAt: at, TaskID: 11, Sender: "agent", Text: "hi", Metadata: meta,
				Attachments: []entity.Attachment{{ID: "m", Filename: "m.txt", MimeType: "text/plain"}}},
			{ID: 22, CreatedAt: at, TaskID: 11, Sender: "human", Text: "yo"},
		},
		ToolCallCount: 2, CronSchedule: "0 * * * *", ParentID: 5, SortOrder: 1.25, AllowAllCommands: true, EventID: 6,
		CreatedByWorkspaceID: 7, AgentNote: &note, ChosenAgent: "claude", ChosenModel: "m", ChosenEffort: "high", ChosenMode: "plan",
	}
}

// A teammate's task renders, byte for byte, as it did when team mode read
// the owner's entities itself: decoding the owner's REST body back loses
// nothing.
func TestTeamTaskFromTheOwnersBodyIsUnchanged(t *testing.T) {
	w := entity.TeamWorkspace{ID: 4, Name: "api", SharedName: "API", OwnerID: 3, OwnerName: "Bob", TeamWorkspaceID: 9}
	task := richTask()

	listed, err := json.Marshal(FromEntityTaskToView(task))
	if err != nil {
		t.Fatal(err)
	}
	was, _ := json.Marshal(view.ListTeamTasksResponse{Tasks: []view.TeamTask{FromTaskViewToTeamTaskView(FromEntityTaskToView(task), w, 10)}})
	if got := FromTeamTaskEntitiesToHTTPResponse([]entity.TeamTask{{Task: listed, Workspace: w}}, 10); string(got) != string(was) {
		t.Errorf("the list renders\n %s\nwas\n %s", got, was)
	}

	secs := int64(90)
	detail := &entity.GetTaskResponse{
		Task:             task,
		StateTransitions: []entity.TaskStateTransition{{FromState: "notstarted", ToState: "ongoing", CreatedAt: task.CreatedAt}},
		Timing:           entity.TaskTiming{StartedAt: &task.CreatedAt, StartToCloseSeconds: &secs, WorkedSeconds: 90},
		AgentDraft:       &entity.AgentDraft{Turn: 2, Text: "draft"},
	}
	plan := &entity.TaskPlan{ID: 31, Content: "# Plan", Version: 2, CreatedAt: task.CreatedAt, UpdatedAt: task.UpdatedAt}
	// Before: the owner's entities, without their Pano docs.
	v := view.GetTeamTaskResponse{
		GetTaskResponse: fromGetTaskResponseEntityToView(detail),
		Workspace:       FromTeamWorkspaceEntityToView(w),
		Owner:           FromTeamWorkspaceEntityToOwnerView(w),
	}
	v.Task = teamTaskFiles(v.Task, 10)
	v.Plan = &view.TaskPlan{ID: id62(plan.ID), Content: plan.Content, Version: plan.Version, CreatedAt: plan.CreatedAt, UpdatedAt: plan.UpdatedAt}
	was, _ = json.Marshal(v)
	// Now: the owner's bodies, with the Pano docs taken out as team mode
	// takes them out.
	detail.PanoDocs = []entity.PanoDoc{{ID: 41, Title: "doc"}}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(FromGetTaskResponseEntityToHTTPResponse(detail), &body); err != nil || body["panoDocs"] == nil {
		t.Fatalf("the owner's body: %v %v", body, err)
	}
	delete(body, "panoDocs")
	stripped, _ := json.Marshal(body)
	got := FromTeamTaskDetailEntityToHTTPResponse(entity.TeamTaskDetail{
		Detail: stripped, Plan: FromGetTaskPlanResponseEntityToHTTPResponse(&entity.GetTaskPlanResponse{Plan: plan}), Workspace: w,
	}, 10)
	if string(got) != string(was) {
		t.Errorf("the task page renders\n %s\nwas\n %s", got, was)
	}
}

// A shared Pano doc renders, byte for byte, as it did when team mode read
// the owner's entity itself, though the owner's body now carries comments:
// no comment, linked task or writing workspace reaches the team, and every
// file is linked through the team's route.
func TestTeamPanoDocFromTheOwnersBodyIsUnchanged(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 11, 12, 345678900, time.FixedZone("x", -5*3600))
	doc := entity.PanoDoc{
		ID: 500, CreatedAt: at, UpdatedAt: at.Add(time.Hour), Title: "Plan <b>", Excerpt: "steps", Markdown: "![chart](chart.png)",
		CreatedByWorkspaceID: 7, UpdatedByWorkspaceID: 8, TTLDays: 30, ExpiresAt: at.Add(30 * 24 * time.Hour), Color: entity.PanoColor(2),
		ChecklistDone: 1, ChecklistTotal: 3, Version: 4,
		Files:       []entity.PanoFile{{ID: 600, CreatedAt: at, WorkspaceID: 7, Filename: "chart.png", MimeType: "image/png", SizeBytes: 3, URL: "/storage/public"}},
		Attachments: []entity.PanoFile{{ID: 601, CreatedAt: at, WorkspaceID: 7, Filename: "notes.txt", MimeType: "text/plain", URL: "/storage/public2"}},
		Tasks:       []entity.PanoDocTask{{TaskID: 9, WorkspaceID: 7, Status: "ongoing"}},
	}
	// Before: the owner's entity, read without comments, its writers and
	// tasks cleared and its files linked through the team.
	old := doc
	old.Tasks = nil
	old.CreatedByWorkspaceID, old.UpdatedByWorkspaceID = 0, 0
	old.Files = []entity.PanoFile{doc.Files[0]}
	old.Attachments = []entity.PanoFile{doc.Attachments[0]}
	for _, files := range [][]entity.PanoFile{old.Files, old.Attachments} {
		for i := range files {
			files[i].URL = "/api/v1/teams/" + id62(10) + "/pano/" + id62(500) + "/files/" + id62(files[i].ID)
			files[i].WorkspaceID = 0
		}
	}
	was, _ := json.Marshal(view.TeamPanoDocResponse{Doc: view.TeamPanoDoc{PanoDoc: fromEntityPanoDocToView(old), OwnerID: id62(1), OwnerName: "Alice", OwnerPicture: "a.png"}})

	// Now: the owner's body, comments and all.
	doc.Comments = []entity.PanoComment{{ID: 700, CreatedAt: at, WorkspaceID: 7, Body: "private"}}
	got := FromTeamPanoDocBodyToHTTPResponse(entity.TeamPanoDocBody{
		Doc: FromPanoDocEntityToHTTPResponse(doc), TeamID: 10, OwnerID: 1, OwnerName: "Alice", OwnerPicture: "a.png",
	})
	if string(got) != string(was) {
		t.Errorf("the doc renders\n %s\nwas\n %s", got, was)
	}
	if strings.Contains(string(got), "private") || strings.Contains(string(got), "/storage/") {
		t.Errorf("the team reads %s", got)
	}
}
