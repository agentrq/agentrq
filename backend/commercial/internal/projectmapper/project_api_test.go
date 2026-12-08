// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestProjectStatusesFromTheQuery(t *testing.T) {
	for q, want := range map[string]string{
		"":                     "[]",
		"all":                  "[]",
		"active":               "[backlog notstarted ongoing blocked]",
		"archived":             "[archived]",
		" ongoing , completed": "[ongoing completed]",
	} {
		got, ok := FromQueryToProjectStatusesEntity(q)
		if !ok || fmt.Sprint(got) != want {
			t.Errorf("%q: %v %v, want %s", q, got, ok, want)
		}
	}
	if _, ok := FromQueryToProjectStatusesEntity("ongoing,done"); ok {
		t.Error("an unknown status was read")
	}
}

func TestProjectSearchFromTheQuery(t *testing.T) {
	q := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	rq := FromHTTPRequestToSearchProjectsRequestEntity(q(map[string]string{"q": "api", "status": "active", "limit": "5", "cursor": "00000000007"}), 1, 2)
	if rq == nil || rq.UserID != 1 || rq.TeamID != 2 || rq.Q != "api" || len(rq.Statuses) != 4 || rq.Limit != 5 || rq.Cursor != 7 {
		t.Errorf("a full search: %+v", rq)
	}
	if rq := FromHTTPRequestToSearchProjectsRequestEntity(q(nil), 1, 2); rq == nil || rq.Limit != 0 || rq.Cursor != 0 {
		t.Errorf("an empty search: %+v", rq)
	}
	for _, bad := range []map[string]string{{"status": "x"}, {"limit": "0"}, {"limit": "a"}, {"cursor": "!"}} {
		if rq := FromHTTPRequestToSearchProjectsRequestEntity(q(bad), 1, 2); rq != nil {
			t.Errorf("%v was read as %+v", bad, rq)
		}
	}
}

func TestProjectRequestsToFields(t *testing.T) {
	var rq projectview.ProjectRequest
	if !FromHTTPRequestToProjectRequestView([]byte(`{"name":"P","leadUserId":"00000000002","sortOrder":1.5}`), &rq) || FromHTTPRequestToProjectRequestView([]byte(`[`), &rq) {
		t.Fatal("bodies read wrong")
	}
	f := FromProjectRequestViewToProjectFieldsEntity(rq)
	if f == nil || *f.Name != "P" || *f.LeadUserID != 2 || *f.SortOrder != 1.5 || f.Summary != nil {
		t.Errorf("fields %+v", f)
	}
	clear := ""
	if f := FromProjectRequestViewToProjectFieldsEntity(projectview.ProjectRequest{LeadUserID: &clear}); f == nil || *f.LeadUserID != 0 {
		t.Errorf("a cleared lead: %+v", f)
	}
	bad := "!"
	if f := FromProjectRequestViewToProjectFieldsEntity(projectview.ProjectRequest{LeadUserID: &bad}); f != nil {
		t.Errorf("a lead that is no id: %+v", f)
	}
	name := "m"
	if m := FromMilestoneRequestViewToMilestoneFieldsEntity(projectview.MilestoneRequest{Name: &name}); *m.Name != "m" || m.TargetDate != nil {
		t.Errorf("milestone fields %+v", m)
	}
	ref := projectentity.ProjectRef{UserID: 1, TeamID: 2, ProjectID: 3}
	if l := FromProjectLinkRequestViewToAddProjectLinkRequestEntity(projectview.ProjectLinkRequest{URL: " https://x.io ", Title: "t"}, ref); l == nil || l.URL != "https://x.io" || l.Title != "t" || l.Ref != ref {
		t.Errorf("a URL link: %+v", l)
	}
	if l := FromProjectLinkRequestViewToAddProjectLinkRequestEntity(projectview.ProjectLinkRequest{DocID: "00000000007"}, ref); l == nil || l.DocID != 7 {
		t.Errorf("a doc link: %+v", l)
	}
	if l := FromProjectLinkRequestViewToAddProjectLinkRequestEntity(projectview.ProjectLinkRequest{DocID: "!"}, ref); l != nil {
		t.Errorf("a doc that is no id: %+v", l)
	}
}

func TestProjectEntitiesRender(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	owner := entity.TeamOwner{UserID: 2, Name: "Bob", Picture: "b"}
	p := projectentity.Project{ID: 1, TeamID: 10, Name: "P", Summary: "s", Description: "d", Icon: "i", Color: projectentity.ProjectColorSky,
		Status: projectentity.ProjectStatusOngoing, Priority: projectentity.IssuePriorityHigh, Lead: &owner, StartDate: "2027-01-04",
		SortOrder: 2, CreatedBy: owner, CreatedByWorkspaceID: 100, Version: 3, CreatedAt: at, UpdatedAt: at}
	project := `{"id":"00000000001","teamId":"0000000000A","name":"P","summary":"s","description":"d","icon":"i","color":"sky",` +
		`"status":"ongoing","priority":"high","lead":{"userId":"00000000002","name":"Bob","picture":"b"},"startDate":"2027-01-04",` +
		`"targetDate":"","sortOrder":2,"createdBy":{"userId":"00000000002","name":"Bob","picture":"b"},"createdByWorkspaceId":"0000000001c",` +
		`"version":3,"counts":{},"progress":{"completed":0,"total":0,"rejected":0},"working":{"people":[],"total":0},"createdAt":"2026-12-01T09:00:00Z","updatedAt":"2026-12-01T09:00:00Z"}`
	d := projectentity.ProjectDetail{Project: projectentity.Project{ID: 1, TeamID: 10, CreatedBy: owner, CreatedAt: at, UpdatedAt: at},
		Milestones: []projectentity.ProjectMilestone{{ID: 4, ProjectID: 1, Name: "Beta", TargetDate: "2027-01-20", SortOrder: 1, Version: 1, CreatedAt: at, UpdatedAt: at}},
		Links: []projectentity.ProjectLink{
			{ID: 5, ProjectID: 1, Kind: projectentity.LinkKindPano, Provider: projectentity.LinkProviderAgentRQ, DocID: 7, Title: "plan", AddedBy: owner, CreatedAt: at},
			{ID: 6, ProjectID: 1, Kind: projectentity.LinkKindRun, Provider: projectentity.LinkProviderGitHub, URL: "https://x.io", Title: "run", AddedBy: owner, ByWorkspaceID: 100, CreatedAt: at},
		},
		Workspaces:  []projectentity.ProjectWorkspace{{ProjectID: 1, WorkspaceID: 100, Name: "backend", TeamWorkspaceID: 50, SharedName: "Backend", Owner: owner, CreatedAt: at}},
		Caps:        projectentity.ProjectCaps{MaxMilestones: 1, MaxLinks: 2, MaxWorkspaces: 3, MaxIssues: 4, MaxLinksPerIssue: 5, MaxBlockersPerIssue: 6},
		TeamVersion: 9,
	}
	detail := `{"project":{"id":"00000000001","teamId":"0000000000A","name":"","summary":"","icon":"","color":"gray","status":"unknown",` +
		`"priority":"none","lead":null,"startDate":"","targetDate":"","sortOrder":0,"createdBy":{"userId":"00000000002","name":"Bob","picture":"b"},` +
		`"version":0,"counts":{},"progress":{"completed":0,"total":0,"rejected":0},"working":{"people":[],"total":0},"createdAt":"2026-12-01T09:00:00Z","updatedAt":"2026-12-01T09:00:00Z"},` +
		`"milestones":[{"id":"00000000004","projectId":"00000000001","name":"Beta","description":"","targetDate":"2027-01-20","sortOrder":1,"version":1,` +
		`"createdAt":"2026-12-01T09:00:00Z","updatedAt":"2026-12-01T09:00:00Z"}],` +
		`"links":[{"id":"00000000005","projectId":"00000000001","kind":"pano","provider":"agentrq","docId":"00000000007","title":"plan",` +
		`"addedBy":{"userId":"00000000002","name":"Bob","picture":"b"},"createdAt":"2026-12-01T09:00:00Z"},` +
		`{"id":"00000000006","projectId":"00000000001","kind":"run","provider":"github","url":"https://x.io","title":"run",` +
		`"addedBy":{"userId":"00000000002","name":"Bob","picture":"b"},"byWorkspaceId":"0000000001c","createdAt":"2026-12-01T09:00:00Z"}],` +
		`"workspaces":[{"projectId":"00000000001","workspaceId":"0000000001c","name":"backend","teamWorkspaceId":"0000000000o","sharedName":"Backend",` +
		`"owner":{"userId":"00000000002","name":"Bob","picture":"b"},"createdAt":"2026-12-01T09:00:00Z"}],` +
		`"caps":{"maxMilestones":1,"maxLinks":2,"maxWorkspaces":3,"maxIssues":4,"maxLinksPerIssue":5,"maxBlockersPerIssue":6},"teamVersion":9}`
	for name, c := range map[string]struct{ got, want string }{
		"a project": {string(FromProjectEntityToHTTPResponse(p)), project},
		"a detail":  {string(FromProjectDetailEntityToHTTPResponse(d)), detail},
		"a page": {string(FromProjectPageEntityToHTTPResponse(projectentity.ProjectPage{NextCursor: 1,
			Caps: projectentity.ProjectTeamCaps{MaxProjects: 5, MaxActiveProjects: 2, ProjectCount: 1, ActiveProjectCount: 1}})),
			`{"projects":[],"nextCursor":"00000000001","caps":{"maxProjects":5,"maxActiveProjects":2,"projectCount":1,"activeProjectCount":1}}`},
		"a milestone": {string(FromProjectMilestoneEntityToHTTPResponse(d.Milestones[0])), detail[strings.Index(detail, `"milestones":[`)+14 : strings.Index(detail, `],"links"`)]},
		"a link":      {string(FromProjectLinkEntityToHTTPResponse(d.Links[0])), detail[strings.Index(detail, `"links":[`)+9 : strings.Index(detail, `,{"id":"00000000006"`)]},
		"a workspace": {string(FromProjectWorkspaceEntityToHTTPResponse(d.Workspaces[0])), detail[strings.Index(detail, `"workspaces":[`)+14 : strings.Index(detail, `],"caps"`)]},
	} {
		if c.got != c.want {
			t.Errorf("%s rendered\n %s\nwant\n %s", name, c.got, c.want)
		}
	}
}

// A project renders its issues' counts, its progress and the people
// working on it.
func TestProjectRendersItsIssues(t *testing.T) {
	v := FromProjectEntityToView(projectentity.Project{ID: 5,
		Counts:   map[projectentity.IssueStatus]int64{projectentity.IssueStatusCompleted: 2},
		Progress: projectentity.ProjectProgress{Completed: 2, Total: 5, Rejected: 1},
		Working:  projectentity.ProjectPeople{People: []entity.TeamOwner{{UserID: 7, Name: "Bob"}}, Total: 4}})
	if v.Counts["completed"] != 2 || v.Progress != (projectview.ProjectProgress{Completed: 2, Total: 5, Rejected: 1}) {
		t.Errorf("counts %v, progress %+v", v.Counts, v.Progress)
	}
	if v.Working.Total != 4 || len(v.Working.People) != 1 || v.Working.People[0].Name != "Bob" || v.Working.People[0].UserID == "" {
		t.Errorf("working %+v", v.Working)
	}
}

func TestWorkspaceProjectsAsTheAgentReadsThem(t *testing.T) {
	got := string(FromWorkspaceProjectEntitiesToHTTPResponse([]projectentity.WorkspaceProject{
		{Project: projectentity.Project{ID: 5, Name: "Launch", Status: projectentity.ProjectStatusOngoing}, TeamKey: "ENG",
			Milestones: []projectentity.ProjectMilestone{{ID: 6, Name: "Beta", TargetDate: "2027-01-07"}}},
		{Project: projectentity.Project{ID: 7, Name: "Site", Status: projectentity.ProjectStatusBlocked}, TeamKey: "WEB"},
	}))
	want := `[{"id":"00000000005","name":"Launch","teamKey":"ENG","status":"ongoing","milestones":[{"id":"00000000006","name":"Beta","targetDate":"2027-01-07"}]},` +
		`{"id":"00000000007","name":"Site","teamKey":"WEB","status":"blocked","milestones":[]}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
