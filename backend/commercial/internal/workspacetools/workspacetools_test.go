// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package workspacetools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The workspace's project and issue tools on the real controllers and a
// real repository. Alice owns every workspace but docs. core (ENG) has
// Launch and an archived project, both on backend, and Other, on docs only;
// web (WEB) has Site; ops (OPS) is Carol's alone.
const (
	wpAlice = int64(11)
	wpBob   = int64(12)
	wpCarol = int64(13)

	wpCore = int64(1)
	wpWeb  = int64(2)
	wpOps  = int64(3)
	wpNew  = int64(4) // Alice's, no issue key yet

	wpBackend = int64(22) // shared with core, on Launch and Old
	wpDocs    = int64(23) // Bob's, shared with core, on Other
	wpFork    = int64(24) // a fork of backend
	wpHidden  = int64(25) // shared with core with its tasks held back, on Launch
	wpLone    = int64(26) // shared with no team
	wpBoth    = int64(27) // shared with core and web, on Launch and Site
	wpBare    = int64(28) // shared with core, on no project
	wpOldOnly = int64(29) // shared with core, on Old only
	wpFresh   = int64(30) // shared with the keyless team

	wpLaunch = int64(31)
	wpOld    = int64(32) // archived
	wpOpsP   = int64(33)
	wpOther  = int64(34)
	wpSite   = int64(35)
)

var wpT0 = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

type wpConn struct{ db *gorm.DB }

func (c wpConn) Conn(context.Context) *gorm.DB { return c.db }
func (c wpConn) Close(context.Context)         {}

type wpSequence struct{ n atomic.Int64 }

func (s *wpSequence) NextID() int64 { return 1000 + s.n.Add(1) }

type wpLimiter struct{ projects, issues int }

func (l *wpLimiter) AllowProject(int64) bool { l.projects--; return l.projects >= 0 }
func (l *wpLimiter) AllowIssue(int64) bool   { l.issues--; return l.issues >= 0 }

// wpShares lists shares and teams from the repository, as the team
// controller does; err fails both.
type wpShares struct {
	repo base.Repository
	err  error
}

func (s *wpShares) ListShares(ctx context.Context, userID, workspaceID int64) ([]entity.WorkspaceShare, error) {
	if s.err != nil {
		return nil, s.err
	}
	rows, err := s.repo.ListWorkspaceShares(ctx, workspaceID, userID)
	out := make([]entity.WorkspaceShare, len(rows))
	for i, r := range rows {
		out[i] = entity.WorkspaceShare{TeamID: r.TeamID, TeamName: r.TeamName, WorkspaceID: r.WorkspaceID, SharedParts: entity.SharedParts{Tasks: !r.HideTasks}}
	}
	return out, err
}

func (s *wpShares) ListTeams(ctx context.Context, userID int64) ([]entity.Team, error) {
	if s.err != nil {
		return nil, s.err
	}
	rows, err := s.repo.ListTeamsForUser(ctx, userID)
	out := make([]entity.Team, len(rows))
	for i, r := range rows {
		out[i] = entity.Team{ID: r.ID, Name: r.Name, Version: r.Version, IssueKey: r.IssueKey}
	}
	return out, err
}

type wpRig struct {
	db      *gorm.DB
	repo    bothRepos
	limiter *wpLimiter
	shares  *wpShares
	parts   TeamParts
	ids     *wpSequence
	// ongoing is the task the agent works on, as listTasks finds it.
	ongoing []entity.Task
}

func newWorkspaceProjectsRig(t *testing.T) *wpRig {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{},
		&model.TeamWorkspace{}, &model.Task{}, &model.TaskStateTransition{}, &model.Agent{}, &model.PanoDoc{}, &model.PanoDocShare{},
		&model.TeamManagementActivity{}, &projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{},
		&projectmodel.Issue{}, &projectmodel.IssueActivity{}, &projectmodel.TeamIssueCounter{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{}); err != nil {
		t.Fatal(err)
	}
	share := func(id, team, ws, user int64, hide bool) *model.WorkspaceShare {
		return &model.WorkspaceShare{ID: id, TeamID: team, WorkspaceID: ws, UserID: user, TeamWorkspaceID: 50 + id, HideTasks: hide}
	}
	on := func(id, team, p, ws, user int64) *projectmodel.ProjectWorkspace {
		return &projectmodel.ProjectWorkspace{ID: id, TeamID: team, ProjectID: p, WorkspaceID: ws, UserID: user, CreatedAt: wpT0}
	}
	for _, row := range []any{
		&model.User{ID: wpAlice, Email: "a@x.io", Name: "Alice"},
		&model.User{ID: wpBob, Email: "b@x.io", Name: "Bob"},
		&model.User{ID: wpCarol, Email: "c@x.io", Name: "Carol"},
		&model.Team{ID: wpCore, Name: "core", Version: 1, IssueKey: "ENG", CreatedAt: wpT0},
		&model.Team{ID: wpWeb, Name: "web", Version: 1, IssueKey: "WEB", CreatedAt: wpT0},
		&model.Team{ID: wpOps, Name: "ops", Version: 1, IssueKey: "OPS", CreatedAt: wpT0},
		&model.Team{ID: wpNew, Name: "new", Version: 4, CreatedAt: wpT0},
		&model.TeamMember{ID: 1, TeamID: wpCore, UserID: wpAlice},
		&model.TeamMember{ID: 2, TeamID: wpCore, UserID: wpBob},
		&model.TeamMember{ID: 3, TeamID: wpWeb, UserID: wpAlice},
		&model.TeamMember{ID: 4, TeamID: wpOps, UserID: wpCarol},
		&model.TeamMember{ID: 5, TeamID: wpNew, UserID: wpAlice},
		&model.Workspace{ID: wpBackend, UserID: wpAlice, Name: "backend"},
		&model.Workspace{ID: wpDocs, UserID: wpBob, Name: "docs"},
		&model.Workspace{ID: wpFork, UserID: wpAlice, Name: "backend-fork", ForkOfID: wpBackend},
		&model.Workspace{ID: wpHidden, UserID: wpAlice, Name: "hidden"},
		&model.Workspace{ID: wpLone, UserID: wpAlice, Name: "lone"},
		&model.Workspace{ID: wpBoth, UserID: wpAlice, Name: "both"},
		&model.Workspace{ID: wpBare, UserID: wpAlice, Name: "bare"},
		&model.Workspace{ID: wpOldOnly, UserID: wpAlice, Name: "old-only"},
		&model.Workspace{ID: wpFresh, UserID: wpAlice, Name: "fresh"},
		share(1, wpCore, wpBackend, wpAlice, false),
		share(2, wpCore, wpDocs, wpBob, false),
		share(3, wpCore, wpHidden, wpAlice, true),
		share(4, wpCore, wpBoth, wpAlice, false),
		share(5, wpWeb, wpBoth, wpAlice, false),
		share(6, wpCore, wpBare, wpAlice, false),
		share(7, wpCore, wpOldOnly, wpAlice, false),
		share(8, wpNew, wpFresh, wpAlice, false),
		&projectmodel.Project{ID: wpLaunch, TeamID: wpCore, Name: "Launch", NameKey: "launch", Status: projectmodel.ProjectStatusOngoing, Version: 1, CreatedByUserID: wpAlice, SortOrder: 1},
		&projectmodel.Project{ID: wpOld, TeamID: wpCore, Name: "Old", NameKey: "old", Status: projectmodel.ProjectStatusArchived, Version: 1, CreatedByUserID: wpAlice, SortOrder: 2},
		&projectmodel.Project{ID: wpOther, TeamID: wpCore, Name: "Other", NameKey: "other", Status: projectmodel.ProjectStatusOngoing, Version: 1, CreatedByUserID: wpBob, SortOrder: 3},
		&projectmodel.Project{ID: wpOpsP, TeamID: wpOps, Name: "Ops plan", NameKey: "ops plan", Status: projectmodel.ProjectStatusOngoing, Version: 1, CreatedByUserID: wpCarol},
		&projectmodel.Project{ID: wpSite, TeamID: wpWeb, Name: "Site", NameKey: "site", Status: projectmodel.ProjectStatusOngoing, Version: 1, CreatedByUserID: wpAlice},
		&projectmodel.ProjectMilestone{ID: 61, TeamID: wpCore, ProjectID: wpLaunch, Name: "Beta", TargetDate: ptrTime(wpT0.AddDate(0, 1, 0)), Version: 1, SortOrder: 1},
		on(71, wpCore, wpLaunch, wpBackend, wpAlice),
		on(72, wpCore, wpOld, wpBackend, wpAlice),
		on(73, wpCore, wpOther, wpDocs, wpBob),
		on(74, wpCore, wpLaunch, wpHidden, wpAlice),
		on(75, wpCore, wpLaunch, wpBoth, wpAlice),
		on(76, wpWeb, wpSite, wpBoth, wpAlice),
		on(77, wpCore, wpOld, wpOldOnly, wpAlice),
		&projectmodel.Issue{ID: 41, TeamID: wpCore, Number: 7, ProjectID: wpOld, Title: "Old login", TitleKey: "old login", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpAlice, SortOrder: 1},
		&projectmodel.Issue{ID: 42, TeamID: wpOps, Number: 1, ProjectID: wpOpsP, Title: "Ops login", TitleKey: "ops login", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpCarol, SortOrder: 1},
		&projectmodel.Issue{ID: 43, TeamID: wpCore, Number: 8, ProjectID: wpOther, Title: "Other login", TitleKey: "other login", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpBob, SortOrder: 2},
		&projectmodel.Issue{ID: 44, TeamID: wpCore, Number: 9, ProjectID: wpLaunch, Title: "Launch login", TitleKey: "launch login", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpAlice, SortOrder: 3},
		&projectmodel.Issue{ID: 45, TeamID: wpWeb, Number: 1, ProjectID: wpSite, Title: "Site login", TitleKey: "site login", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpAlice, SortOrder: 1},
		&model.Task{ID: 91, UserID: wpAlice, WorkspaceID: wpBackend, Title: "Work on ENG-9", Status: "ongoing", Assignee: "agent", IssueID: 44, CreatedAt: wpT0, UpdatedAt: wpT0},
		&projectmodel.TeamIssueCounter{TeamID: wpCore, LastNumber: 9},
		&projectmodel.TeamIssueCounter{TeamID: wpOps, LastNumber: 1},
		&projectmodel.TeamIssueCounter{TeamID: wpWeb, LastNumber: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := newRepo(wpConn{db})
	ids := &wpSequence{}
	limiter := &wpLimiter{projects: 100, issues: 100}
	shares := &wpShares{repo: repo}
	g := &wpRig{db: db, repo: repo, limiter: limiter, shares: shares, ids: ids}
	g.setCaps(project.Caps{Enabled: true, MaxProjectsPerTeam: 10, MaxActiveProjectsPerTeam: 10, MaxIssuesPerProject: 100, MaxMilestonesPerProject: 10,
		MaxLinksPerProject: 10, MaxWorkspacesPerProject: 5, MaxLinksPerIssue: 10})
	return g
}

// setCaps builds the rig's project and issue controllers with the caps of
// the admin's projects settings.
func (g *wpRig) setCaps(caps project.Caps) {
	g.parts = TeamParts{
		Projects: project.New(project.Params{Repository: g.repo, IDGen: g.ids, Limiter: g.limiter, Caps: caps, Origin: "https://agentrq.example", Now: func() time.Time { return wpT0 }}),
		Issues: issue.New(issue.Params{Repository: g.repo, IDGen: g.ids, Limiter: g.limiter, Origin: "https://agentrq.example",
			Caps: issue.Caps{Enabled: caps.Enabled, MaxIssuesPerProject: caps.MaxIssuesPerProject, MaxWorkspacesPerProject: caps.MaxWorkspacesPerProject,
				MaxLinksPerIssue: caps.MaxLinksPerIssue}, Now: func() time.Time { return wpT0 }}),
		Shares: g.shares,
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// server is workspace's server, a fork's content being its parent's, with
// the team parts given, unless parts is false.
func (g *wpRig) server(workspace int64, parts bool) *mcpctl.WorkspaceServer {
	var content int64
	if workspace == wpFork {
		content = wpBackend
	}
	ps := mcpctl.NewWorkspaceServer(
		workspace, content, monoflake.ID(wpAlice).String(), "http://localhost",
		nil, nil,
		func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
			g.db.Save(&model.Agent{ID: 77, Name: a.Name})
			a.ID = 77
			return a
		},
		func(_ context.Context, id int64) (entity.Task, error) {
			for _, t := range g.ongoing {
				if t.ID == id {
					return t, nil
				}
			}
			return entity.Task{}, entity.ErrNotFound
		},
		func(context.Context, mcpctl.ListTasksFilter) ([]entity.Task, error) { return g.ongoing, nil },
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	if parts {
		extend(ps, g.parts)
	}
	return ps
}

// extensions are the tools each test server was extended with.
var extensions sync.Map

// extend adds the project and issue tools on parts to ps.
func extend(ps *mcpctl.WorkspaceServer, parts TeamParts) {
	ext := Extension(ps, parts)
	extensions.Store(ps, ext)
	ps.Extend(ext)
}

// actionsOf are the actions of ps's tool.
func actionsOf(ps *mcpctl.WorkspaceServer, tool string) []mcpctl.ToolAction {
	ext, _ := extensions.Load(ps)
	for _, t := range ext.(mcpctl.Extension).Tools {
		if t.Name == tool {
			return t.Actions
		}
	}
	return nil
}

type wpResult struct {
	text    string
	isError bool
}

func wpCall(ps *mcpctl.WorkspaceServer, tool, action string, payload map[string]any) wpResult {
	res, _, _ := mcpctl.RunAction(context.Background(), nil, tool, actionsOf(ps, tool), action, payload)
	return wpResult{text: res.Content[0].(*mcp.TextContent).Text, isError: res.IsError}
}

func wpOK(t *testing.T, ps *mcpctl.WorkspaceServer, tool, action string, payload map[string]any) map[string]any {
	t.Helper()
	res := wpCall(ps, tool, action, payload)
	if res.isError {
		t.Fatalf("%s.%s %v: %s", tool, action, payload, res.text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.text), &out); err != nil {
		t.Fatalf("%s.%s answered %q: %v", tool, action, res.text, err)
	}
	return out
}

func wpRefused(t *testing.T, ps *mcpctl.WorkspaceServer, tool, action string, payload map[string]any, want string) {
	t.Helper()
	res := wpCall(ps, tool, action, payload)
	if !res.isError || !strings.Contains(res.text, want) {
		t.Errorf("%s.%s %v answered %q (error %v), want %q", tool, action, payload, res.text, res.isError, want)
	}
}

func wpID(id int64) string { return monoflake.ID(id).String() }

func wpIdentifiers(page map[string]any) []string {
	var out []string
	rows, _ := page["issues"].([]any)
	for _, r := range rows {
		out = append(out, r.(map[string]any)["identifier"].(string))
	}
	return out
}

// workspace get lists the projects the workspace is on that are not
// archived, with their milestones; a fork lists its parent's, and a
// workspace whose share holds its tasks back, or on none, lists nothing.
func TestWorkspaceProjects_WorkspaceGetListsTheWorkspacesOpenProjects(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	text := func(ws int64, parts bool) string {
		return wpTool(t, g.server(ws, parts), "workspace", map[string]any{"action": "get"})
	}
	got := text(wpBackend, true)
	_, list, ok := strings.Cut(got, "Projects (the project and issue tools work on these):\n")
	if !ok {
		t.Fatalf("workspace get lists no projects:\n%s", got)
	}
	var projects []map[string]any
	if err := json.Unmarshal([]byte(list), &projects); err != nil {
		t.Fatal(err)
	}
	want := `[{"id":"` + wpID(wpLaunch) + `","milestones":[{"id":"` + wpID(61) + `","name":"Beta","targetDate":"2027-01-07"}],"name":"Launch","status":"ongoing","teamKey":"ENG"}]`
	if b, _ := json.Marshal(projects); string(b) != want {
		t.Errorf("projects = %s, want %s", b, want)
	}
	if fork := text(wpFork, true); !strings.Contains(fork, `"name":"Launch"`) {
		t.Errorf("a fork lists its parent's projects; got:\n%s", fork)
	}
	for _, ws := range []int64{wpHidden, wpLone, wpOldOnly} {
		if got := text(ws, true); strings.Contains(got, "Projects") {
			t.Errorf("workspace %d lists projects:\n%s", ws, got)
		}
	}
	if got := text(wpBackend, false); strings.Contains(got, "Projects") {
		t.Errorf("a server without team parts lists projects:\n%s", got)
	}
	g.db.Exec("DROP TABLE project_workspaces")
	if got := text(wpBackend, true); strings.Contains(got, "Projects") || !strings.Contains(got, "Workspace: name") {
		t.Errorf("a failed read still answers the workspace, without projects:\n%s", got)
	}
}

// Only the workspace's own projects are reached; any other is not found,
// as for someone outside the team, by id and in every action.
func TestWorkspaceProjects_AProjectTheWorkspaceIsNotOnIsNotFound(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	got := wpOK(t, backend, "project", "get", map[string]any{"projectId": wpID(wpLaunch)})
	if got["project"].(map[string]any)["name"] != "Launch" {
		t.Errorf("get = %v", got)
	}
	wpOK(t, backend, "project", "get", map[string]any{"projectId": wpID(wpOld)}) // archived, still read
	for _, p := range []int64{wpOther, wpOpsP, wpSite, 999} {
		wpRefused(t, backend, "project", "get", map[string]any{"projectId": wpID(p)}, "not found")
		wpRefused(t, backend, "project", "update", map[string]any{"projectId": wpID(p), "version": 1, "name": "x"}, "not found")
		wpRefused(t, backend, "project", "addMilestone", map[string]any{"projectId": wpID(p), "name": "x"}, "not found")
		wpRefused(t, backend, "project", "updateMilestone", map[string]any{"projectId": wpID(p), "milestoneId": wpID(61), "version": 1}, "not found")
	}
	wpRefused(t, backend, "project", "get", map[string]any{"projectId": "!!"}, `projectId "!!" is not an id`)
	// Held back from the team, it reaches nothing, though its row is there.
	wpRefused(t, g.server(wpHidden, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "not found: this workspace is on no project and shared with no team")
	wpRefused(t, g.server(wpLone, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "not found: this workspace is on no project and shared with no team: share it")
	wpRefused(t, g.server(wpBare, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "not found: this workspace is on no project: create one")
	wpRefused(t, g.server(wpHidden, true), "issue", "get", map[string]any{"issueId": "ENG-9"}, "not found: this workspace is on no project and shared with no team")
	// A fork reaches its parent's.
	wpOK(t, g.server(wpFork, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)})
	// Unshared, the mapping row's projects are gone at once.
	g.db.Exec("DELETE FROM workspace_shares WHERE id = 1")
	wpRefused(t, backend, "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "shared with no team")
}

// A call is refused when the workspace's shares cannot be read.
func TestWorkspaceProjects_AFailedShareReadIsRefused(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	g.shares.err = errors.New("shares down")
	wpRefused(t, g.server(wpLone, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "shares down")
	wpRefused(t, g.server(wpBackend, true), "project", "create", map[string]any{"name": "x"}, "shares down")
}

// A call on a project is refused when the workspace's projects cannot be read.
func TestWorkspaceProjects_AFailedProjectsReadIsRefused(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	g.db.Exec("DROP TABLE project_workspaces")
	wpRefused(t, g.server(wpBackend, true), "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "project_workspaces")
}

// A project created here is in the team the workspace is shared with, with
// the workspace on it and its owner as lead; the change names the
// workspace.
func TestWorkspaceProjects_CreateIsInTheSharedTeamWithTheWorkspaceOnIt(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	d := wpOK(t, backend, "project", "create", map[string]any{"name": "Docs site", "status": "notstarted"})
	p := d["project"].(map[string]any)
	if p["teamId"] != wpID(wpCore) || p["lead"].(map[string]any)["userId"] != wpID(wpAlice) || p["createdByWorkspaceId"] != wpID(wpBackend) {
		t.Errorf("created %v", p)
	}
	ws := d["workspaces"].([]any)
	if len(ws) != 1 || ws[0].(map[string]any)["workspaceId"] != wpID(wpBackend) {
		t.Errorf("workspaces = %v, want backend", ws)
	}
	// It reaches what it made at once.
	wpOK(t, backend, "project", "get", map[string]any{"projectId": p["id"]})
	// A lead it names stays.
	d = wpOK(t, backend, "project", "create", map[string]any{"name": "Bob's", "leadUserId": wpID(wpBob)})
	if d["project"].(map[string]any)["lead"].(map[string]any)["userId"] != wpID(wpBob) {
		t.Errorf("lead = %v", d["project"])
	}
	wpRefused(t, backend, "project", "create", map[string]any{"name": "x", "leadUserId": "!!"}, "leadUserId is not a user id")
	// Nor is it made archived: archiving is left to people.
	var before int64
	g.db.Model(&projectmodel.Project{}).Count(&before)
	wpRefused(t, backend, "project", "create", map[string]any{"name": "Shelved", "status": "archived"}, "archiving a project is left to people")
	var after int64
	if g.db.Model(&projectmodel.Project{}).Count(&after); after != before {
		t.Errorf("an archived create made a project: %d, then %d", before, after)
	}

	// A fork's project is put on its parent, and names the fork.
	d = wpOK(t, g.server(wpFork, true), "project", "create", map[string]any{"name": "From the fork"})
	if ws := d["workspaces"].([]any); len(ws) != 1 || ws[0].(map[string]any)["workspaceId"] != wpID(wpBackend) {
		t.Errorf("a fork's project is on %v, want its parent", ws)
	}
	if d["project"].(map[string]any)["createdByWorkspaceId"] != wpID(wpFork) {
		t.Errorf("a fork's project names %v", d["project"])
	}
}

// The team is the one share with tasks visible; with two, teamId picks it,
// and a team the workspace is not shared with is not found.
func TestWorkspaceProjects_CreatePicksTheSharedTeam(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	both := g.server(wpBoth, true)
	wpRefused(t, both, "project", "create", map[string]any{"name": "x"}, "this workspace is shared with 2 teams: send teamId, one of core ("+wpID(wpCore)+"), web ("+wpID(wpWeb)+")")
	d := wpOK(t, both, "project", "create", map[string]any{"name": "Web two", "teamId": wpID(wpWeb)})
	if d["project"].(map[string]any)["teamId"] != wpID(wpWeb) {
		t.Errorf("created in %v", d["project"])
	}
	wpRefused(t, both, "project", "create", map[string]any{"name": "x", "teamId": wpID(wpOps)}, "not found")
	wpRefused(t, both, "project", "create", map[string]any{"name": "x", "teamId": "!!"}, `teamId "!!" is not an id`)
	wpRefused(t, g.server(wpBackend, true), "project", "create", map[string]any{"name": "x", "teamId": wpID(wpWeb)}, "not found")
	wpRefused(t, g.server(wpLone, true), "project", "create", map[string]any{"name": "x"}, "shared with no team with its tasks visible")
	wpRefused(t, g.server(wpHidden, true), "project", "create", map[string]any{"name": "x"}, "shared with no team with its tasks visible")
}

// The caps, the rate limit and the issue key hold as on the page.
func TestWorkspaceProjects_CreateKeepsTheLimits(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	fresh := g.server(wpFresh, true)
	wpRefused(t, fresh, "project", "create", map[string]any{"name": "First"}, "send issueKey, 3 capital letters set once for good, with teamVersion 4")
	d := wpOK(t, fresh, "project", "create", map[string]any{"name": "First", "issueKey": "NEW", "teamVersion": 4})
	if d["teamVersion"] != float64(5) {
		t.Errorf("teamVersion = %v", d["teamVersion"])
	}
	wpRefused(t, fresh, "project", "create", map[string]any{"name": "x", "issueKey": "NOPE", "teamVersion": 5}, "exactly 3 capital letters")

	g.limiter.projects = 0
	wpRefused(t, g.server(wpBackend, true), "project", "create", map[string]any{"name": "x"}, "too many projects created at once")
	g.limiter.projects = 100
	for i := 0; i < 7; i++ {
		g.db.Create(&projectmodel.Project{ID: 500 + int64(i), TeamID: wpCore, Name: "filler", NameKey: "filler", Version: 1, CreatedByUserID: wpBob})
	}
	wpRefused(t, g.server(wpBackend, true), "project", "create", map[string]any{"name": "x"}, "10")

	// A failed team list leaves the refusal as it was.
	g.shares.err = nil
	g2 := newWorkspaceProjectsRig(t)
	fresh2 := g2.server(wpFresh, true)
	calls := 0
	g2.parts.Shares = sharesFailingAfter{g2.shares, &calls}
	extend(fresh2, g2.parts)
	wpRefused(t, fresh2, "project", "create", map[string]any{"name": "First"}, "set the team's issue key first")
	if res := wpCall(fresh2, "project", "create", map[string]any{"name": "First"}); strings.Contains(res.text, "teamVersion") {
		t.Errorf("a failed team list still hinted: %s", res.text)
	}
}

// Every cap's 0 is no cap: a team past the old caps still gets a project,
// a milestone, an issue and the workspace on the project.
func TestWorkspaceProjects_ZeroCapsAreNoCaps(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	g.setCaps(project.Caps{Enabled: true})
	for i := 0; i < 12; i++ {
		g.db.Create(&projectmodel.Project{ID: 500 + int64(i), TeamID: wpCore, Name: "filler", NameKey: "filler", Version: 1, CreatedByUserID: wpBob,
			Status: projectmodel.ProjectStatusOngoing})
	}
	backend := g.server(wpBackend, true)
	p := wpOK(t, backend, "project", "create", map[string]any{"name": "Past the caps"})["project"].(map[string]any)
	m := wpOK(t, backend, "project", "addMilestone", map[string]any{"projectId": p["id"], "name": "GA"})
	if m["name"] != "GA" {
		t.Errorf("milestone = %v", m)
	}
	iss := wpOK(t, backend, "issue", "create", map[string]any{"title": "Filed", "projectId": p["id"]})["issue"].(map[string]any)
	if iss["projectId"] != p["id"] {
		t.Errorf("issue = %v", iss)
	}
	var made projectmodel.Project
	if err := g.db.Where("name = ?", "Past the caps").First(&made).Error; err != nil {
		t.Fatal(err)
	}
	if n := g.db.Where("project_id = ? AND workspace_id = ?", made.ID, wpBackend).Find(&[]projectmodel.ProjectWorkspace{}).RowsAffected; n != 1 {
		t.Errorf("the workspace is on the new project %d times", n)
	}
}

// sharesFailingAfter lists shares, but never teams.
type sharesFailingAfter struct {
	*wpShares
	calls *int
}

func (s sharesFailingAfter) ListTeams(context.Context, int64) ([]entity.Team, error) {
	*s.calls++
	return nil, errors.New("teams down")
}

// update changes the fields sent, never archives, and tells a stale write
// the version now; milestones are added and changed.
func TestWorkspaceProjects_UpdateAndMilestones(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	launch := wpID(wpLaunch)
	p := wpOK(t, backend, "project", "update", map[string]any{"projectId": launch, "version": 1, "status": "blocked", "summary": "Ship it"})
	if p["status"] != "blocked" || p["summary"] != "Ship it" || p["version"] != float64(2) {
		t.Errorf("updated %v", p)
	}
	wpRefused(t, backend, "project", "update", map[string]any{"projectId": launch, "version": 1, "name": "x"}, "(version now 2)")
	wpRefused(t, backend, "project", "update", map[string]any{"projectId": launch, "version": 2, "status": "archived"}, "archiving a project is left to people")
	wpRefused(t, backend, "project", "update", map[string]any{"projectId": launch, "version": 2, "leadUserId": "!!"}, "leadUserId is not a user id")
	wpRefused(t, backend, "project", "update", map[string]any{"projectId": launch, "version": 2, "sortOrder": 3}, "unknown field \"sortOrder\"")
	if g.db.Where("id = ? AND status = ?", wpLaunch, projectmodel.ProjectStatusArchived).Find(&[]projectmodel.Project{}).RowsAffected != 0 {
		t.Error("the project was archived")
	}

	m := wpOK(t, backend, "project", "addMilestone", map[string]any{"projectId": launch, "name": "GA", "targetDate": "2027-03-01"})
	if m["name"] != "GA" || m["targetDate"] != "2027-03-01" {
		t.Errorf("milestone = %v", m)
	}
	m = wpOK(t, backend, "project", "updateMilestone", map[string]any{"projectId": launch, "milestoneId": m["id"], "version": 1, "name": "GA 1", "sortOrder": 0.5})
	if m["name"] != "GA 1" || m["sortOrder"] != 0.5 {
		t.Errorf("milestone = %v", m)
	}
	wpRefused(t, backend, "project", "updateMilestone", map[string]any{"projectId": launch, "milestoneId": "!!", "version": 1}, `milestoneId "!!" is not an id`)
	wpRefused(t, backend, "project", "updateMilestone", map[string]any{"projectId": launch, "milestoneId": wpID(61), "version": 9, "name": "x"}, "(version now 1)")
	wpRefused(t, backend, "project", "addMilestone", map[string]any{"projectId": launch, "name": ""}, "milestone")

	// An archived project is read here, never changed or brought back.
	old := wpID(wpOld)
	wpOK(t, backend, "project", "get", map[string]any{"projectId": old})
	for _, c := range []struct {
		action  string
		payload map[string]any
	}{
		{"update", map[string]any{"projectId": old, "version": 1, "status": "ongoing"}},
		{"update", map[string]any{"projectId": old, "version": 1, "name": "Back"}},
		{"addMilestone", map[string]any{"projectId": old, "name": "Later"}},
		{"updateMilestone", map[string]any{"projectId": old, "milestoneId": wpID(61), "version": 1, "name": "x"}},
	} {
		wpRefused(t, backend, "project", c.action, c.payload, "this project is archived")
	}
	if g.db.Where("id = ? AND status = ? AND name <> ?", wpOld, projectmodel.ProjectStatusArchived, "Back").Find(&[]projectmodel.Project{}).RowsAffected != 1 {
		t.Error("the archived project changed")
	}
}

// Search reads only the workspace's open projects, an identifier included:
// another project's issue of the same team is not listed.
func TestWorkspaceIssues_SearchStaysInTheWorkspacesProjects(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	if got := wpIdentifiers(wpOK(t, backend, "issue", "search", map[string]any{"q": "login"})); !slices.Equal(got, []string{"ENG-9"}) {
		t.Errorf("search = %v, want only Launch's ENG-9", got)
	}
	for _, q := range []string{"ENG-8", "OPS-1", "WEB-1"} {
		if got := wpIdentifiers(wpOK(t, backend, "issue", "search", map[string]any{"q": q})); len(got) != 0 {
			t.Errorf("search %s = %v, want none", q, got)
		}
	}
	if got := wpIdentifiers(wpOK(t, backend, "issue", "search", map[string]any{"q": "ENG-9"})); !slices.Equal(got, []string{"ENG-9"}) {
		t.Errorf("search ENG-9 = %v", got)
	}
	if got := wpIdentifiers(wpOK(t, backend, "issue", "search", map[string]any{"projectId": wpID(wpLaunch)})); !slices.Equal(got, []string{"ENG-9"}) {
		t.Errorf("search Launch = %v", got)
	}
	wpRefused(t, backend, "issue", "search", map[string]any{"projectId": wpID(wpOld)}, "search never lists the issues of an archived project")
	wpRefused(t, backend, "issue", "search", map[string]any{"projectId": wpID(wpOther)}, "not found")
	wpRefused(t, backend, "issue", "search", map[string]any{"projectId": "!!"}, `projectId "!!" is not an id`)
	wpRefused(t, backend, "issue", "search", map[string]any{"status": "nope"}, "a filter is not valid")

	both := g.server(wpBoth, true)
	wpRefused(t, both, "issue", "search", map[string]any{"q": "login"}, "this workspace works on projects of 2 teams: send projectId, one of Launch ("+wpID(wpLaunch)+"), Site ("+wpID(wpSite)+")")
	if got := wpIdentifiers(wpOK(t, both, "issue", "search", map[string]any{"q": "WEB-1"})); !slices.Equal(got, []string{"WEB-1"}) {
		t.Errorf("both: search WEB-1 = %v", got)
	}
	if got := wpIdentifiers(wpOK(t, both, "issue", "search", map[string]any{"projectId": wpID(wpSite)})); !slices.Equal(got, []string{"WEB-1"}) {
		t.Errorf("both: search Site = %v", got)
	}

	wpRefused(t, g.server(wpOldOnly, true), "issue", "search", map[string]any{}, "every project of this workspace is archived")
	wpRefused(t, g.server(wpLone, true), "issue", "search", map[string]any{}, "shared with no team")
	wpRefused(t, g.server(wpBare, true), "issue", "search", map[string]any{}, "this workspace is on no project")
	g.db.Exec("DROP TABLE project_workspaces")
	wpRefused(t, backend, "issue", "search", map[string]any{}, "project_workspaces")
}

// get and search carry the read-only blocker fields REST gives, and search
// takes the blocked filter; a blocker in a project the workspace is not on
// keeps its identifier and status but not its title. There is no write.
func TestWorkspaceIssues_BlockersAreReadOnly(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	for _, row := range []any{
		&projectmodel.Issue{ID: 46, TeamID: wpCore, Number: 10, ProjectID: wpLaunch, Title: "Launch signup", TitleKey: "launch signup", Status: projectmodel.IssueStatusBacklog, Version: 1, CreatorUserID: wpAlice, SortOrder: 4},
		&projectmodel.IssueBlocker{IssueID: 44, BlockerID: 46, TeamID: wpCore, CreatedAt: wpT0}, // ENG-9 waits on ENG-10
		&projectmodel.IssueBlocker{IssueID: 44, BlockerID: 43, TeamID: wpCore, CreatedAt: wpT0}, // and on Other's ENG-8
	} {
		if err := g.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	backend := g.server(wpBackend, true)
	got := wpOK(t, backend, "issue", "get", map[string]any{"issueId": "ENG-9"})
	by, _ := got["blockedBy"].([]any)
	titles := map[string]any{}
	for _, b := range by {
		m := b.(map[string]any)
		titles[m["identifier"].(string)] = m["title"]
		if m["status"] != "backlog" {
			t.Errorf("blocker %v: status %v", m["identifier"], m["status"])
		}
	}
	if len(by) != 2 || titles["ENG-10"] != "Launch signup" || titles["ENG-8"] != "" {
		t.Errorf("get ENG-9 blockedBy = %v, want ENG-10 titled and ENG-8 untitled", by)
	}
	blocks := wpOK(t, backend, "issue", "get", map[string]any{"issueId": "ENG-10"})["blocks"].([]any)
	if len(blocks) != 1 || blocks[0].(map[string]any)["identifier"] != "ENG-9" || blocks[0].(map[string]any)["title"] != "Launch login" {
		t.Errorf("get ENG-10 blocks = %v", blocks)
	}

	page := wpOK(t, backend, "issue", "search", map[string]any{"blocked": true})
	if got := wpIdentifiers(page); !slices.Equal(got, []string{"ENG-9"}) {
		t.Fatalf("search blocked = %v, want ENG-9", got)
	}
	row := page["issues"].([]any)[0].(map[string]any)
	if row["blockedByOpen"] != float64(2) || !slices.Equal(row["openBlockers"].([]any), []any{"ENG-8", "ENG-10"}) {
		t.Errorf("row = blockedByOpen %v, openBlockers %v", row["blockedByOpen"], row["openBlockers"])
	}
	if got := wpIdentifiers(wpOK(t, backend, "issue", "search", map[string]any{"blocked": false})); !slices.Equal(got, []string{"ENG-10"}) {
		t.Errorf("search not blocked = %v, want ENG-10", got)
	}
	wpRefused(t, backend, "issue", "addBlocker", map[string]any{"issueId": "ENG-9", "blockerId": "ENG-10"}, "addBlocker")
}

// get reads an issue of the workspace's projects, by id or identifier, an
// archived project's included; any other is not found.
func TestWorkspaceIssues_GetReadsOnlyTheWorkspacesIssues(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	for _, ref := range []string{"ENG-9", wpID(44)} {
		if got := wpOK(t, backend, "issue", "get", map[string]any{"issueId": ref}); got["issue"].(map[string]any)["identifier"] != "ENG-9" {
			t.Errorf("get %s = %v", ref, got)
		}
	}
	wpOK(t, backend, "issue", "get", map[string]any{"issueId": "ENG-7"}) // archived project
	for _, ref := range []string{"ENG-8", wpID(43), "OPS-1", wpID(42), "WEB-1", wpID(45), "ENG-99"} {
		wpRefused(t, backend, "issue", "get", map[string]any{"issueId": ref}, "not found")
	}
	wpRefused(t, backend, "issue", "get", map[string]any{"issueId": "!!"}, "neither an issue's id nor an identifier")
	wpRefused(t, g.server(wpLone, true), "issue", "get", map[string]any{"issueId": "ENG-9"}, "shared with no team")
	// The fork reads its parent's.
	wpOK(t, g.server(wpFork, true), "issue", "get", map[string]any{"issueId": "ENG-9"})
	// A workspace in two teams finds an id in either.
	wpOK(t, g.server(wpBoth, true), "issue", "get", map[string]any{"issueId": wpID(45)})
	g.db.Exec("DROP TABLE issue_activities")
	g.db.Exec("DROP TABLE issues")
	wpRefused(t, backend, "issue", "get", map[string]any{"issueId": "ENG-9"}, "issues")
}

// Two of the workspace's teams sharing a key cannot tell an identifier's
// team: the id is asked for.
func TestWorkspaceIssues_AKeyTwoTeamsShareIsRefused(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	g.db.Exec("UPDATE teams SET issue_key = 'ENG' WHERE id = ?", wpWeb)
	both := g.server(wpBoth, true)
	wpRefused(t, both, "issue", "get", map[string]any{"issueId": "ENG-1"}, "the key ENG is used by more than one team this workspace works with")
	wpRefused(t, both, "issue", "search", map[string]any{"q": "ENG-1"}, "the key ENG is used by more than one team")
}

// create files in the project named, else the project of the task's issue,
// else the workspace's only open project.
func TestWorkspaceIssues_CreateFindsItsProject(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	d := wpOK(t, backend, "issue", "create", map[string]any{"title": "No project named"})
	iss := d["issue"].(map[string]any)
	if iss["projectId"] != wpID(wpLaunch) || iss["identifier"] != "ENG-10" {
		t.Errorf("created %v, want ENG-10 in Launch, the only open project", iss)
	}
	sub := wpOK(t, backend, "issue", "create", map[string]any{"title": "Sub", "parentId": iss["id"], "projectId": wpID(wpLaunch)})["issue"].(map[string]any)
	if sub["parentId"] != iss["id"] {
		t.Errorf("sub-issue = %v", sub)
	}
	wpRefused(t, backend, "issue", "create", map[string]any{"title": "x", "projectId": wpID(wpOther)}, "not found")
	wpRefused(t, backend, "issue", "create", map[string]any{"title": "x", "projectId": wpID(wpOld)}, "archived")
	wpRefused(t, backend, "issue", "create", map[string]any{"title": "x", "assigneeUserId": "!!"}, "are ids")

	// Two projects: the task's issue says which.
	both := g.server(wpBoth, true)
	wpRefused(t, both, "issue", "create", map[string]any{"title": "x"}, "this workspace works on 2 projects: send projectId, one of Launch")
	g.ongoing = []entity.Task{{ID: 92, Status: "ongoing", IssueID: 45}}
	if got := wpOK(t, both, "issue", "create", map[string]any{"title": "On the site"})["issue"].(map[string]any); got["projectId"] != wpID(wpSite) {
		t.Errorf("created in %v, want the task's issue's project", got["projectId"])
	}
	// A task's issue the workspace cannot read is not found.
	g.ongoing = []entity.Task{{ID: 93, Status: "ongoing", IssueID: 43}}
	wpRefused(t, both, "issue", "create", map[string]any{"title": "x"}, "not found")
	g.ongoing = []entity.Task{{ID: 94, Status: "ongoing"}}
	wpRefused(t, both, "issue", "create", map[string]any{"title": "x"}, "send projectId")

	wpRefused(t, g.server(wpOldOnly, true), "issue", "create", map[string]any{"title": "x"}, "every project of this workspace is archived")
	wpRefused(t, g.server(wpLone, true), "issue", "create", map[string]any{"title": "x"}, "shared with no team")
	wpRefused(t, g.server(wpBare, true), "issue", "create", map[string]any{"title": "x"}, "this workspace is on no project")
	g.limiter.issues = 0
	wpRefused(t, backend, "issue", "create", map[string]any{"title": "x"}, "too many")
	g.db.Exec("DROP TABLE project_workspaces")
	wpRefused(t, both, "issue", "create", map[string]any{"title": "x"}, "project_workspaces")
}

// update changes the fields sent; the status is refused while a task is
// open on the issue, and an issue never moves.
func TestWorkspaceIssues_UpdateRefusesTheStatusOfAnIssueWithAnOpenTask(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	wpRefused(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 1, "status": "completed"}, "a task is working on the issue: its status follows the task")
	got := wpOK(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 1, "priority": "high", "assigneeUserId": wpID(wpBob)})
	if got["priority"] != "high" || got["version"] != float64(2) {
		t.Errorf("updated %v", got)
	}
	wpRefused(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 1, "title": "x"}, "version now 2")
	wpRefused(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 2, "projectId": wpID(wpOld)}, `unknown field "projectId"`)
	wpRefused(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 2, "parentId": "!!"}, "are ids")
	wpRefused(t, backend, "issue", "update", map[string]any{"issueId": "ENG-8", "version": 1, "title": "x"}, "not found")
	g.db.Exec("UPDATE tasks SET status = 'completed' WHERE id = 91")
	if got := wpOK(t, backend, "issue", "update", map[string]any{"issueId": "ENG-9", "version": 2, "status": "completed"}); got["status"] != "completed" {
		t.Errorf("status = %v", got["status"])
	}
}

// A write over MCP names the workspace and the calling agent, so the
// issue's history reads "<agent> in <workspace>".
func TestWorkspaceIssues_HistoryNamesTheAgentAndTheWorkspace(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	ps := g.server(wpBackend, true)
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ps.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "issue", Arguments: map[string]any{"action": "create", "payload": map[string]any{"title": "Filed by the agent"}}})
	if err != nil || res.IsError {
		t.Fatalf("create: %v %v", err, res)
	}
	var rows []projectmodel.IssueActivity
	g.db.Joins("JOIN issues ON issues.id = issue_activities.issue_id").Where("issues.title = ?", "Filed by the agent").Find(&rows)
	if len(rows) == 0 {
		t.Fatal("no history")
	}
	for _, r := range rows {
		if r.ByWorkspaceID != wpBackend || r.AgentID != 77 || r.ActorUserID != wpAlice {
			t.Errorf("history row %+v, want Alice's agent 77 in backend", r)
		}
	}
	var p projectmodel.Project
	res, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "project", Arguments: map[string]any{"action": "create", "payload": map[string]any{"name": "Agent's"}}})
	if res.IsError {
		t.Fatalf("project create: %v", res.Content[0].(*mcp.TextContent).Text)
	}
	g.db.Where("name = ?", "Agent's").First(&p)
	if p.CreatedByWorkspaceID != wpBackend {
		t.Errorf("project created by workspace %d", p.CreatedByWorkspaceID)
	}
}

// wpListed connects to ps and answers its tools by name, and its
// instructions.
func wpListed(t *testing.T, ps *mcpctl.WorkspaceServer) (map[string]*mcp.Tool, string) {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ps.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		tools[tool.Name] = tool
	}
	return tools, cs.InitializeResult().Instructions
}

// With Projects on, the server lists project and issue, their reads marked
// read-only and the writes not, and workspace get tells of team projects.
func TestWorkspaceProjects_ToolsAreListedWithTheirHints(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	ps := g.server(wpBackend, true)
	tools, _ := wpListed(t, ps)
	for _, name := range []string{"project", "issue"} {
		tool := tools[name]
		if tool == nil {
			t.Errorf("%s is not listed", name)
			continue
		}
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint || *tool.Annotations.DestructiveHint {
			t.Errorf("%s annotations = %+v", tool.Name, tool.Annotations)
		}
	}
	if d := tools["workspace"].Description; d != WorkspaceProjectsToolDescription {
		t.Errorf("workspace description = %q", d)
	}
	if text, _ := wpHelp(ps, "workspace.get"); !strings.Contains(text, "team projects") {
		t.Errorf("help workspace.get = %q", text)
	}
	if text, _ := wpHelp(ps, ""); !strings.Contains(text, "project") || !strings.Contains(text, "issue") {
		t.Errorf("help = %q", text)
	}
	for _, a := range append(actionsOf(ps, "project"), actionsOf(ps, "issue")...) {
		if want := a.Name == "get" || a.Name == "search"; a.Reads != want {
			t.Errorf("%s reads = %v", a.Name, a.Reads)
		}
	}
}

// With Projects off the server never gets its team parts: it lists neither
// tool, and neither workspace get, its description and help, nor the
// server's instructions tell of projects, even for a workspace on one.
func TestWorkspaceProjects_ProjectsOffListsNoneOfThem(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	ps := g.server(wpBackend, false)
	tools, instructions := wpListed(t, ps)
	for _, name := range []string{"project", "issue"} {
		if tools[name] != nil {
			t.Errorf("%s is listed with Projects off", name)
		}
	}
	if tools["workspace"] == nil || tools["workspace"].Description != mcpctl.WorkspaceToolDescription {
		t.Errorf("workspace tool = %+v", tools["workspace"])
	}
	if strings.Contains(strings.ToLower(instructions), "project") || strings.Contains(strings.ToLower(instructions), "issue") {
		t.Errorf("instructions tell of projects: %q", instructions)
	}
	if text, _ := wpHelp(ps, "workspace.get"); strings.Contains(text, "project") {
		t.Errorf("help workspace.get = %q", text)
	}
	if text, _ := wpHelp(ps, ""); strings.Contains(text, "project") || strings.Contains(text, "issue") {
		t.Errorf("help = %q", text)
	}
	if text := wpTool(t, ps, "workspace", map[string]any{"action": "get"}); strings.Contains(text, "Projects") || strings.Contains(text, "Launch") {
		t.Errorf("workspace get = %q", text)
	}
}

// wpHelp is the help tool's answer on ps for topic.
func wpHelp(ps *mcpctl.WorkspaceServer, topic string) (string, bool) {
	res := wpSession(ps, "help", map[string]any{"action": topic})
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// wpTool is the text a call of ps's tool answers.
func wpTool(t *testing.T, ps *mcpctl.WorkspaceServer, tool string, args map[string]any) string {
	t.Helper()
	return wpSession(ps, tool, args).Content[0].(*mcp.TextContent).Text
}

// wpSession calls ps's tool from a client of its own.
func wpSession(ps *mcpctl.WorkspaceServer, tool string, args map[string]any) *mcp.CallToolResult {
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ps.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		panic(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		panic(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		panic(err)
	}
	return res
}

// A failed read answers its error, after access is settled.
func TestWorkspaceProjects_AFailedReadIsAnswered(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	backend := g.server(wpBackend, true)
	g.db.Exec("DROP TABLE issues")
	wpRefused(t, backend, "project", "get", map[string]any{"projectId": wpID(wpLaunch)}, "issues")
	wpRefused(t, backend, "issue", "search", map[string]any{}, "issues")
	g.db.Exec("DROP TABLE project_workspaces")
	wpRefused(t, backend, "issue", "get", map[string]any{"issueId": "ENG-9"}, "project_workspaces")
}

// growingReach answers the workspace's projects without one the first
// time, and with it after: a teammate adds the workspace to it meanwhile.
type growingReach struct {
	TeamProjects
	calls int
	added int64
}

func (g *growingReach) WorkspaceProjects(ctx context.Context, userID, workspaceID int64, milestones bool) ([]projectentity.WorkspaceProject, error) {
	out, err := g.TeamProjects.WorkspaceProjects(ctx, userID, workspaceID, milestones)
	if g.calls++; g.calls == 1 {
		out = slices.DeleteFunc(out, func(p projectentity.WorkspaceProject) bool { return p.Project.ID == g.added })
	}
	return out, err
}

// A search answers from the one list of projects it read: a project the
// workspace is put on while the call runs is not found, never a crash.
func TestWorkspaceIssues_SearchReadsTheWorkspacesProjectsOnce(t *testing.T) {
	g := newWorkspaceProjectsRig(t)
	ps := g.server(wpBackend, false)
	parts := g.parts
	parts.Projects = &growingReach{TeamProjects: g.parts.Projects, added: wpLaunch}
	extend(ps, parts)
	wpRefused(t, ps, "issue", "search", map[string]any{"projectId": wpID(wpLaunch)}, "not found")
}

// The tools and the skill say when to use them: work on an issue goes
// through its task, an issue is filed for a finding outside the task after
// a search, one per finding, and projects and milestones are made only
// when a task asks.
// builtinSkill is the built-in agentrq skill's folder, which core serves.
const builtinSkill = "../../../internal/controller/mcp/skills/agentrq/"

func TestWorkspaceProjects_TheToolsSayWhenToUseThem(t *testing.T) {
	issueMD, err := os.ReadFile(builtinSkill + "references/issue.md")
	if err != nil {
		t.Fatal(err)
	}
	projectMD, err := os.ReadFile(builtinSkill + "references/project.md")
	if err != nil {
		t.Fatal(err)
	}
	skill, err := os.ReadFile(builtinSkill + "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ where, text, says string }{
		{"the issue tool", IssueToolDescription, "through the task on it"},
		{"the issue tool", IssueToolDescription, "a finding outside your task: search for it first, and file one issue per finding"},
		{"issue.md", string(issueMD), "through the task on it"},
		{"issue.md", string(issueMD), "a finding outside your task, after a `search` finds none like it: one issue per finding"},
		{"the project tool", ProjectToolDescription, "only when your task asks for one"},
		{"project.md", string(projectMD), "only when your task asks for one"},
		{"SKILL.md", string(skill), "| `project` | Projects, if a task asks (commercial edition) |"},
		{"SKILL.md", string(skill), "| `issue` | Findings outside the task (commercial edition) |"},
	} {
		if !strings.Contains(c.text, c.says) {
			t.Errorf("%s does not say %q", c.where, c.says)
		}
	}
	for _, d := range []string{ProjectToolDescription, IssueToolDescription} {
		if len(d) >= 2048 {
			t.Errorf("a description is %d bytes, over 2 KB: %q", len(d), d)
		}
	}
}
