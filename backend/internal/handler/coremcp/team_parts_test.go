// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/issue"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/controller/project"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The project and issue tools on the real controllers and a real
// repository: Alice is in core (ENG) and web (WEB), Bob only in core, and
// Carol alone in ops, which uses ENG too.
const (
	tpAlice = int64(11)
	tpBob   = int64(12)
	tpCarol = int64(13)

	tpCore = int64(1)
	tpWeb  = int64(2)
	tpOps  = int64(3)

	tpSupervisor = int64(21) // Alice's supervisor workspace
	tpBackend    = int64(22) // Alice's, shared with core with its tasks
	tpDocs       = int64(23) // Bob's, shared with core

	tpLaunch   = int64(31) // core's
	tpArchived = int64(32) // core's, archived
	tpOpsPlan  = int64(33) // ops'
)

var tpT0 = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

type tpConn struct{ db *gorm.DB }

func (c tpConn) Conn(context.Context) *gorm.DB { return c.db }
func (c tpConn) Close(context.Context)         {}

type tpSequence struct{ n atomic.Int64 }

func (s *tpSequence) NextID() int64 { return 1000 + s.n.Add(1) }

// tpLimiter lets n creations through, of projects and issues each.
type tpLimiter struct{ projects, issues int }

func (l *tpLimiter) AllowProject(int64) bool { l.projects--; return l.projects >= 0 }
func (l *tpLimiter) AllowIssue(int64) bool   { l.issues--; return l.issues >= 0 }

// tpTasks creates a task on an issue as crud does, through the repository.
type tpTasks struct {
	repo base.Repository
	ids  *tpSequence
	got  entity.CreateTaskRequest
}

func (s *tpTasks) CreateTask(ctx context.Context, rq entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	s.got = rq
	m := model.Task{ID: s.ids.NextID(), UserID: monoflake.IDFromBase62(rq.UserID).Int64(), WorkspaceID: rq.Task.WorkspaceID,
		Title: rq.Task.Title, Body: rq.Task.Body, Status: rq.Task.Status, Assignee: rq.Task.Assignee, CreatedAt: tpT0, UpdatedAt: tpT0}
	if rq.BySupervisor {
		m.CreatedByWorkspaceID = entity.GetAgentWorkspace(ctx)
	}
	res, err := s.repo.CreateIssueTask(ctx, m, base.IssueWork{TeamID: rq.Issue.TeamID, IssueID: rq.Issue.IssueID, MapID: s.ids.NextID(),
		MaxWorkspaces: rq.Issue.MaxWorkspaces, At: tpT0})
	if err != nil {
		return nil, err
	}
	rq.Issue.MappedWorkspace, rq.Issue.ProjectID = res.MappedWorkspace, res.ProjectID
	return &entity.CreateTaskResponse{Task: entity.Task{ID: res.Task.ID, WorkspaceID: res.Task.WorkspaceID, Title: res.Task.Title,
		Status: res.Task.Status, IssueID: res.Task.IssueID}}, nil
}

// tpTeams lists an account's teams from the repository, as the team
// controller does; err fails it.
type tpTeams struct {
	repo base.Repository
	err  error
}

func (t *tpTeams) ListTeams(ctx context.Context, userID int64) ([]entity.Team, error) {
	if t.err != nil {
		return nil, t.err
	}
	rows, err := t.repo.ListTeamsForUser(ctx, userID)
	out := make([]entity.Team, len(rows))
	for i, r := range rows {
		out[i] = entity.Team{ID: r.ID, Name: r.Name, Version: r.Version, IssueKey: r.IssueKey}
	}
	return out, err
}

// tpAgents is a supervisor's agent running a model, and attached as
// client when it is set.
type tpAgents struct {
	models *agentlink.ModelsSnapshot
	client *agentlink.ClientInfo
}

func (a tpAgents) IsAgentConnected(int64) bool                 { return true }
func (a tpAgents) AgentClient(int64) *agentlink.ClientInfo     { return a.client }
func (a tpAgents) AgentModels(int64) *agentlink.ModelsSnapshot { return a.models }

type tpRig struct {
	srv     *WorkspaceServer
	db      *gorm.DB
	repo    base.Repository
	limiter *tpLimiter
	teams   *tpTeams
	crud    *mockPanoCrud
	tasks   *tpTasks
}

func newTeamPartsRig(t *testing.T) *tpRig {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{},
		&model.TeamWorkspace{}, &model.Task{}, &model.TaskStateTransition{}, &model.Agent{}, &model.PanoDoc{}, &model.PanoDocShare{},
		&model.TeamManagementActivity{}, &model.Project{}, &model.ProjectMilestone{}, &model.ProjectLink{}, &model.ProjectWorkspace{},
		&model.Issue{}, &model.IssueActivity{}, &model.TeamIssueCounter{}, &model.IssueLink{}, &model.IssueBlocker{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.User{ID: tpAlice, Email: "a@x.io", Name: "Alice"},
		&model.User{ID: tpBob, Email: "b@x.io", Name: "Bob"},
		&model.User{ID: tpCarol, Email: "c@x.io", Name: "Carol"},
		&model.Team{ID: tpCore, Name: "core", Version: 1, IssueKey: "ENG", CreatedAt: tpT0},
		&model.Team{ID: tpWeb, Name: "web", Version: 1, IssueKey: "WEB", CreatedAt: tpT0},
		&model.Team{ID: tpOps, Name: "ops", Version: 1, IssueKey: "ENG", CreatedAt: tpT0},
		&model.TeamMember{ID: 1, TeamID: tpCore, UserID: tpAlice},
		&model.TeamMember{ID: 2, TeamID: tpCore, UserID: tpBob},
		&model.TeamMember{ID: 3, TeamID: tpWeb, UserID: tpAlice},
		&model.TeamMember{ID: 4, TeamID: tpOps, UserID: tpCarol},
		&model.Workspace{ID: tpSupervisor, UserID: tpAlice, Name: "supervisor"},
		&model.Workspace{ID: tpBackend, UserID: tpAlice, Name: "backend"},
		&model.Workspace{ID: tpDocs, UserID: tpBob, Name: "docs"},
		&model.TeamWorkspace{ID: 50, TeamID: tpCore, Name: "Backend", NameKey: "backend"},
		&model.TeamWorkspace{ID: 52, TeamID: tpCore, Name: "Docs", NameKey: "docs"},
		&model.WorkspaceShare{ID: 1, TeamID: tpCore, WorkspaceID: tpBackend, UserID: tpAlice, TeamWorkspaceID: 50},
		&model.WorkspaceShare{ID: 2, TeamID: tpCore, WorkspaceID: tpDocs, UserID: tpBob, TeamWorkspaceID: 52},
		&model.Project{ID: tpLaunch, TeamID: tpCore, Name: "Launch", NameKey: "launch", Status: model.ProjectStatusOngoing, Version: 1, CreatedByUserID: tpAlice},
		&model.Project{ID: tpArchived, TeamID: tpCore, Name: "Old launch", NameKey: "old launch", Status: model.ProjectStatusArchived, Version: 1, CreatedByUserID: tpAlice},
		&model.Project{ID: tpOpsPlan, TeamID: tpOps, Name: "Ops plan", NameKey: "ops plan", Status: model.ProjectStatusOngoing, Version: 1, CreatedByUserID: tpCarol},
		&model.Issue{ID: 41, TeamID: tpCore, Number: 7, ProjectID: tpArchived, Title: "Old login", TitleKey: "old login", Status: model.IssueStatusBacklog, Version: 1, CreatorUserID: tpAlice},
		&model.Issue{ID: 42, TeamID: tpOps, Number: 1, ProjectID: tpOpsPlan, Title: "Ops login", TitleKey: "ops login", Status: model.IssueStatusBacklog, Version: 1, CreatorUserID: tpCarol},
		&model.TeamIssueCounter{TeamID: tpCore, LastNumber: 7},
		&model.TeamIssueCounter{TeamID: tpOps, LastNumber: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(tpConn{db})
	ids := &tpSequence{}
	limiter := &tpLimiter{projects: 100, issues: 100}
	caps := project.Caps{Enabled: true, MaxProjectsPerTeam: 10, MaxActiveProjectsPerTeam: 10, MaxIssuesPerProject: 100, MaxMilestonesPerProject: 10,
		MaxLinksPerProject: 10, MaxWorkspacesPerProject: 5, MaxLinksPerIssue: 10}
	tasks := &tpTasks{repo: repo, ids: ids}
	teams := &tpTeams{repo: repo}
	crud := &mockPanoCrud{workspaces: []entity.Workspace{{ID: tpBackend, Name: "backend"}, {ID: tpSupervisor, Name: "supervisor"}}}
	srv := &WorkspaceServer{projectsEnabled: true,
		crud:     crud,
		projects: project.New(project.Params{Repository: repo, IDGen: ids, Limiter: limiter, Caps: caps, Origin: "https://agentrq.example", Now: func() time.Time { return tpT0 }}),
		issues: issue.New(issue.Params{Repository: repo, Tasks: tasks, IDGen: ids, Limiter: limiter, Origin: "https://agentrq.example",
			Caps: issue.Caps{Enabled: true, MaxIssuesPerProject: 100, MaxWorkspacesPerProject: 5}, Now: func() time.Time { return tpT0 }}),
		teams: teams,
		registerAgent: func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
			db.Save(&model.Agent{ID: 77, Name: a.Name})
			a.ID = 77
			return a
		},
		agents: tpAgents{models: &agentlink.ModelsSnapshot{CurrentModel: "opus"}},
	}
	return &tpRig{srv: srv, db: db, repo: repo, limiter: limiter, teams: teams, crud: crud, tasks: tasks}
}

// as is a call made for the account id.
func as(id int64) context.Context {
	return context.WithValue(context.Background(), "user_id", monoflake.ID(id).String()) //nolint:staticcheck // the handler uses this key
}

func id62(id int64) string { return monoflake.ID(id).String() }

// call runs one action of the project or issue tool.
func (g *tpRig) call(ctx context.Context, tool, action string, payload map[string]any) callResult {
	if tool == "project" {
		return toolResult(g.srv.handleProjectTool(ctx, nil, ProjectToolParams{Action: action, Payload: payload}))
	}
	return toolResult(g.srv.handleIssueTool(ctx, nil, IssueToolParams{Action: action, Payload: payload}))
}

// ok runs an action that must succeed and decodes what it answered.
func (g *tpRig) ok(t *testing.T, ctx context.Context, tool, action string, payload map[string]any) map[string]any {
	t.Helper()
	res := g.call(ctx, tool, action, payload)
	if res.isError {
		t.Fatalf("%s.%s %v: %s", tool, action, payload, res.text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.text), &out); err != nil {
		t.Fatalf("%s.%s answered %q: %v", tool, action, res.text, err)
	}
	return out
}

// refused runs an action that must fail with a message holding want.
func (g *tpRig) refused(t *testing.T, ctx context.Context, tool, action string, payload map[string]any, want string) {
	t.Helper()
	res := g.call(ctx, tool, action, payload)
	if !res.isError || !strings.Contains(res.text, want) {
		t.Errorf("%s.%s %v answered %q (error %v), want %q", tool, action, payload, res.text, res.isError, want)
	}
}

func identifiers(page map[string]any, list string) []string {
	var out []string
	rows, _ := page[list].([]any)
	for _, r := range rows {
		row := r.(map[string]any)
		if id, ok := row["identifier"]; ok {
			out = append(out, id.(string))
		} else {
			out = append(out, row["name"].(string))
		}
	}
	return out
}

// The supervisor finds a team's issues, files one with a sub-issue, and
// starts work on it in one of the person's workspaces; the issue then
// follows that task. It is called over MCP by a client that names itself,
// so its writes record the supervisor workspace and its agent.
func TestTeamParts_SupervisorFilesAndDispatchesAnIssue(t *testing.T) {
	g := newTeamPartsRig(t)
	g.srv.server = mcp.NewServer(&mcp.Implementation{Name: "agentrq", Version: "test"}, nil)
	g.srv.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			return next(context.WithValue(ctx, "user_id", id62(tpAlice)), method, req) //nolint:staticcheck // the handler uses this key
		}
	})
	g.srv.skills = builtinSkills
	g.srv.registerTools()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := g.srv.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	call := func(tool, action string, payload map[string]any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{"action": action, "payload": payload}})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			t.Fatalf("%s.%s: %s", tool, action, text)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("%s.%s answered %q", tool, action, text)
		}
		return out
	}
	core := id62(tpCore)

	if got := identifiers(call("issue", "search", map[string]any{"teamId": core, "q": "login"}), "issues"); len(got) != 0 {
		t.Errorf("before any issue, search found %v: an archived project's issue is never listed", got)
	}
	parent := call("issue", "create", map[string]any{"teamId": core, "projectId": id62(tpLaunch), "title": "Fix login", "priority": "high"})["issue"].(map[string]any)
	child := call("issue", "create", map[string]any{"teamId": core, "projectId": id62(tpLaunch), "title": "Login redirect", "parentId": parent["id"]})["issue"].(map[string]any)
	if parent["identifier"] != "ENG-8" || child["identifier"] != "ENG-9" || child["parentId"] != parent["id"] || parent["createdByWorkspaceId"] != id62(tpSupervisor) {
		t.Fatalf("filed %v and %v", parent, child)
	}
	if got := identifiers(call("issue", "search", map[string]any{"teamId": core, "q": "login"}), "issues"); strings.Join(got, ",") != "ENG-8,ENG-9" && strings.Join(got, ",") != "ENG-9,ENG-8" {
		t.Errorf("search found %v", got)
	}
	if got := identifiers(call("issue", "search", map[string]any{"teamId": core, "parentId": parent["id"]}), "issues"); strings.Join(got, ",") != "ENG-9" {
		t.Errorf("its sub-issues: %v", got)
	}

	// Alice's backend is not on Launch yet: working on it puts it there.
	work := call("issue", "workOn", map[string]any{"issueId": "ENG-8", "workspaceId": id62(tpBackend), "chosenModel": "opus"})
	task := work["task"].(map[string]any)
	if work["mappedWorkspaceId"] != id62(tpBackend) || task["title"] != "Fix login" || g.tasks.got.Task.CreatedBy != "agent" || g.tasks.got.Task.ChosenModel != "opus" {
		t.Fatalf("work on it: %v, asked %+v", work, g.tasks.got.Task)
	}
	taskID := monoflake.IDFromBase62(task["id"].(string)).Int64()
	if _, err := g.repo.UpdateTask(ctx, model.Task{ID: taskID, Status: "ongoing", UpdatedAt: tpT0.Add(time.Minute)}, "Status"); err != nil {
		t.Fatal(err)
	}
	got := call("issue", "get", map[string]any{"issueId": "ENG-8"})["issue"].(map[string]any)
	if got["status"] != "ongoing" || got["taskId"] != task["id"] || got["assignee"].(map[string]any)["name"] != "Alice" {
		t.Errorf("the issue does not follow its task: %v", got)
	}
	hist := call("issue", "history", map[string]any{"issueId": "ENG-8"})["activities"].([]any)
	var actions []string
	for _, a := range hist {
		row := a.(map[string]any)
		actions = append(actions, fmt.Sprint(row["action"], "/", row["byWorkspaceId"], "/", row["agent"]))
	}
	sup := id62(tpSupervisor) + "/claude-code"
	want := "created/" + sup + ",assigneeChanged/" + sup + ",taskLinked/" + sup + ",statusChanged/" + sup + ",statusChanged/<nil>/<nil>"
	if strings.Join(actions, ",") != want {
		t.Errorf("history\n %s\nwant\n %s", strings.Join(actions, ","), want)
	}
	// A status set by hand while the task is open is refused.
	res, _ := cs.CallTool(ctx, &mcp.CallToolParams{Name: "issue", Arguments: map[string]any{"action": "update",
		"payload": map[string]any{"issueId": "ENG-8", "version": got["version"], "status": "completed"}}})
	if !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "follows the task") {
		t.Errorf("a status by hand: %v", res.Content[0])
	}
}

func TestTeamParts_Projects(t *testing.T) {
	g := newTeamPartsRig(t)
	alice, bob := as(tpAlice), as(tpBob)
	core := id62(tpCore)

	// Alice is in two teams: she names one, and is told which she has.
	g.refused(t, alice, "project", "search", nil, "this account is in 2 teams: send teamId, one of core ("+core+"), web ("+id62(tpWeb)+")")
	g.refused(t, alice, "project", "search", map[string]any{"teamId": "!"}, `teamId "!" is not an id`)
	// Bob is in one, which needs no naming. Archived projects are never listed.
	if got := identifiers(g.ok(t, bob, "project", "search", nil), "projects"); strings.Join(got, ",") != "Launch" {
		t.Errorf("Bob's search: %v", got)
	}
	g.refused(t, bob, "project", "search", map[string]any{"status": "archived"}, "never lists archived projects")
	g.refused(t, bob, "project", "search", map[string]any{"status": "done"}, "status names a status")
	if got := identifiers(g.ok(t, bob, "project", "search", map[string]any{"q": "laun", "status": "active", "limit": 5}), "projects"); strings.Join(got, ",") != "Launch" {
		t.Errorf("active projects: %v", got)
	}
	// Another team's project is not found, nor is a team the caller is not in.
	g.refused(t, alice, "project", "get", map[string]any{"teamId": id62(tpOps), "projectId": id62(tpOpsPlan)}, "not found")
	g.refused(t, alice, "project", "get", map[string]any{"teamId": core, "projectId": id62(tpOpsPlan)}, "not found")
	g.refused(t, alice, "project", "search", map[string]any{"teamId": id62(tpOps)}, "not found")
	g.refused(t, alice, "project", "get", map[string]any{"teamId": core, "projectId": "!"}, `projectId "!" is not an id`)
	// get still reads an archived project.
	if d := g.ok(t, bob, "project", "get", map[string]any{"projectId": id62(tpArchived)}); d["project"].(map[string]any)["status"] != "archived" {
		t.Errorf("the archived project: %v", d)
	}

	created := g.ok(t, alice, "project", "create", map[string]any{"teamId": core, "name": "Beta", "status": "notstarted", "leadUserId": id62(tpBob), "targetDate": "2027-02-01"})
	p := created["project"].(map[string]any)
	if p["name"] != "Beta" || p["lead"].(map[string]any)["name"] != "Bob" || p["createdByWorkspaceId"] != id62(tpSupervisor) {
		t.Errorf("created %v", created)
	}
	pid := p["id"].(string)
	g.refused(t, alice, "project", "create", map[string]any{"teamId": core, "name": "Gamma", "leadUserId": "!"}, "leadUserId is not a user id")
	g.refused(t, alice, "project", "create", map[string]any{"teamId": core, "name": "Gamma", "color": "green"}, "colour")
	g.refused(t, alice, "project", "create", map[string]any{"name": "Gamma"}, "send teamId")
	g.refused(t, alice, "project", "create", map[string]any{"teamId": core}, "payload needs name")

	up := g.ok(t, alice, "project", "update", map[string]any{"teamId": core, "projectId": pid, "version": 1, "status": "ongoing", "leadUserId": ""})
	if up["status"] != "ongoing" || up["lead"] != nil || up["version"] != float64(2) {
		t.Errorf("updated %v", up)
	}
	g.refused(t, alice, "project", "update", map[string]any{"teamId": core, "projectId": pid, "version": 1, "name": "x"}, "someone changed this project: reload it and try again (version now 2)")
	g.refused(t, alice, "project", "update", map[string]any{"teamId": core, "projectId": pid, "version": 2, "leadUserId": "!"}, "leadUserId is not a user id")
	g.refused(t, alice, "project", "update", map[string]any{"projectId": pid, "version": 2}, "send teamId")

	m := g.ok(t, alice, "project", "addMilestone", map[string]any{"teamId": core, "projectId": pid, "name": "Beta 1", "targetDate": "2027-01-20"})
	if m["name"] != "Beta 1" || m["targetDate"] != "2027-01-20" {
		t.Errorf("milestone %v", m)
	}
	g.refused(t, alice, "project", "addMilestone", map[string]any{"teamId": core, "projectId": pid, "name": ""}, "")
	g.refused(t, alice, "project", "addMilestone", map[string]any{"projectId": pid, "name": "x"}, "send teamId")
	m = g.ok(t, alice, "project", "updateMilestone", map[string]any{"teamId": core, "projectId": pid, "milestoneId": m["id"], "version": 1, "name": "Beta one", "sortOrder": 2.5})
	if m["name"] != "Beta one" || m["sortOrder"] != 2.5 {
		t.Errorf("milestone after %v", m)
	}
	g.refused(t, alice, "project", "updateMilestone", map[string]any{"teamId": core, "projectId": pid, "milestoneId": "!", "version": 1}, `milestoneId "!" is not an id`)
	g.refused(t, alice, "project", "updateMilestone", map[string]any{"teamId": core, "projectId": pid, "milestoneId": m["id"], "version": 1, "name": "x"}, "")
	g.refused(t, alice, "project", "updateMilestone", map[string]any{"projectId": pid, "milestoneId": m["id"], "version": 2}, "send teamId")

	l := g.ok(t, alice, "project", "addLink", map[string]any{"teamId": core, "projectId": pid, "url": "https://github.com/o/r/pull/12"})
	if l["kind"] != "pullRequest" || l["byWorkspaceId"] != id62(tpSupervisor) {
		t.Errorf("link %v", l)
	}
	g.refused(t, alice, "project", "addLink", map[string]any{"teamId": core, "projectId": pid, "url": "https://github.com/o/r/pull/12/files"}, "")
	g.refused(t, alice, "project", "addLink", map[string]any{"teamId": core, "projectId": pid, "docId": "!"}, `docId "!" is not an id`)
	g.refused(t, alice, "project", "addLink", map[string]any{"projectId": pid, "url": "https://x.io"}, "send teamId")
	if res := g.call(alice, "project", "removeLink", map[string]any{"teamId": core, "projectId": pid, "linkId": l["id"]}); res.isError || res.text != "link removed" {
		t.Errorf("remove the link: %+v", res)
	}
	g.refused(t, alice, "project", "removeLink", map[string]any{"teamId": core, "projectId": pid, "linkId": l["id"]}, "not found")
	g.refused(t, alice, "project", "removeLink", map[string]any{"teamId": core, "projectId": pid, "linkId": "!"}, `linkId "!" is not an id`)
	g.refused(t, alice, "project", "removeLink", map[string]any{"projectId": pid, "linkId": l["id"]}, "send teamId")

	d := g.ok(t, bob, "project", "get", map[string]any{"projectId": pid})
	if len(d["milestones"].([]any)) != 1 || len(d["links"].([]any)) != 0 {
		t.Errorf("the project in full: %v", d)
	}

	// Projects are created at most 10 a minute, as on the page.
	g.limiter.projects = 0
	g.refused(t, alice, "project", "create", map[string]any{"teamId": core, "name": "Delta"}, "")
	if n := len(identifiers(g.ok(t, bob, "project", "search", nil), "projects")); n != 2 {
		t.Errorf("a throttled create made a project: %d listed", n)
	}
}

func TestTeamParts_Issues(t *testing.T) {
	g := newTeamPartsRig(t)
	alice, bob := as(tpAlice), as(tpBob)
	core := id62(tpCore)

	iss := g.ok(t, bob, "issue", "create", map[string]any{"projectId": id62(tpLaunch), "title": "Fix login", "dueDate": "2027-01-15"})["issue"].(map[string]any)
	if iss["identifier"] != "ENG-8" || iss["createdByWorkspaceId"] != id62(tpSupervisor) {
		t.Fatalf("created %v", iss)
	}
	g.refused(t, bob, "issue", "create", map[string]any{"projectId": id62(tpArchived), "title": "x"}, "archived")
	g.refused(t, bob, "issue", "create", map[string]any{"projectId": "!", "title": "x"}, "are ids")
	g.refused(t, alice, "issue", "create", map[string]any{"projectId": id62(tpLaunch), "title": "x"}, "send teamId")
	g.refused(t, alice, "issue", "create", map[string]any{"teamId": id62(tpOps), "projectId": id62(tpOpsPlan), "title": "x"}, "not found")

	// An identifier finds its team by key; Alice has one ENG team so far.
	if d := g.ok(t, alice, "issue", "get", map[string]any{"issueId": "eng-8"}); d["issue"].(map[string]any)["id"] != iss["id"] {
		t.Errorf("ENG-8: %v", d)
	}
	g.refused(t, alice, "issue", "get", map[string]any{"issueId": "WEB-1"}, "not found")
	g.refused(t, alice, "issue", "get", map[string]any{"issueId": "XYZ-1"}, "not found")
	g.refused(t, alice, "issue", "get", map[string]any{"issueId": ""}, "neither an issue's id nor an identifier")
	g.refused(t, alice, "issue", "get", map[string]any{"issueId": iss["id"]}, "send teamId")
	g.ok(t, alice, "issue", "get", map[string]any{"issueId": iss["id"], "teamId": core})
	// Another team's issue is not found, by id or identifier.
	g.refused(t, bob, "issue", "get", map[string]any{"issueId": id62(42)}, "not found")
	g.refused(t, alice, "issue", "get", map[string]any{"issueId": "ENG-1", "teamId": id62(tpOps)}, "not found")
	// An archived project's issue: get reads it, search never lists it.
	g.ok(t, bob, "issue", "get", map[string]any{"issueId": "ENG-7"})
	if got := identifiers(g.ok(t, bob, "issue", "search", map[string]any{"q": "ENG-7"}), "issues"); len(got) != 0 {
		t.Errorf("search by an archived project's identifier: %v", got)
	}
	g.refused(t, bob, "issue", "search", map[string]any{"projectId": id62(tpArchived)}, "never lists the issues of an archived project")
	g.refused(t, bob, "issue", "search", map[string]any{"projectId": id62(tpOpsPlan)}, "not found")

	// Search: by identifier with no team named, by words and filters.
	if got := identifiers(g.ok(t, alice, "issue", "search", map[string]any{"q": "ENG-8"}), "issues"); strings.Join(got, ",") != "ENG-8" {
		t.Errorf("by identifier: %v", got)
	}
	if got := identifiers(g.ok(t, alice, "issue", "search", map[string]any{"q": "XYZ-8"}), "issues"); len(got) != 0 {
		t.Errorf("a key no team uses: %v", got)
	}
	page := g.ok(t, bob, "issue", "search", map[string]any{"q": "login", "projectId": id62(tpLaunch), "status": "backlog", "priority": "none",
		"assignee": "unassigned", "workedBy": "me", "parentId": "none", "limit": 5})
	if got := identifiers(page, "issues"); len(got) != 0 {
		t.Errorf("worked on by Bob: %v", got)
	}
	if got := identifiers(g.ok(t, bob, "issue", "search", map[string]any{"q": "login", "assignee": "unassigned"}), "issues"); strings.Join(got, ",") != "ENG-8" {
		t.Errorf("unassigned: %v", got)
	}
	g.refused(t, bob, "issue", "search", map[string]any{"status": "done"}, "a filter is not valid")
	g.refused(t, alice, "issue", "search", map[string]any{"q": "login"}, "send teamId")
	g.refused(t, alice, "issue", "search", map[string]any{"teamId": id62(tpOps)}, "not found")

	// Update: by identifier, the assignee a member.
	up := g.ok(t, alice, "issue", "update", map[string]any{"issueId": "ENG-8", "version": iss["version"], "assigneeUserId": id62(tpBob), "priority": "urgent"})
	if up["assignee"].(map[string]any)["name"] != "Bob" || up["priority"] != "urgent" {
		t.Errorf("updated %v", up)
	}
	g.refused(t, alice, "issue", "update", map[string]any{"issueId": "ENG-8", "version": up["version"], "assigneeUserId": id62(tpCarol)}, "not found")
	g.refused(t, alice, "issue", "update", map[string]any{"issueId": "ENG-8", "version": up["version"], "assigneeUserId": "!"}, "are ids")
	g.refused(t, alice, "issue", "update", map[string]any{"issueId": "ENG-99", "version": 1, "title": "x"}, "not found")
	g.refused(t, alice, "issue", "update", map[string]any{"issueId": "ENG-8", "version": 1, "title": "x"}, "")
	// The status by hand while no task is open.
	if up = g.ok(t, bob, "issue", "update", map[string]any{"issueId": "ENG-8", "version": up["version"], "status": "notstarted"}); up["status"] != "notstarted" {
		t.Errorf("a status by hand: %v", up)
	}

	// Work on it: in one of the person's own workspaces only.
	g.refused(t, alice, "issue", "workOn", map[string]any{"issueId": "ENG-8", "workspaceId": "!"}, `workspaceId "!" is not an id`)
	g.refused(t, alice, "issue", "workOn", map[string]any{"issueId": "ENG-99", "workspaceId": id62(tpBackend)}, "not found")
	g.refused(t, alice, "issue", "workOn", map[string]any{"issueId": "ENG-8", "workspaceId": id62(tpDocs)}, "share the workspace with the team")
	work := g.ok(t, bob, "issue", "workOn", map[string]any{"issueId": iss["id"], "workspaceId": id62(tpDocs), "assignee": "human", "allowAllCommands": true})
	if work["mappedWorkspaceId"] != id62(tpDocs) || g.tasks.got.Task.Assignee != "human" || !g.tasks.got.Task.AllowAllCommands {
		t.Errorf("work on it: %v", work)
	}
	g.refused(t, alice, "issue", "workOn", map[string]any{"issueId": "ENG-8", "workspaceId": id62(tpBackend)}, "already has an open task")

	// Links by hand; a removed one stays removed.
	l := g.ok(t, alice, "issue", "addLink", map[string]any{"issueId": "ENG-8", "url": "https://github.com/o/r/pull/12"})
	if l["kind"] != "pullRequest" || l["byWorkspaceId"] != id62(tpSupervisor) {
		t.Errorf("link %v", l)
	}
	g.refused(t, alice, "issue", "addLink", map[string]any{"issueId": "ENG-8", "url": "https://github.com/o/r/pull/12/files"}, "already")
	g.refused(t, alice, "issue", "addLink", map[string]any{"issueId": "ENG-8", "docId": "!"}, `docId "!" is not an id`)
	g.refused(t, alice, "issue", "addLink", map[string]any{"issueId": "ENG-99", "url": "https://x.io"}, "not found")
	if res := g.call(alice, "issue", "removeLink", map[string]any{"issueId": "ENG-8", "linkId": l["id"]}); res.isError || res.text != "link removed" {
		t.Errorf("remove the link: %+v", res)
	}
	g.refused(t, alice, "issue", "removeLink", map[string]any{"issueId": "ENG-8", "linkId": id62(424242)}, "not found")
	g.refused(t, alice, "issue", "removeLink", map[string]any{"issueId": "ENG-8", "linkId": "!"}, `linkId "!" is not an id`)
	g.refused(t, alice, "issue", "removeLink", map[string]any{"issueId": "ENG-99", "linkId": l["id"]}, "not found")

	// History, paged.
	h := g.ok(t, alice, "issue", "history", map[string]any{"issueId": "ENG-8", "limit": 2})
	if len(h["activities"].([]any)) != 2 || h["nextCursor"] == "" {
		t.Fatalf("history page 1: %v", h)
	}
	h = g.ok(t, alice, "issue", "history", map[string]any{"issueId": "ENG-8", "cursor": h["nextCursor"]})
	if len(h["activities"].([]any)) == 0 {
		t.Errorf("history page 2: %v", h)
	}
	g.refused(t, alice, "issue", "history", map[string]any{"issueId": "ENG-8", "cursor": "!"}, `cursor "!" is not an id`)
	g.refused(t, alice, "issue", "history", map[string]any{"issueId": "ENG-99"}, "not found")
	g.refused(t, alice, "issue", "history", map[string]any{"issueId": id62(42), "teamId": core}, "not found")

	// Two of Alice's teams use ENG: an identifier alone is refused, naming
	// both; teamId says which.
	if err := g.db.Create(&model.TeamMember{ID: 5, TeamID: tpOps, UserID: tpAlice}).Error; err != nil {
		t.Fatal(err)
	}
	both := "core (" + core + "), ops (" + id62(tpOps) + ")"
	for _, a := range []string{"get", "history"} {
		g.refused(t, alice, "issue", a, map[string]any{"issueId": "ENG-1"}, "the key ENG is used by more than one of this account's teams, "+both)
	}
	g.refused(t, alice, "issue", "search", map[string]any{"q": "ENG-1"}, both)
	g.refused(t, alice, "issue", "update", map[string]any{"issueId": "ENG-1", "version": 1}, both)
	g.refused(t, alice, "issue", "workOn", map[string]any{"issueId": "ENG-1", "workspaceId": id62(tpBackend)}, both)
	if d := g.ok(t, alice, "issue", "get", map[string]any{"issueId": "ENG-1", "teamId": id62(tpOps)}); d["issue"].(map[string]any)["title"] != "Ops login" {
		t.Errorf("ops' ENG-1: %v", d)
	}
	if got := identifiers(g.ok(t, alice, "issue", "search", map[string]any{"q": "ENG-1", "teamId": id62(tpOps)}), "issues"); strings.Join(got, ",") != "ENG-1" {
		t.Errorf("ops' ENG-1 searched: %v", got)
	}

	// Issues are created at most 10 a minute, as on the page.
	g.limiter.issues = 0
	g.refused(t, bob, "issue", "create", map[string]any{"projectId": id62(tpLaunch), "title": "One too many"}, "")
	var n int64
	g.db.Model(&model.Issue{}).Where("title = ?", "One too many").Count(&n)
	if n != 0 {
		t.Errorf("a throttled create filed an issue")
	}
}

// A read-only grant runs search, get and history, and refuses every write
// before its handler runs.
func TestTeamParts_ReadOnlyGrant(t *testing.T) {
	g := newTeamPartsRig(t)
	ro := mcpevent.WithReadOnly(as(tpBob))
	g.ok(t, ro, "project", "search", nil)
	g.ok(t, ro, "project", "get", map[string]any{"projectId": id62(tpLaunch)})
	g.ok(t, ro, "issue", "search", nil)
	g.ok(t, ro, "issue", "get", map[string]any{"issueId": "ENG-7"})
	g.ok(t, ro, "issue", "history", map[string]any{"issueId": "ENG-7"})
	g.refused(t, ro, "project", "create", map[string]any{"name": "Nope"}, "read-only")
	g.refused(t, ro, "issue", "create", map[string]any{"projectId": id62(tpLaunch), "title": "Nope"}, "read-only")
	g.refused(t, ro, "issue", "workOn", map[string]any{"issueId": "ENG-7", "workspaceId": id62(tpDocs)}, "read-only")
	var n int64
	g.db.Model(&model.Project{}).Count(&n)
	if n != 3 {
		t.Errorf("a read-only grant wrote: %d projects", n)
	}
}

// The account's teams decide what a call without teamId means.
func TestTeamParts_TeamOfACall(t *testing.T) {
	g := newTeamPartsRig(t)
	g.refused(t, as(99), "project", "search", nil, "this account is in no team")
	g.refused(t, as(99), "issue", "get", map[string]any{"issueId": "ENG-1"}, "not found")
	g.teams.err = errors.New("teams are down")
	g.refused(t, as(tpBob), "project", "search", nil, "teams are down")
	g.refused(t, as(tpBob), "issue", "search", nil, "teams are down")
	g.refused(t, as(tpBob), "issue", "get", map[string]any{"issueId": "ENG-7"}, "teams are down")
	g.refused(t, as(tpBob), "issue", "search", map[string]any{"q": "ENG-7"}, "teams are down")
}

// A server built without the team controllers says so on every action.
func TestTeamParts_UnavailableWithoutControllers(t *testing.T) {
	g := newTeamPartsRig(t)
	for _, s := range []*WorkspaceServer{{projectsEnabled: true}, {projectsEnabled: true, issues: g.srv.issues, teams: g.srv.teams}, {projectsEnabled: true, issues: g.srv.issues, projects: g.srv.projects}} {
		unavailable(t, s)
	}
}

func unavailable(t *testing.T, s *WorkspaceServer) {
	t.Helper()
	ctx := as(tpBob)
	for _, tool := range s.tools() {
		if tool.Name != "project" && tool.Name != "issue" {
			continue
		}
		for _, a := range tool.Actions {
			var payload map[string]any
			_ = json.Unmarshal([]byte(a.Example), &payload)
			res := toolResult(mcpevent.RunAction(ctx, nil, tool.Name, tool.Actions, a.Name, payload))
			if !res.isError || res.text != errNoTeamTools.Error() {
				t.Errorf("%s.%s: %+v", tool.Name, a.Name, res)
			}
		}
	}
}

// Who a write is recorded as: the supervisor workspace, the first not
// archived, and its agent when the client named itself, with the model it
// runs. A write whose workspaces cannot be read is refused.
func TestTeamParts_WritesAsTheSupervisor(t *testing.T) {
	g := newTeamPartsRig(t)
	ctx := as(tpAlice)
	named := &mcp.CallToolRequest{Session: &mcp.ServerSession{}}
	got := func(req *mcp.CallToolRequest) (int64, entity.TaskAgent) {
		c, err := g.srv.asSupervisor(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		if entity.GetOrigin(c) != entity.OriginMCP {
			t.Errorf("not an agent's write")
		}
		return entity.GetAgentWorkspace(c), entity.GetTaskAgent(c)
	}
	if ws, agent := got(nil); ws != tpSupervisor || agent.Name != "" {
		t.Errorf("no client: %d %+v", ws, agent)
	}
	if ws, agent := got(named); ws != tpSupervisor || agent.Name != "" {
		t.Errorf("a client that named nothing: %d %+v", ws, agent)
	}
	if clientName(&mcp.CallToolRequest{}) != "" {
		t.Errorf("a request without a session has a client")
	}
	if g.crud.listed.IncludeArchived {
		t.Errorf("archived workspaces are read: %+v", g.crud.listed)
	}
	g.crud.workspaces = []entity.Workspace{{ID: tpSupervisor, Name: "supervisor"}, {ID: 8, Name: "supervisor"}}
	if ws, _ := got(nil); ws != tpSupervisor {
		t.Errorf("two named supervisor: %d, want the first", ws)
	}
	g.crud.listErr = errors.New("down")
	if _, err := g.srv.asSupervisor(ctx, nil); err == nil || err.Error() != "down" {
		t.Errorf("workspaces unreadable: %v", err)
	}
	g.refused(t, ctx, "issue", "create", map[string]any{"teamId": id62(tpCore), "projectId": id62(tpLaunch), "title": "x"}, "down")
	g.crud.listErr = nil
	g.crud.workspaces = []entity.Workspace{{ID: tpBackend, Name: "backend"}, {ID: 9, Name: "supervisor", ForkOfID: tpBackend}}
	if ws, _ := got(nil); ws != 0 {
		t.Errorf("no supervisor workspace: %d", ws)
	}
}

// The agent a write names comes from the client's own name, with the
// model the supervisor's agent runs when the server knows it.
func TestTeamParts_TheSupervisorsAgent(t *testing.T) {
	g := newTeamPartsRig(t)
	g.srv.server = mcp.NewServer(&mcp.Implementation{Name: "agentrq", Version: "test"}, nil)
	var seen []entity.TaskAgent
	g.srv.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok {
				sctx, _ := g.srv.asSupervisor(as(tpAlice), call)
				seen = append(seen, entity.GetTaskAgent(sctx))
			}
			return next(ctx, method, req)
		}
	})
	g.srv.skills = builtinSkills
	g.srv.registerTools()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := g.srv.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "gemini-cli", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	help := &mcp.CallToolParams{Name: "help", Arguments: map[string]any{}}
	_, _ = cs.CallTool(ctx, help)
	// The client's own name wins over the agent attached to the supervisor.
	g.srv.agents = tpAgents{client: &agentlink.ClientInfo{Name: "claude-code"}}
	_, _ = cs.CallTool(ctx, help)
	g.srv.agents = tpAgents{}
	_, _ = cs.CallTool(ctx, help)
	g.srv.agents = nil
	_, _ = cs.CallTool(ctx, help)
	g.srv.registerAgent = nil
	_, _ = cs.CallTool(ctx, help)
	want := []entity.TaskAgent{{Name: "gemini-cli", Model: "opus", ID: 77}, {Name: "gemini-cli", ID: 77}, {Name: "gemini-cli", ID: 77},
		{Name: "gemini-cli", ID: 77}, {}}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Errorf("agents %+v\nwant %+v", seen, want)
	}
}

// A call that carries no client name, as a tool call over the stateless
// server from a client older than protocol 2026-07-28 does, names the agent
// attached to the supervisor workspace, with the model it runs.
func TestTeamParts_AnUnnamedClientIsTheSupervisorsAgent(t *testing.T) {
	g := newTeamPartsRig(t)
	g.srv.agents = tpAgents{models: &agentlink.ModelsSnapshot{CurrentModel: "opus"}, client: &agentlink.ClientInfo{Name: "claude-code"}}
	ctx := as(tpAlice)
	unnamed := &mcp.CallToolRequest{Session: &mcp.ServerSession{}}
	c, err := g.srv.asSupervisor(ctx, unnamed)
	if err != nil {
		t.Fatal(err)
	}
	if got := entity.GetTaskAgent(c); got.Name != "claude-code" || got.Model != "opus" || got.ID != 77 {
		t.Errorf("the agent: %+v", got)
	}
	// The history of what it files names that agent.
	d := g.ok(t, ctx, "issue", "create", map[string]any{"teamId": id62(tpCore), "projectId": id62(tpLaunch), "title": "Unnamed client"})
	var agentID int64
	g.db.Model(&model.IssueActivity{}).Select("agent_id").Where("issue_id = ?", monoflake.IDFromBase62(d["issue"].(map[string]any)["id"].(string)).Int64()).Scan(&agentID)
	if agentID != 77 {
		t.Errorf("the history's agent: %d", agentID)
	}
}

// A team's first project needs its issue key and the team's version, which
// the refusal gives, since no tool here reads a team.
func TestTeamParts_FirstProjectOfATeamWithoutAKey(t *testing.T) {
	g := newTeamPartsRig(t)
	alice, web := as(tpAlice), id62(tpWeb)
	g.db.Model(&model.Team{}).Where("id = ?", tpWeb).Updates(map[string]any{"issue_key": "", "version": 3})
	g.refused(t, alice, "project", "create", map[string]any{"teamId": web, "name": "Site"},
		"set the team's issue key first: 3 capital letters, like ENG. The team has no issue key yet: send issueKey, 3 capital letters set once for good, with teamVersion 3")
	g.refused(t, alice, "project", "create", map[string]any{"teamId": web, "name": "Site", "issueKey": "WEB", "teamVersion": 2}, "(version now 3)")
	p := g.ok(t, alice, "project", "create", map[string]any{"teamId": web, "name": "Site", "issueKey": "WEB", "teamVersion": 3})
	if p["project"].(map[string]any)["name"] != "Site" {
		t.Errorf("created %v", p)
	}
	// A team with its key is refused as it is, and so is one whose teams
	// cannot be read.
	g.limiter.projects = 0
	g.refused(t, alice, "project", "create", map[string]any{"teamId": web, "name": "Blog"}, "")
	if res := g.call(alice, "project", "create", map[string]any{"teamId": web, "name": "Blog"}); strings.Contains(res.text, "teamVersion") {
		t.Errorf("a team with its key: %q", res.text)
	}
	g.teams.err = errors.New("down")
	g.db.Model(&model.Team{}).Where("id = ?", tpWeb).Update("issue_key", "")
	if res := g.call(alice, "project", "create", map[string]any{"teamId": web, "name": "Blog"}); !res.isError || strings.Contains(res.text, "teamVersion") {
		t.Errorf("teams unreadable: %+v", res)
	}
}

// Every write is refused, and changes nothing, when the account's
// workspaces cannot be read to say it is the supervisor's.
func TestTeamParts_EveryWriteNeedsItsWorkspace(t *testing.T) {
	g := newTeamPartsRig(t)
	alice, core := as(tpAlice), id62(tpCore)
	iss := g.ok(t, alice, "issue", "create", map[string]any{"teamId": core, "projectId": id62(tpLaunch), "title": "Fix login"})["issue"].(map[string]any)
	g.crud.listErr = errors.New("workspaces down")
	pid, one := id62(tpLaunch), id62(1)
	for _, w := range []struct {
		tool, action string
		payload      map[string]any
	}{
		{"project", "create", map[string]any{"teamId": core, "name": "Beta"}},
		{"project", "update", map[string]any{"teamId": core, "projectId": pid, "version": 1}},
		{"project", "addMilestone", map[string]any{"teamId": core, "projectId": pid, "name": "M"}},
		{"project", "updateMilestone", map[string]any{"teamId": core, "projectId": pid, "milestoneId": one, "version": 1}},
		{"project", "addLink", map[string]any{"teamId": core, "projectId": pid, "url": "https://x.io"}},
		{"project", "removeLink", map[string]any{"teamId": core, "projectId": pid, "linkId": one}},
		{"issue", "create", map[string]any{"teamId": core, "projectId": pid, "title": "x"}},
		{"issue", "update", map[string]any{"teamId": core, "issueId": iss["id"], "version": 1, "title": "y"}},
		{"issue", "workOn", map[string]any{"teamId": core, "issueId": iss["id"], "workspaceId": id62(tpBackend)}},
		{"issue", "addLink", map[string]any{"teamId": core, "issueId": iss["id"], "url": "https://x.io"}},
		{"issue", "removeLink", map[string]any{"teamId": core, "issueId": iss["id"], "linkId": one}},
		{"issue", "addBlocker", map[string]any{"teamId": core, "issueId": iss["id"], "blockerId": one}},
		{"issue", "removeBlocker", map[string]any{"teamId": core, "issueId": iss["id"], "blockerId": one}},
	} {
		g.refused(t, alice, w.tool, w.action, w.payload, "workspaces down")
	}
	g.crud.listErr = nil
	if d := g.ok(t, alice, "issue", "get", map[string]any{"issueId": "ENG-8", "teamId": core}); d["issue"].(map[string]any)["version"] != float64(1) {
		t.Errorf("a refused write changed the issue: %v", d)
	}
}

// The supervisor makes one issue wait on another, by id or identifier,
// sees it in get, search and workOn, and is refused a loop with its path.
func TestTeamParts_IssueBlockers(t *testing.T) {
	g := newTeamPartsRig(t)
	bob := as(tpBob)
	create := func(title string) map[string]any {
		return g.ok(t, bob, "issue", "create", map[string]any{"projectId": id62(tpLaunch), "title": title})["issue"].(map[string]any)
	}
	a, b := create("Ship it"), create("Fix login")
	an, bn := a["identifier"].(string), b["identifier"].(string)

	d := g.ok(t, bob, "issue", "addBlocker", map[string]any{"issueId": an, "blockerId": strings.ToLower(bn)})
	if by := d["blockedBy"].([]any); len(by) != 1 || by[0].(map[string]any)["identifier"] != bn || d["issue"].(map[string]any)["blockedByOpen"] != float64(1) {
		t.Fatalf("added: %v", d)
	}
	if d := g.ok(t, bob, "issue", "get", map[string]any{"issueId": bn}); identifiers(d, "blocks")[0] != an {
		t.Errorf("%s blocks %v", bn, d["blocks"])
	}
	blocked := g.ok(t, bob, "issue", "search", map[string]any{"projectId": id62(tpLaunch), "blocked": true})
	if got := identifiers(blocked, "issues"); strings.Join(got, ",") != an {
		t.Errorf("blocked: %v", got)
	}
	if row := blocked["issues"].([]any)[0].(map[string]any); fmt.Sprint(row["openBlockers"]) != "["+bn+"]" || row["blockedByOpen"] != float64(1) {
		t.Errorf("the blocked row names %v (%v open)", row["openBlockers"], row["blockedByOpen"])
	}
	if got := identifiers(g.ok(t, bob, "issue", "search", map[string]any{"projectId": id62(tpLaunch), "blocked": false}), "issues"); slices.Contains(got, an) {
		t.Errorf("not blocked: %v", got)
	}
	g.refused(t, bob, "issue", "addBlocker", map[string]any{"issueId": bn, "blockerId": a["id"]},
		an+" already waits on "+bn+", so "+bn+" can't wait on "+an)
	g.refused(t, bob, "issue", "addBlocker", map[string]any{"issueId": an, "blockerId": "!"}, `blockerId "!" is neither an id nor an identifier`)
	g.refused(t, bob, "issue", "addBlocker", map[string]any{"issueId": "ENG-99", "blockerId": bn}, "not found")

	work := g.ok(t, bob, "issue", "workOn", map[string]any{"issueId": an, "workspaceId": id62(tpDocs)})
	if open := work["openBlockers"].([]any); len(open) != 1 || open[0].(map[string]any)["identifier"] != bn {
		t.Errorf("work on a blocked issue: %v", work["openBlockers"])
	}

	d = g.ok(t, bob, "issue", "removeBlocker", map[string]any{"issueId": an, "blockerId": b["id"]})
	if len(d["blockedBy"].([]any)) != 0 {
		t.Errorf("removed: %v", d)
	}
	g.refused(t, bob, "issue", "removeBlocker", map[string]any{"issueId": an, "blockerId": b["id"]}, "not found")

	// A write whose supervisor workspace cannot be read is refused.
	g.crud.listErr = errors.New("down")
	g.refused(t, bob, "issue", "addBlocker", map[string]any{"issueId": an, "blockerId": bn}, "down")
}
