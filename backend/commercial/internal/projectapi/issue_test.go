// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// fakeIssues records what the routes asked for and answers with err, or
// with the issue ENG-42.
type fakeIssues struct {
	search  projectentity.SearchIssuesRequest
	ref     projectentity.IssueRef
	create  projectentity.CreateIssueRequest
	update  projectentity.UpdateIssueRequest
	work    projectentity.WorkOnIssueRequest
	link    projectentity.AddIssueLinkRequest
	blocker projectentity.IssueBlockerRequest
	err     error
}

var issueT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func eng42() projectentity.Issue {
	return projectentity.Issue{ID: 42, TeamID: 7, Number: 42, Identifier: "ENG-42", ProjectID: 5, ProjectName: "P", Title: "Ship",
		Description: "All of it.", Status: projectentity.IssueStatusOngoing, Priority: projectentity.IssuePriorityHigh,
		CreatedBy: entity.TeamOwner{UserID: 1, Name: "Alice"}, TaskID: 9, TaskStatus: "ongoing",
		Workspace: &projectentity.IssueWorkspace{WorkspaceID: 100, TeamWorkspaceID: 50, Name: "Backend"},
		Assignee:  &entity.TeamOwner{UserID: 2, Name: "Bob"}, Worker: &entity.TeamOwner{UserID: 1, Name: "Alice"},
		Agent: "claude", DueDate: "2027-01-15", SubIssues: 2, SubIssuesCompleted: 1, Version: 3, CreatedAt: issueT0, UpdatedAt: issueT0}
}

func eng42Detail() projectentity.IssueDetail {
	parent := eng42()
	parent.ID, parent.Identifier = 41, "ENG-41"
	return projectentity.IssueDetail{Issue: eng42(), Parent: &parent, SubIssues: []projectentity.Issue{{ID: 43, Identifier: "ENG-43"}},
		Tasks: []projectentity.IssueTask{{TaskID: 9, Title: "Ship", Status: "ongoing", Owner: entity.TeamOwner{UserID: 1, Name: "Alice"},
			Workspace: projectentity.IssueWorkspace{WorkspaceID: 100, Name: "backend"}, Agent: "claude", CreatedAt: issueT0, UpdatedAt: issueT0}},
		Links: []projectentity.IssueLink{prLink()},
		BlockedBy: []projectentity.IssueBlocker{{ID: 40, Identifier: "ENG-40", Title: "Auth", Status: projectentity.IssueStatusOngoing, ProjectID: 500},
			{ID: 39, Identifier: "ENG-39", Title: "Old", Status: projectentity.IssueStatusCompleted, ProjectID: 500}},
		Blocks: []projectentity.IssueBlocker{{ID: 44, Identifier: "ENG-44", Title: "Next", Status: projectentity.IssueStatusBacklog, ProjectID: 501}}}
}

func (f *fakeIssues) SearchIssues(_ context.Context, rq projectentity.SearchIssuesRequest) (projectentity.IssuePage, error) {
	f.search = rq
	return projectentity.IssuePage{Issues: []projectentity.Issue{eng42()}, NextCursor: 42}, f.err
}

func (f *fakeIssues) GetIssue(_ context.Context, ref projectentity.IssueRef) (projectentity.IssueDetail, error) {
	f.ref = ref
	return eng42Detail(), f.err
}

func (f *fakeIssues) CreateIssue(_ context.Context, rq projectentity.CreateIssueRequest) (projectentity.IssueDetail, error) {
	f.create = rq
	return eng42Detail(), f.err
}

func (f *fakeIssues) UpdateIssue(_ context.Context, rq projectentity.UpdateIssueRequest) (projectentity.Issue, error) {
	f.update = rq
	return eng42(), f.err
}

func (f *fakeIssues) DeleteIssue(_ context.Context, ref projectentity.IssueRef) error {
	f.ref = ref
	return f.err
}

func (f *fakeIssues) WorkOnIssue(_ context.Context, rq projectentity.WorkOnIssueRequest) (projectentity.WorkOnIssueResponse, error) {
	f.work = rq
	return projectentity.WorkOnIssueResponse{Issue: eng42Detail(), MappedWorkspace: 100,
		Task:      entity.Task{ID: 9, WorkspaceID: 100, Title: "Ship", Status: "notstarted", IssueID: 42, Attachments: []entity.Attachment{{ID: "a1", Filename: "x.png"}}},
		Workspace: entity.TeamWorkspace{ID: 100, Name: "backend", SharedName: "Backend", OwnerID: 1, OwnerName: "Alice"}}, f.err
}

func (f *fakeIssues) UnlinkTask(_ context.Context, ref projectentity.IssueRef) error {
	f.ref = ref
	return f.err
}

func (f *fakeIssues) ListHistory(_ context.Context, ref projectentity.IssueRef) (projectentity.IssueActivityPage, error) {
	f.ref = ref
	return projectentity.IssueActivityPage{NextCursor: 3, Activities: []projectentity.IssueActivity{
		{ID: 1, IssueID: 42, Action: projectentity.IssueActionStatusChanged, Actor: entity.TeamOwner{UserID: 1, Name: "Alice"}, FromID: 1, ToID: 3, From: "backlog", To: "ongoing", CreatedAt: issueT0},
		{ID: 2, IssueID: 42, Action: projectentity.IssueActionTaskLinked, Actor: entity.TeamOwner{UserID: 1}, ByWorkspaceID: 100, Agent: "claude", ToID: 9, TaskID: 9, TaskTitle: "Ship", Workspace: "Backend", CreatedAt: issueT0},
		{ID: 3, IssueID: 42, Action: projectentity.IssueActionLinkAdded, Actor: entity.TeamOwner{UserID: 1}, LinkID: 77, LinkKind: projectentity.LinkKindPullRequest,
			LinkTitle: "r#12", LinkURL: "https://github.com/o/r/pull/12", CreatedAt: issueT0},
	}}, f.err
}

func prLink() projectentity.IssueLink {
	return projectentity.IssueLink{ID: 77, IssueID: 42, Kind: projectentity.LinkKindPullRequest, Provider: projectentity.LinkProviderGitHub,
		URL: "https://github.com/o/r/pull/12", Title: "r#12", Source: projectentity.IssueLinkSourceAuto, FromTaskID: 9, FromTaskTitle: "Ship",
		AddedBy: entity.TeamOwner{UserID: 1, Name: "Alice"}, ByWorkspaceID: 100, Agent: "claude", Workspace: "Backend", CreatedAt: issueT0}
}

func (f *fakeIssues) AddLink(_ context.Context, rq projectentity.AddIssueLinkRequest) (projectentity.IssueLink, error) {
	f.link = rq
	return prLink(), f.err
}

func (f *fakeIssues) RemoveLink(_ context.Context, ref projectentity.IssueRef) error {
	f.ref = ref
	return f.err
}

func (f *fakeIssues) AddBlocker(_ context.Context, rq projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error) {
	f.blocker = rq
	return eng42Detail(), f.err
}

func (f *fakeIssues) RemoveBlocker(_ context.Context, rq projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error) {
	f.blocker = rq
	return eng42Detail(), f.err
}

func issueApp(f *fakeIssues) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-Test-User"))
		return c.Next()
	})
	h := &handler{router: app.Group("/api/v1"), issues: f}
	h.registerIssueRoutes()
	return app
}

func TestIssueRoutes(t *testing.T) {
	f := &fakeIssues{}
	app := issueApp(f)
	team := monoflake.ID(7).String()
	issues := "/teams/" + team + "/issues"
	id42 := monoflake.ID(42).String()

	// Search, with every filter.
	q := "?q=login&project=" + monoflake.ID(5).String() + "&milestone=" + monoflake.ID(6).String() + "&status=ongoing,blocked&priority=high" +
		"&assignee=me&workedBy=" + bobID + "&parent=none&limit=5&cursor=" + monoflake.ID(40).String()
	status, body := call(t, app, aliceID, http.MethodGet, issues+q, "")
	expectStatus(t, "searching", status, http.StatusOK, body)
	s := f.search
	if s.UserID != 1 || s.TeamID != 7 || s.Q != "login" || s.ProjectID != 5 || s.MilestoneID != 6 || len(s.Statuses) != 2 || len(s.Priorities) != 1 ||
		s.Assignee.UserID != 1 || s.WorkedBy != 2 || !s.TopLevel || s.Limit != 5 || s.Cursor != 40 {
		t.Errorf("the search asked for %+v", s)
	}
	rows, _ := body["issues"].([]any)
	row, _ := rows[0].(map[string]any)
	if len(rows) != 1 || row["identifier"] != "ENG-42" || row["status"] != "ongoing" || row["priority"] != "high" || row["agent"] != "claude" ||
		row["workspace"].(map[string]any)["name"] != "Backend" || row["assignee"].(map[string]any)["name"] != "Bob" || row["subIssues"] != float64(2) ||
		body["nextCursor"] != id42 || row["milestoneId"] != nil || row["dueDate"] != "2027-01-15" {
		t.Errorf("the page is %v", body)
	}
	status, _ = call(t, app, aliceID, http.MethodGet, issues+"?assignee=unassigned&parent="+id42, "")
	if status != http.StatusOK || !f.search.Assignee.Unassigned || f.search.ParentID != 42 {
		t.Errorf("unassigned under ENG-42: %d %+v", status, f.search)
	}
	status, _ = call(t, app, aliceID, http.MethodGet, issues+"?assignee="+bobID+"&workedBy=me", "")
	if status != http.StatusOK || f.search.Assignee.UserID != 2 || f.search.WorkedBy != 1 {
		t.Errorf("assigned to Bob, worked on by me: %d %+v", status, f.search)
	}
	for _, bad := range []string{"?project=!", "?status=done", "?priority=asap", "?assignee=!", "?workedBy=!", "?parent=!", "?limit=0", "?limit=x", "?cursor=!"} {
		status, body = call(t, app, aliceID, http.MethodGet, issues+bad, "")
		expectStatus(t, "searching with "+bad, status, http.StatusBadRequest, body)
	}

	// Read by id or by identifier.
	status, body = call(t, app, bobID, http.MethodGet, issues+"/"+id42, "")
	expectStatus(t, "reading by id", status, http.StatusOK, body)
	if f.ref.IssueID != 42 || f.ref.UserID != 2 || body["issue"].(map[string]any)["description"] != "All of it." ||
		body["parent"].(map[string]any)["identifier"] != "ENG-41" || len(body["subIssues"].([]any)) != 1 {
		t.Errorf("read %+v: %v", f.ref, body)
	}
	task := body["tasks"].([]any)[0].(map[string]any)
	if task["taskId"] != monoflake.ID(9).String() || task["owner"].(map[string]any)["name"] != "Alice" || task["workspace"].(map[string]any)["teamWorkspaceId"] != nil {
		t.Errorf("its task is %v", task)
	}
	status, _ = call(t, app, bobID, http.MethodGet, issues+"/eng-42", "")
	if status != http.StatusOK || f.ref.Key != "ENG" || f.ref.Number != 42 || f.ref.IssueID != 0 {
		t.Errorf("reading eng-42: %d %+v", status, f.ref)
	}
	status, body = call(t, app, bobID, http.MethodGet, issues+"/!", "")
	expectStatus(t, "reading by neither", status, http.StatusBadRequest, body)
	status, body = call(t, app, bobID, http.MethodGet, "/teams/!/issues/"+id42, "")
	expectStatus(t, "reading in a team that is no id", status, http.StatusBadRequest, body)

	// Create.
	status, body = call(t, app, aliceID, http.MethodPost, issues, `{"title":"Ship","projectId":"`+monoflake.ID(5).String()+`","milestoneId":"","assigneeUserId":"`+bobID+`","dueDate":"2027-01-15","sortOrder":2.5}`)
	expectStatus(t, "creating", status, http.StatusCreated, body)
	c := f.create.Fields
	if f.create.TeamID != 7 || *c.Title != "Ship" || *c.ProjectID != 5 || *c.MilestoneID != 0 || *c.AssigneeUserID != 2 || *c.DueDate != "2027-01-15" ||
		*c.SortOrder != 2.5 || c.ParentID != nil {
		t.Errorf("created with %+v", c)
	}
	for what, b := range map[string]string{"not JSON": `[`, "a project that is no id": `{"title":"t","projectId":"!"}`} {
		status, body = call(t, app, aliceID, http.MethodPost, issues, b)
		expectStatus(t, "creating with "+what, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, "/teams/!/issues", `{}`)
	expectStatus(t, "creating in a team that is no id", status, http.StatusBadRequest, body)

	// Update, by id only.
	status, body = call(t, app, aliceID, http.MethodPatch, issues+"/"+id42, `{"version":3,"status":"blocked","parentId":""}`)
	expectStatus(t, "updating", status, http.StatusOK, body)
	if f.update.IssueID != 42 || f.update.Version != 3 || *f.update.Fields.Status != "blocked" || *f.update.Fields.ParentID != 0 || body["identifier"] != "ENG-42" {
		t.Errorf("updated with %+v: %v", f.update, body)
	}
	status, body = call(t, app, aliceID, http.MethodPatch, issues+"/ENG-42", `{"version":3}`)
	expectStatus(t, "updating by identifier", status, http.StatusBadRequest, body)
	status, body = call(t, app, aliceID, http.MethodPatch, issues+"/"+id42, `{`)
	expectStatus(t, "updating from a body that is not JSON", status, http.StatusBadRequest, body)

	// Delete.
	status, _ = call(t, app, aliceID, http.MethodDelete, issues+"/"+id42+"?version=3", "")
	if status != http.StatusNoContent || f.ref.IssueID != 42 || f.ref.Version != 3 {
		t.Errorf("deleting: %d %+v", status, f.ref)
	}

	// Work on it.
	status, body = call(t, app, bobID, http.MethodPost, issues+"/ENG-42/work", `{"workspaceId":"`+wsID+`","assignee":"agent","chosenAgent":"claude","chosenModel":"opus","chosenEffort":"high","allowAllCommands":true,"clearContext":true,"title":"Fix it","body":"Just this"}`)
	expectStatus(t, "working on it", status, http.StatusCreated, body)
	w := f.work
	if w.Title != "Fix it" || w.Body == nil || *w.Body != "Just this" {
		t.Errorf("work asked for title %q body %v", w.Title, w.Body)
	}
	if w.Ref.Key != "ENG" || w.Ref.Number != 42 || w.Ref.UserID != 2 || w.WorkspaceID != 100 || w.Task.ChosenAgent != "claude" || w.Task.ChosenModel != "opus" ||
		w.Task.ChosenEffort != "high" || !w.Task.AllowAllCommands || !w.Task.ClearContext || w.Task.Assignee != "agent" {
		t.Errorf("work asked for %+v", w)
	}
	tk := body["task"].(map[string]any)
	att := tk["attachments"].([]any)[0].(map[string]any)
	if tk["issueId"] != id42 || tk["sharedName"] != "Backend" || tk["owner"].(map[string]any)["name"] != "Alice" ||
		!strings.HasPrefix(att["url"].(string), "/api/v1/teams/"+team+"/tasks/") || body["mappedWorkspaceId"] != wsID ||
		body["workspace"].(map[string]any)["sharedName"] != "Backend" || body["issue"].(map[string]any)["issue"].(map[string]any)["identifier"] != "ENG-42" {
		t.Errorf("the work answer is %v", body)
	}
	for what, b := range map[string]string{"not JSON": `[`, "no workspace": `{}`, "a workspace id too large": `{"workspaceId":"zzzzzzzzzzzz"}`} {
		status, body = call(t, app, bobID, http.MethodPost, issues+"/ENG-42/work", b)
		expectStatus(t, "working on it with "+what, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/!/work", `{"workspaceId":"`+wsID+`"}`)
	expectStatus(t, "working on no issue", status, http.StatusBadRequest, body)
	status, body = call(t, app, bobID, http.MethodPost, "/teams/!/issues/ENG-42/work", `{"workspaceId":"`+wsID+`"}`)
	expectStatus(t, "working on it in a team that is no id", status, http.StatusBadRequest, body)

	// Unlink a task.
	status, _ = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/tasks/"+monoflake.ID(9).String(), "")
	if status != http.StatusNoContent || f.ref.IssueID != 42 || f.ref.ID != 9 || f.ref.UserID != 2 {
		t.Errorf("unlinking: %d %+v", status, f.ref)
	}
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/tasks/!", "")
	expectStatus(t, "unlinking a task that is no id", status, http.StatusBadRequest, body)

	// History.
	status, body = call(t, app, bobID, http.MethodGet, issues+"/ENG-42/history?limit=2&cursor="+monoflake.ID(1).String(), "")
	expectStatus(t, "reading the history", status, http.StatusOK, body)
	if f.ref.Key != "ENG" || f.ref.Limit != 2 || f.ref.Cursor != 1 {
		t.Errorf("history asked for %+v", f.ref)
	}
	acts := body["activities"].([]any)
	first, second := acts[0].(map[string]any), acts[1].(map[string]any)
	if body["nextCursor"] != monoflake.ID(3).String() || first["action"] != "statusChanged" || first["from"] != "backlog" || first["fromId"] != nil ||
		second["toId"] != monoflake.ID(9).String() || second["taskTitle"] != "Ship" || second["workspace"] != "Backend" || second["byWorkspaceId"] != wsID {
		t.Errorf("the history is %v", body)
	}
	for _, bad := range []string{"?limit=0", "?limit=x", "?cursor=!"} {
		status, body = call(t, app, bobID, http.MethodGet, issues+"/ENG-42/history"+bad, "")
		expectStatus(t, "history with "+bad, status, http.StatusBadRequest, body)
	}

	// A refusal answers as a team's does.
	f.err = &entity.TeamError{Kind: entity.TeamConflict, Message: "ENG-42 already has an open task in Ada's agentrq-code"}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/ENG-42/work", `{"workspaceId":"`+wsID+`"}`)
	if status != http.StatusConflict || errorMessage(body) != "ENG-42 already has an open task in Ada's agentrq-code" {
		t.Errorf("a refused work answered %d %v", status, body)
	}
	f.err = entity.ErrNotFound
	status, body = call(t, app, bobID, http.MethodGet, issues+"/ENG-42", "")
	expectStatus(t, "an issue not found", status, http.StatusNotFound, body)
	status, body = call(t, app, bobID, http.MethodPost, issues, `{"title":"t"}`)
	expectStatus(t, "a creation refused", status, http.StatusNotFound, body)
	f.err = &entity.TeamVersionError{Version: 4, Of: "issue"}
	status, body = call(t, app, bobID, http.MethodPatch, issues+"/"+id42, `{"version":3,"title":"t"}`)
	if status != http.StatusConflict || body["version"] != float64(4) {
		t.Errorf("a stale update answered %d %v", status, body)
	}
}

func TestIssueLinkRoutes(t *testing.T) {
	f := &fakeIssues{}
	app := issueApp(f)
	bobID := monoflake.ID(2).String()
	issues := "/teams/" + monoflake.ID(7).String() + "/issues"
	id42 := monoflake.ID(42).String()

	// The detail and the history carry them.
	status, body := call(t, app, bobID, http.MethodGet, issues+"/ENG-42", "")
	expectStatus(t, "reading the issue", status, http.StatusOK, body)
	links := body["links"].([]any)
	l := links[0].(map[string]any)
	if len(links) != 1 || l["kind"] != "pullRequest" || l["provider"] != "github" || l["source"] != "auto" || l["fromTaskTitle"] != "Ship" ||
		l["workspace"] != "Backend" || l["agent"] != "claude" || l["docId"] != nil || l["fromTaskId"] != monoflake.ID(9).String() {
		t.Errorf("the links are %v", links)
	}
	status, body = call(t, app, bobID, http.MethodGet, issues+"/ENG-42/history", "")
	expectStatus(t, "reading the history", status, http.StatusOK, body)
	third := body["activities"].([]any)[2].(map[string]any)
	if third["action"] != "linkAdded" || third["linkId"] != monoflake.ID(77).String() || third["linkKind"] != "pullRequest" ||
		third["linkTitle"] != "r#12" || third["linkUrl"] != "https://github.com/o/r/pull/12" {
		t.Errorf("the link's history is %v", third)
	}

	// Add.
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/links", `{"url":" https://github.com/o/r/pull/12 ","title":"Fix"}`)
	expectStatus(t, "adding a link", status, http.StatusCreated, body)
	if f.link.Ref.IssueID != 42 || f.link.Ref.UserID != 2 || f.link.Ref.TeamID != 7 || f.link.URL != "https://github.com/o/r/pull/12" ||
		f.link.Title != "Fix" || body["id"] != monoflake.ID(77).String() {
		t.Errorf("added %+v, answered %v", f.link, body)
	}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/links", `{"docId":"`+monoflake.ID(70).String()+`"}`)
	expectStatus(t, "adding a doc", status, http.StatusCreated, body)
	if f.link.DocID != 70 {
		t.Errorf("added %+v", f.link)
	}
	for what, path := range map[string]string{
		"not JSON":             issues + "/" + id42 + "/links",
		"a doc that is no id":  issues + "/" + id42 + "/links",
		"by its identifier":    issues + "/ENG-42/links",
		"in a team that is no": "/teams/!/issues/" + id42 + "/links",
	} {
		b := `{"url":"https://x.io"}`
		switch what {
		case "not JSON":
			b = `[`
		case "a doc that is no id":
			b = `{"docId":"!"}`
		}
		status, body = call(t, app, bobID, http.MethodPost, path, b)
		expectStatus(t, "adding "+what, status, http.StatusBadRequest, body)
	}

	// Remove.
	status, _ = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/links/"+monoflake.ID(77).String(), "")
	if status != http.StatusNoContent || f.ref.IssueID != 42 || f.ref.ID != 77 || f.ref.UserID != 2 {
		t.Errorf("removing: %d %+v", status, f.ref)
	}
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/links/!", "")
	expectStatus(t, "removing a link that is no id", status, http.StatusBadRequest, body)

	// Refusals answer as a team's do.
	f.err = &entity.TeamError{Kind: entity.TeamConflict, Message: "the issue has this link already"}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/links", `{"url":"https://x.io"}`)
	if status != http.StatusConflict || errorMessage(body) != "the issue has this link already" {
		t.Errorf("a link again answered %d %v", status, body)
	}
	f.err = entity.ErrNotFound
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/links/"+monoflake.ID(77).String(), "")
	expectStatus(t, "removing a link not found", status, http.StatusNotFound, body)
}

func TestIssueBlockerRoutes(t *testing.T) {
	f := &fakeIssues{}
	app := issueApp(f)
	bobID := monoflake.ID(2).String()
	issues := "/teams/" + monoflake.ID(7).String() + "/issues"
	id42, id40 := monoflake.ID(42).String(), monoflake.ID(40).String()

	// The detail carries both directions; the work answer its open blockers.
	status, body := call(t, app, bobID, http.MethodGet, issues+"/ENG-42", "")
	expectStatus(t, "reading the issue", status, http.StatusOK, body)
	by := body["blockedBy"].([]any)
	first := by[0].(map[string]any)
	if len(by) != 2 || first["id"] != id40 || first["identifier"] != "ENG-40" || first["title"] != "Auth" || first["status"] != "ongoing" ||
		first["projectId"] != monoflake.ID(500).String() || body["blocks"].([]any)[0].(map[string]any)["identifier"] != "ENG-44" {
		t.Errorf("the detail is %v", body)
	}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/ENG-42/work", `{"workspaceId":"`+monoflake.ID(100).String()+`"}`)
	expectStatus(t, "working on it", status, http.StatusCreated, body)
	if open := body["openBlockers"].([]any); len(open) != 1 || open[0].(map[string]any)["identifier"] != "ENG-40" {
		t.Errorf("the open blockers are %v", body["openBlockers"])
	}

	// Add, by id or identifier.
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/blockers", `{"blockerId":" `+id40+` "}`)
	expectStatus(t, "adding a blocker", status, http.StatusCreated, body)
	if b := f.blocker; b.Ref.IssueID != 42 || b.Ref.UserID != 2 || b.Ref.TeamID != 7 || b.Blocker.IssueID != 40 {
		t.Errorf("added %+v", b)
	}
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/blockers", `{"blockerId":"eng-40"}`)
	expectStatus(t, "adding a blocker by identifier", status, http.StatusCreated, body)
	if b := f.blocker.Blocker; b.Key != "ENG" || b.Number != 40 {
		t.Errorf("added %+v", b)
	}
	for what, c := range map[string]struct{ path, body string }{
		"not JSON":               {issues + "/" + id42 + "/blockers", `[`},
		"no blocker":             {issues + "/" + id42 + "/blockers", `{}`},
		"a blocker that is none": {issues + "/" + id42 + "/blockers", `{"blockerId":"!"}`},
		"by its identifier":      {issues + "/ENG-42/blockers", `{"blockerId":"` + id40 + `"}`},
		"in a team that is no":   {"/teams/!/issues/" + id42 + "/blockers", `{"blockerId":"` + id40 + `"}`},
	} {
		status, body = call(t, app, bobID, http.MethodPost, c.path, c.body)
		expectStatus(t, "adding "+what, status, http.StatusBadRequest, body)
	}

	// Remove.
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/blockers/"+id40, "")
	expectStatus(t, "removing a blocker", status, http.StatusOK, body)
	if b := f.blocker; b.Ref.IssueID != 42 || b.Blocker.IssueID != 40 || body["issue"].(map[string]any)["identifier"] != "ENG-42" {
		t.Errorf("removed %+v, answered %v", b, body)
	}
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/blockers/!", "")
	expectStatus(t, "removing a blocker that is none", status, http.StatusBadRequest, body)

	// A loop is refused naming its path, and is no error of the server's:
	// nothing is logged.
	f.err = &projectentity.IssueCycleError{Message: "ENG-40 already waits on ENG-42, so ENG-42 can't wait on ENG-40", Path: []string{"ENG-40", "ENG-42"}}
	var logged bytes.Buffer
	oldLogger := zlog.Logger
	zlog.Logger = zerolog.New(&logged)
	status, body = call(t, app, bobID, http.MethodPost, issues+"/"+id42+"/blockers", `{"blockerId":"`+id40+`"}`)
	zlog.Logger = oldLogger
	if logged.Len() != 0 {
		t.Errorf("a loop logged %s", logged.String())
	}
	e, _ := body["error"].(map[string]any)
	if status != http.StatusUnprocessableEntity || e["code"] != "cycle" || e["message"] != f.err.Error() || len(e["path"].([]any)) != 2 {
		t.Errorf("a loop answered %d %v", status, body)
	}
	f.err = entity.ErrNotFound
	status, body = call(t, app, bobID, http.MethodDelete, issues+"/"+id42+"/blockers/"+id40, "")
	expectStatus(t, "removing a blocker not found", status, http.StatusNotFound, body)
}

func TestIssueSearchBlockedQuery(t *testing.T) {
	f := &fakeIssues{}
	app := issueApp(f)
	issues := "/teams/" + monoflake.ID(7).String() + "/issues"
	for q, want := range map[string]string{"": "<nil>", "?blocked=true": "true", "?blocked=false": "false"} {
		status, body := call(t, app, monoflake.ID(2).String(), http.MethodGet, issues+q, "")
		expectStatus(t, "searching "+q, status, http.StatusOK, body)
		got := "<nil>"
		if f.search.Blocked != nil {
			got = fmt.Sprint(*f.search.Blocked)
		}
		if got != want {
			t.Errorf("%q asked for blocked %s", q, got)
		}
	}
	status, body := call(t, app, monoflake.ID(2).String(), http.MethodGet, issues+"?blocked=yes", "")
	expectStatus(t, "searching blocked=yes", status, http.StatusBadRequest, body)
	// A row always carries openBlockers, [] when it waits on no open issue.
	status, body = call(t, app, monoflake.ID(2).String(), http.MethodGet, issues, "")
	expectStatus(t, "searching", status, http.StatusOK, body)
	if row := body["issues"].([]any)[0].(map[string]any); fmt.Sprint(row["openBlockers"]) != "[]" || row["blockedByOpen"] != float64(0) {
		t.Errorf("a row blocked by none: %v %v", row["openBlockers"], row["blockedByOpen"])
	}
	iss := eng42()
	iss.BlockedByOpen, iss.OpenBlockers = 4, []string{"ENG-3", "ENG-4", "ENG-5"}
	if v := projectmapper.FromIssueEntityToView(iss); v.BlockedByOpen != 4 || strings.Join(v.OpenBlockers, ",") != "ENG-3,ENG-4,ENG-5" {
		t.Errorf("a row blocked by four: %+v", v)
	}
}
