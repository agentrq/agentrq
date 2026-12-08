// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// issueTables are the tables a task's life touches, on top of the team's.
var issueTables = []any{&model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{}, &model.SlackTaskThread{},
	&model.TaskStateTransition{}, &model.TaskLatency{}, &model.SiteShare{}, &model.ForkFolder{}, &model.Preset{},
	&model.WorkspaceGitSync{}, &model.AgentNote{}, &model.PanoDocTask{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{}, &model.EventTrigger{}, &model.WorkflowStep{}, &model.Agent{}}

// issueRig is a team 1 with the key ENG, the project tests' people and
// workspaces, and a project P with Alice's backend on it.
type issueRig struct {
	db *gorm.DB
	r  testRepo
	p  ProjectRow
}

// forEachIssueDB runs fn on each database with an issue rig.
func forEachIssueDB(t *testing.T, fn func(t *testing.T, g issueRig)) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		fn(t, newIssueRig(t, db, r))
	})
}

func newIssueRig(t *testing.T, db *gorm.DB, r testRepo) issueRig {
	t.Helper()
	if err := db.AutoMigrate(issueTables...); err != nil {
		t.Fatal(err)
	}
	projectSeed(t, db, "ENG")
	p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
	if _, err := r.AddProjectWorkspace(context.Background(), projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjBackend, UserID: pjAlice}, 0); err != nil {
		t.Fatal(err)
	}
	return issueRig{db: db, r: r, p: p}
}

// issue is a new issue in project as Alice.
func (g issueRig) issue(t *testing.T, project int64, title string, set func(*projectmodel.Issue)) IssueRow {
	t.Helper()
	iss := projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: project, Title: title, TitleKey: strings.ToLower(title),
		Status: projectmodel.IssueStatusBacklog, CreatorUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}
	if set != nil {
		set(&iss)
	}
	row, err := g.r.CreateIssue(context.Background(), iss, 0)
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return row
}

// workOn starts a task on the issue in workspace as user.
func (g issueRig) workOn(ctx context.Context, issueID, workspace, user int64) (IssueWorkResult, error) {
	return g.r.CreateIssueTask(ctx, model.Task{ID: testIDs(), UserID: user, WorkspaceID: workspace, Title: "t", Status: "notstarted",
		CreatedAt: teamT0, UpdatedAt: teamT0}, IssueWork{TeamID: 1, IssueID: issueID, MapID: testIDs(), At: teamT0})
}

// mustWorkOn is workOn, which must succeed.
func (g issueRig) mustWorkOn(t *testing.T, ctx context.Context, issueID, workspace, user int64) model.Task {
	t.Helper()
	res, err := g.workOn(ctx, issueID, workspace, user)
	if err != nil {
		t.Fatalf("work on %d: %v", issueID, err)
	}
	return res.Task
}

// status moves a task to status, at minutes past teamT0.
func (g issueRig) status(t *testing.T, ctx context.Context, taskID int64, status string, minutes int) {
	t.Helper()
	if _, err := g.r.UpdateTask(ctx, model.Task{ID: taskID, Status: status, UpdatedAt: teamT0.Add(time.Duration(minutes) * time.Minute)}, "Status"); err != nil {
		t.Fatalf("move %d to %s: %v", taskID, status, err)
	}
}

// now is the issue as stored.
func (g issueRig) now(t *testing.T, id int64) projectmodel.Issue {
	t.Helper()
	var iss projectmodel.Issue
	if err := g.db.First(&iss, id).Error; err != nil {
		t.Fatalf("read issue %d: %v", id, err)
	}
	return iss
}

// history is the issue's history, "action from>to" each.
func (g issueRig) history(id int64) []string {
	var rows []projectmodel.IssueActivity
	g.db.Where("issue_id = ?", id).Order("id").Find(&rows)
	out := make([]string, len(rows))
	for i, a := range rows {
		out[i] = fmt.Sprintf("%s %d>%d", a.Action, a.FromValue, a.ToValue)
	}
	return out
}

func (g issueRig) taskIssue(id int64) int64 {
	var t model.Task
	g.db.Select("issue_id").First(&t, id)
	return t.IssueID
}

func issueChange(issueID, version int64) IssueChange {
	return IssueChange{TeamID: 1, UserID: pjAlice, IssueID: issueID, Version: version, At: teamT0.Add(time.Hour)}
}

func TestIssueIsNumberedPerTeamAndKeepsItsIdentifier(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "First", nil)
		b := g.issue(t, g.p.ID, "Second", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
		if a.Number != 1 || b.Number != 2 || a.TeamKey != "ENG" {
			t.Fatalf("numbers %d and %d, key %q; want 1, 2 and ENG", a.Number, b.Number, a.TeamKey)
		}
		if b.AssigneeName != "Bob" || a.CreatorName != "Alice" || a.ProjectName != "P" || a.Version != 1 {
			t.Errorf("rows %+v and %+v name the wrong people", a, b)
		}
		if got := g.history(b.ID); strings.Join(got, ",") != "created 0>0,assigneeChanged 0>11" {
			t.Errorf("history %v", got)
		}
		// Another team counts from 1 on its own.
		g.db.Create(&projectmodel.Project{ID: 900, TeamID: 2, Name: "O", Status: projectmodel.ProjectStatusOngoing, CreatedByUserID: pjCarol})
		o, err := g.r.CreateIssue(ctx, projectmodel.Issue{ID: testIDs(), TeamID: 2, ProjectID: 900, Title: "o", CreatorUserID: pjCarol}, 0)
		if err != nil || o.Number != 1 || o.TeamKey != "OPS" {
			t.Fatalf("team 2's first issue: %+v, %v", o, err)
		}
		// Moved to another project, it keeps its number.
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		moved, err := g.r.UpdateIssue(ctx, issueChange(a.ID, 1), IssueUpdate{ProjectID: &q.ID}, 0)
		if err != nil || moved.Number != 1 || moved.ProjectID != q.ID || moved.Version != 2 {
			t.Fatalf("moved: %+v, %v", moved, err)
		}
		got, err := g.r.GetIssueByNumber(ctx, pjBob, 1, 1)
		if err != nil || got.ID != a.ID {
			t.Errorf("ENG-1 read by number: %+v, %v", got, err)
		}
		if _, err := g.r.GetIssueByNumber(ctx, pjCarol, 1, 1); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger reading by number: %v, want not found", err)
		}
		if _, err := g.r.GetIssue(ctx, pjCarol, 1, a.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger reading: %v, want not found", err)
		}
		if _, err := g.r.GetIssue(ctx, pjAlice, 2, o.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("an issue of another team: %v, want not found", err)
		}
	})
}

func TestIssueCreateRules(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		parent := g.issue(t, g.p.ID, "Parent", nil)
		sub := g.issue(t, g.p.ID, "Sub", func(i *projectmodel.Issue) { i.ParentID = parent.ID })
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		other := g.issue(t, q.ID, "Other", nil)
		archived := newProject(t, g.r, "Old", projectmodel.ProjectStatusArchived)
		g.db.Create(&projectmodel.ProjectMilestone{ID: 70, TeamID: 1, ProjectID: q.ID, Name: "m", Version: 1})
		g.db.Create(&projectmodel.Project{ID: 901, TeamID: 2, Name: "O", Status: projectmodel.ProjectStatusOngoing, CreatedByUserID: pjCarol})
		mk := func(set func(*projectmodel.Issue)) projectmodel.Issue {
			iss := projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Title: "x", CreatorUserID: pjAlice}
			set(&iss)
			return iss
		}
		for name, c := range map[string]struct {
			iss  projectmodel.Issue
			max  int64
			want error
		}{
			"by a stranger":             {mk(func(i *projectmodel.Issue) { i.CreatorUserID = pjCarol }), 0, base.ErrNotFound},
			"in another team's project": {mk(func(i *projectmodel.Issue) { i.ProjectID = 901 }), 0, base.ErrNotFound},
			"in an archived project":    {mk(func(i *projectmodel.Issue) { i.ProjectID = archived.ID }), 0, ErrProjectArchived},
			"under a sub-issue":         {mk(func(i *projectmodel.Issue) { i.ParentID = sub.ID }), 0, ErrIssueParent},
			"under another project's":   {mk(func(i *projectmodel.Issue) { i.ParentID = other.ID }), 0, ErrIssueParent},
			"under no issue":            {mk(func(i *projectmodel.Issue) { i.ParentID = 424242 }), 0, ErrIssueParent},
			"in another's milestone":    {mk(func(i *projectmodel.Issue) { i.MilestoneID = 70 }), 0, ErrMilestoneNotInProject},
			"for a stranger":            {mk(func(i *projectmodel.Issue) { i.AssigneeUserID = pjCarol }), 0, ErrAssigneeNotMember},
		} {
			if _, err := g.r.CreateIssue(ctx, c.iss, c.max); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		if _, err := g.r.CreateIssue(ctx, mk(func(*projectmodel.Issue) {}), 2); !capReached(err, CapIssues, 2) {
			t.Errorf("past the cap: %v, want the issues cap of 2", err)
		}
		in, err := g.r.CreateIssue(ctx, mk(func(i *projectmodel.Issue) { i.ProjectID = q.ID; i.MilestoneID = 70 }), 2)
		if err != nil || in.MilestoneName != "m" {
			t.Errorf("in its milestone: %+v, %v", in, err)
		}
	})
}

// The issue follows its task: status, current task, worker, and the agent
// when one made the change; history rows for each status it takes.
func TestIssueFollowsItsTask(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		g.db.Create(&model.Agent{ID: 77, Name: "claude"})
		iss := g.issue(t, g.p.ID, "Work", nil)
		res, err := g.workOn(ctx, iss.ID, pjBackend, pjAlice)
		if err != nil || res.MappedWorkspace != 0 || res.ProjectID != g.p.ID || res.Task.IssueID != iss.ID {
			t.Fatalf("work on it: %+v, %v", res, err)
		}
		task := res.Task
		now := g.now(t, iss.ID)
		if now.Status != projectmodel.IssueStatusNotStarted || now.TaskID != task.ID || now.WorkerUserID != pjAlice || now.AssigneeUserID != pjAlice {
			t.Fatalf("after its task started: %+v", now)
		}
		byAgent := attribution.WithAgent(ctx, attribution.Agent{ID: 77})
		g.status(t, byAgent, task.ID, "ongoing", 1)
		now = g.now(t, iss.ID)
		if now.Status != projectmodel.IssueStatusOngoing || now.AgentID != 77 || now.StartedAt == nil || now.CompletedAt != nil {
			t.Fatalf("ongoing: %+v", now)
		}
		started := *now.StartedAt
		g.status(t, ctx, task.ID, "blocked", 2)
		g.status(t, ctx, task.ID, "ongoing", 3)
		if now = g.now(t, iss.ID); !now.StartedAt.Equal(started) || now.AgentID != 77 {
			t.Errorf("ongoing again moved the start or lost the agent: %+v", now)
		}
		g.status(t, ctx, task.ID, "completed", 4)
		if now = g.now(t, iss.ID); now.Status != projectmodel.IssueStatusCompleted || now.CompletedAt == nil {
			t.Errorf("completed: %+v", now)
		}
		g.status(t, ctx, task.ID, "ongoing", 5)
		if now = g.now(t, iss.ID); now.Status != projectmodel.IssueStatusOngoing || now.CompletedAt != nil {
			t.Errorf("reopened: %+v", now)
		}
		g.status(t, ctx, task.ID, "rejected", 6)
		want := "created 0>0,assigneeChanged 0>10,taskLinked 0>" + fmt.Sprint(task.ID) +
			",statusChanged 1>2,statusChanged 2>3,statusChanged 3>4,statusChanged 4>3,statusChanged 3>5,statusChanged 5>3,statusChanged 3>6"
		if got := strings.Join(g.history(iss.ID), ","); got != want {
			t.Errorf("history\n %s\nwant\n %s", got, want)
		}
		row, err := g.r.GetIssue(ctx, pjBob, 1, iss.ID)
		if err != nil || row.AgentName != "claude" || row.WorkerName != "Alice" || row.TaskStatus != "rejected" ||
			row.TaskWorkspaceID != pjBackend || row.TeamWorkspaceID != 50 || row.TeamWorkspaceName != "Backend" {
			t.Errorf("the row: %+v, %v", row, err)
		}
		tasks, err := g.r.ListIssueTasks(ctx, iss.ID)
		if err != nil || len(tasks) != 1 || tasks[0].AgentName != "claude" || tasks[0].AgentID == 0 || tasks[0].OwnerName != "Alice" || tasks[0].TeamWorkspaceName != "Backend" {
			t.Errorf("its tasks: %+v, %v", tasks, err)
		}
		// A new agent, its name not in its table yet, moves it: the row names
		// none, never the agent before it, so the controller can name it.
		g.status(t, attribution.WithAgent(ctx, attribution.Agent{ID: 78}), task.ID, "ongoing", 7)
		tasks, err = g.r.ListIssueTasks(ctx, iss.ID)
		if err != nil || len(tasks) != 1 || tasks[0].AgentID != 78 || tasks[0].AgentName != "" {
			t.Errorf("its tasks after an unnamed agent: %+v, %v", tasks, err)
		}
	})
}

// A task working on no issue sends no statement about issues, and the same
// statements it sent before issues were there.
func TestIssueTaskWithoutAnIssueCostsNoStatement(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		task, err := g.r.CreateTask(ctx, model.Task{ID: testIDs(), UserID: pjAlice, WorkspaceID: pjBackend, Title: "plain", Status: "notstarted", CreatedAt: teamT0, UpdatedAt: teamT0})
		if err != nil {
			t.Fatal(err)
		}
		iss := g.issue(t, g.p.ID, "Linked", nil)
		linked := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		var sent []string
		capture := func(tx *gorm.DB) { sent = append(sent, tx.Statement.SQL.String()) }
		for _, cb := range []func() error{
			func() error { return g.db.Callback().Create().After("gorm:create").Register("test:count", capture) },
			func() error { return g.db.Callback().Query().After("gorm:query").Register("test:count", capture) },
			func() error { return g.db.Callback().Update().After("gorm:update").Register("test:count", capture) },
			func() error { return g.db.Callback().Row().After("gorm:row").Register("test:count", capture) },
			func() error { return g.db.Callback().Raw().After("gorm:raw").Register("test:count", capture) },
		} {
			if err := cb(); err != nil {
				t.Fatal(err)
			}
		}
		defer func() {
			_ = g.db.Callback().Create().Remove("test:count")
			_ = g.db.Callback().Query().Remove("test:count")
			_ = g.db.Callback().Update().Remove("test:count")
			_ = g.db.Callback().Row().Remove("test:count")
			_ = g.db.Callback().Raw().Remove("test:count")
		}()
		count := func(taskID int64) (int, int) {
			sent = nil
			g.status(t, ctx, taskID, "ongoing", 1)
			issues := 0
			for _, s := range sent {
				if strings.Contains(s, "issue") {
					issues++
				}
			}
			return len(sent), issues
		}
		plain, plainIssues := count(task.ID)
		withIssue, withIssues := count(linked.ID)
		if plainIssues != 0 {
			t.Errorf("a task working on no issue sent %d statements on issues: %v", plainIssues, sent)
		}
		// Lock and read the task, update it, read it back, read its state,
		// write the transition: as before issues.
		if plain != 5 {
			t.Errorf("a task working on no issue sent %d statements, want 5", plain)
		}
		if withIssue <= plain || withIssues == 0 {
			t.Errorf("a task working on an issue sent %d statements, %d on issues; want more than %d", withIssue, withIssues, plain)
		}
	})
}

// While a task is open on an issue, no other starts on it and its status is
// not set by hand; once none is, both are allowed again, and earlier tasks
// stay linked.
func TestIssueOneOpenTaskAtATime(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "One", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
		first := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		_, err := g.workOn(ctx, iss.ID, pjBobs, pjBob)
		var open *IssueOpenTask
		if !errors.As(err, &open) || open.OwnerName != "Alice" || open.WorkspaceName != "Backend" {
			t.Fatalf("a second task while one is open: %v, want IssueOpenTask naming Alice's Backend", err)
		}
		if open.Error() == "" {
			t.Error("IssueOpenTask says nothing")
		}
		done := projectmodel.IssueStatusCompleted
		if _, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, g.now(t, iss.ID).Version), IssueUpdate{Status: &done}, 0); !errors.Is(err, ErrIssueTaskOpen) {
			t.Errorf("setting the status by hand while a task is open: %v, want ErrIssueTaskOpen", err)
		}
		g.status(t, ctx, first.ID, "completed", 1)
		second := g.mustWorkOn(t, ctx, iss.ID, pjBobs, pjBob)
		now := g.now(t, iss.ID)
		if now.TaskID != second.ID || now.WorkerUserID != pjBob || now.AssigneeUserID != pjBob || now.Status != projectmodel.IssueStatusNotStarted {
			t.Errorf("after the second task started: %+v", now)
		}
		if g.taskIssue(first.ID) != iss.ID {
			t.Error("the first task left the issue")
		}
		g.status(t, ctx, second.ID, "rejected", 2)
		// The current task is the one changed last of the closed ones.
		if now = g.now(t, iss.ID); now.TaskID != second.ID || now.Status != projectmodel.IssueStatusRejected {
			t.Errorf("both closed: %+v", now)
		}
		row, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, now.Version), IssueUpdate{Status: &done}, 0)
		if err != nil || row.Status != projectmodel.IssueStatusCompleted || row.CompletedAt == nil {
			t.Errorf("setting the status by hand with no task open: %+v, %v", row, err)
		}
		// A workspace Bob's tasks are hidden from the team cannot take one.
		g.db.Model(&model.WorkspaceShare{}).Where("workspace_id = ?", pjBobs).UpdateColumn("hide_tasks", true)
		g.db.Where("workspace_id = ?", pjBobs).Delete(&projectmodel.ProjectWorkspace{})
		if _, err := g.workOn(ctx, iss.ID, pjBobs, pjBob); !errors.Is(err, ErrWorkspaceTasksHidden) {
			t.Errorf("in a workspace whose tasks are hidden: %v", err)
		}
		if _, err := g.workOn(ctx, iss.ID, pjBackend, pjCarol); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("by a stranger: %v, want not found", err)
		}
		if _, err := g.workOn(ctx, 424242, pjBackend, pjAlice); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("on no issue: %v, want not found", err)
		}
		if _, err := g.workOn(ctx, iss.ID, 424242, pjAlice); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("in no workspace: %v, want not found", err)
		}
	})
}

// Working on an issue in a workspace not on its project puts the workspace
// on it, a fork as its parent, under the project's cap.
func TestIssueWorkOnMapsTheWorkspace(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Map", nil)
		res, err := g.workOn(ctx, iss.ID, pjBobs, pjBob)
		if err != nil || res.MappedWorkspace != pjBobs {
			t.Fatalf("in Bob's docs: %+v, %v", res, err)
		}
		var n int64
		g.db.Model(&projectmodel.ProjectWorkspace{}).Where("project_id = ? AND workspace_id = ?", g.p.ID, pjBobs).Count(&n)
		if n != 1 {
			t.Error("the workspace was not put on the project")
		}
		g.status(t, ctx, res.Task.ID, "completed", 1)
		// A fork works for its parent, already on the project.
		if res, err := g.workOn(ctx, iss.ID, pjFork, pjAlice); err != nil || res.MappedWorkspace != 0 {
			t.Errorf("in a fork: %+v, %v", res, err)
		}
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		other := g.issue(t, q.ID, "Capped", nil)
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBobs, UserID: pjBob})
		_, err = g.r.CreateIssueTask(ctx, model.Task{ID: testIDs(), UserID: pjAlice, WorkspaceID: pjBackend, Status: "notstarted"},
			IssueWork{TeamID: 1, IssueID: other.ID, MapID: testIDs(), MaxWorkspaces: 1, At: teamT0})
		if !capReached(err, CapProjectWorkspaces, 1) {
			t.Errorf("past the project's workspace cap: %v", err)
		}
	})
}

func TestIssueUnlinkKeepsWhatTheIssueLearnt(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		g.db.Create(&model.Agent{ID: 78, Name: "codex"})
		iss := g.issue(t, g.p.ID, "Unlink", nil)
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		g.status(t, attribution.WithAgent(ctx, attribution.Agent{ID: 78}), task.ID, "ongoing", 1)
		if err := g.r.UnlinkIssueTask(ctx, issueChange(iss.ID, 0), 424242); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a task not on it: %v, want not found", err)
		}
		bob := issueChange(iss.ID, 0)
		bob.UserID = pjCarol
		if err := g.r.UnlinkIssueTask(ctx, bob, task.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("by a stranger: %v, want not found", err)
		}
		if err := g.r.UnlinkIssueTask(ctx, issueChange(424242, 0), task.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("of no issue: %v, want not found", err)
		}
		bob.UserID = pjBob
		tctx, touched := WithTouchedIssues(ctx)
		if err := g.r.UnlinkIssueTask(tctx, bob, task.ID); err != nil {
			t.Fatal(err)
		}
		if ids := touched.IDs(); len(ids) != 1 || ids[0] != iss.ID {
			t.Errorf("touched %v", ids)
		}
		now := g.now(t, iss.ID)
		if now.TaskID != 0 || now.Status != projectmodel.IssueStatusOngoing || now.WorkerUserID != pjAlice || now.AgentID != 78 {
			t.Errorf("after the last task left: %+v", now)
		}
		if g.taskIssue(task.ID) != 0 {
			t.Error("the task still names the issue")
		}
		h := g.history(iss.ID)
		if last := h[len(h)-1]; last != fmt.Sprintf("taskUnlinked %d>0", task.ID) {
			t.Errorf("the last of the history is %q", last)
		}
		// The task moving on no longer moves the issue.
		g.status(t, ctx, task.ID, "completed", 2)
		if g.now(t, iss.ID).Status != projectmodel.IssueStatusOngoing {
			t.Error("an unlinked task moved the issue")
		}
	})
}

// Every clean-up takes the tasks it ends off their issues, and the issue is
// worked out again from those left.
func TestIssueCleanUps(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		run func(t *testing.T, g issueRig, task model.Task) error
		// gone: the task no longer exists.
		gone bool
	}{
		"the task deleted": {func(t *testing.T, g issueRig, task model.Task) error {
			return g.r.DeleteTask(ctx, task.WorkspaceID, task.ID, pjAlice)
		}, true},
		"the task moved off the project": {func(t *testing.T, g issueRig, task model.Task) error {
			_, err := g.r.UpdateTask(ctx, model.Task{ID: task.ID, WorkspaceID: pjPrivate, UpdatedAt: teamT0}, "WorkspaceID")
			return err
		}, false},
		"the workspace deleted": {func(t *testing.T, g issueRig, task model.Task) error {
			return g.r.DeleteWorkspace(ctx, pjBackend, pjAlice)
		}, true},
		"the workspace archived": {func(t *testing.T, g issueRig, task model.Task) error {
			ws := model.Workspace{ID: pjBackend, UserID: pjAlice, Name: "backend", ArchivedAt: &teamT0}
			_, err := g.r.ArchiveWorkspace(ctx, ws)
			return err
		}, false},
		"the share ended": {func(t *testing.T, g issueRig, task model.Task) error {
			_, err := g.r.DeleteWorkspaceShare(ctx, pjBackend, 1, pjAlice, teamVersion(g.db, 1), act(), base.TeamSkillCopies{})
			return err
		}, false},
		"the share hiding its tasks": {func(t *testing.T, g issueRig, task model.Task) error {
			_, _, err := g.r.SetWorkspaceShare(ctx, model.WorkspaceShare{ID: testIDs(), TeamID: 1, WorkspaceID: pjBackend, UserID: pjAlice,
				HideTasks: true, CreatedAt: teamT0, UpdatedAt: teamT0}, sharedIn(), testIDs, teamVersion(g.db, 1), act())
			return err
		}, false},
		"the owner leaving": {func(t *testing.T, g issueRig, task model.Task) error {
			_, _, _, err := g.r.RemoveTeamMember(ctx, 1, pjAlice, pjAlice, teamVersion(g.db, 1), act(), 0, base.TeamSkillCopies{})
			return err
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			forEachIssueDB(t, func(t *testing.T, g issueRig) {
				iss := g.issue(t, g.p.ID, "Clean", nil)
				// A fork's task goes with its parent workspace.
				task := g.mustWorkOn(t, ctx, iss.ID, pjFork, pjAlice)
				g.status(t, ctx, task.ID, "ongoing", 1)
				tctx, touched := WithTouchedIssues(ctx)
				if err := c.run(t, g, task); err != nil {
					t.Fatal(err)
				}
				_ = tctx
				now := g.now(t, iss.ID)
				if now.TaskID != 0 || now.Status != projectmodel.IssueStatusOngoing {
					t.Errorf("the issue after: %+v", now)
				}
				if !c.gone && g.taskIssue(task.ID) != 0 {
					t.Error("the task still names the issue")
				}
				h := g.history(iss.ID)
				if last := h[len(h)-1]; !strings.HasPrefix(last, "taskUnlinked") && !strings.HasPrefix(last, "assigneeChanged") {
					t.Errorf("the history ends with %q", last)
				}
				_ = touched
			})
		})
	}
}

// The clean-ups put the issues they touched on the context's collector.
func TestIssueCleanUpsCollectTheIssues(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		ta := g.mustWorkOn(t, ctx, a.ID, pjBackend, pjAlice)
		g.mustWorkOn(t, ctx, b.ID, pjFork, pjAlice)
		tctx, touched := WithTouchedIssues(ctx)
		if err := g.r.DeleteTask(tctx, pjBackend, ta.ID, pjAlice); err != nil {
			t.Fatal(err)
		}
		if ids := touched.IDs(); len(ids) != 1 || ids[0] != a.ID {
			t.Errorf("a task deleted touched %v", ids)
		}
		tctx, touched = WithTouchedIssues(ctx)
		if err := g.r.DeleteWorkspace(tctx, pjBackend, pjAlice); err != nil {
			t.Fatal(err)
		}
		if ids := touched.IDs(); len(ids) != 1 || ids[0] != b.ID {
			t.Errorf("the workspace deleted touched %v", ids)
		}
		var none *TouchedIssues
		if none.IDs() != nil {
			t.Error("a nil collector names issues")
		}
		TouchIssue(nil, 1) //nolint:staticcheck // a nil context is ignored
		TouchIssue(ctx, 1)
	})
}

func TestIssueMemberLeavingClearsAssigneeAndWorker(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Bob's", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
		task := g.mustWorkOn(t, ctx, iss.ID, pjBobs, pjBob)
		g.status(t, ctx, task.ID, "completed", 1)
		if _, _, _, err := g.r.RemoveTeamMember(ctx, 1, pjAlice, pjBob, teamVersion(g.db, 1), act(), 0, base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		now := g.now(t, iss.ID)
		if now.AssigneeUserID != 0 || now.WorkerUserID != 0 || now.TaskID != 0 || now.Status != projectmodel.IssueStatusCompleted {
			t.Errorf("after Bob was removed: %+v", now)
		}
		h := strings.Join(g.history(iss.ID), ",")
		if !strings.HasSuffix(h, fmt.Sprintf("taskUnlinked %d>0,assigneeChanged 11>0", task.ID)) {
			t.Errorf("history %s", h)
		}
	})
}

func TestIssueGoesWithItsProjectAndTeam(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Doomed", nil)
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		if err := g.r.RemoveProjectWorkspace(ctx, projectChange(g.p.ID, pjBackend, 0)); !errors.Is(err, ErrProjectWorkspaceInUse) {
			t.Errorf("taking the workspace off while its task works on the project: %v", err)
		}
		g.db.Create(&projectmodel.ProjectMilestone{ID: 71, TeamID: 1, ProjectID: g.p.ID, Name: "m", Version: 1})
		in := g.issue(t, g.p.ID, "In milestone", func(i *projectmodel.Issue) { i.MilestoneID = 71 })
		if err := g.r.DeleteProjectMilestone(ctx, projectChange(g.p.ID, 71, 1)); err != nil {
			t.Fatal(err)
		}
		if now := g.now(t, in.ID); now.MilestoneID != 0 || now.Version != 2 {
			t.Errorf("a milestone deleted left its issue %+v", now)
		}
		p := g.r
		pr, _ := p.GetProject(ctx, pjAlice, 1, g.p.ID)
		if err := g.r.DeleteProject(ctx, projectChange(g.p.ID, 0, pr.Version)); err != nil {
			t.Fatal(err)
		}
		var n int64
		g.db.Model(&projectmodel.Issue{}).Count(&n)
		var acts int64
		g.db.Model(&projectmodel.IssueActivity{}).Count(&acts)
		if n != 0 || acts != 0 || g.taskIssue(task.ID) != 0 {
			t.Errorf("a deleted project left %d issues, %d history rows, and a task on %d", n, acts, g.taskIssue(task.ID))
		}
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBackend, UserID: pjAlice})
		other := g.issue(t, q.ID, "Team's", nil)
		task = g.mustWorkOn(t, ctx, other.ID, pjBackend, pjAlice)
		if _, err := g.r.DeleteTeam(ctx, 1, pjAlice, teamVersion(g.db, 1), act(), base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		var counters int64
		g.db.Model(&projectmodel.Issue{}).Count(&n)
		g.db.Model(&projectmodel.TeamIssueCounter{}).Count(&counters)
		if n != 0 || counters != 0 || g.taskIssue(task.ID) != 0 {
			t.Errorf("a deleted team left %d issues, %d counters, a task on %d", n, counters, g.taskIssue(task.ID))
		}
	})
}

func TestIssueUpdateMovesAndChecks(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		archived := newProject(t, g.r, "Old", projectmodel.ProjectStatusArchived)
		g.db.Create(&projectmodel.ProjectMilestone{ID: 72, TeamID: 1, ProjectID: g.p.ID, Name: "mp", Version: 1})
		g.db.Create(&projectmodel.ProjectMilestone{ID: 73, TeamID: 1, ProjectID: q.ID, Name: "mq", Version: 1})
		parent := g.issue(t, g.p.ID, "Parent", func(i *projectmodel.Issue) { i.MilestoneID = 72 })
		sub := g.issue(t, g.p.ID, "Sub", func(i *projectmodel.Issue) { i.ParentID = parent.ID; i.MilestoneID = 72 })
		lone := g.issue(t, g.p.ID, "Lone", nil)
		task := g.mustWorkOn(t, ctx, sub.ID, pjBackend, pjAlice)

		// A task of a sub-issue in a workspace not on Q holds the move.
		if _, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, 1), IssueUpdate{ProjectID: &q.ID}, 0); !errors.Is(err, ErrIssueTasksElsewhere) {
			t.Fatalf("moving with a task elsewhere: %v", err)
		}
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBackend, UserID: pjAlice})
		_, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, 1), IssueUpdate{ProjectID: &q.ID}, 1)
		var full *ProjectCapReached
		if !capReached(err, CapIssues, 1) || !errors.As(err, &full) || full.Need != 2 {
			t.Errorf("moving two past Q's cap of one: %v, want a need of 2", err)
		}
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: archived.ID, WorkspaceID: pjBackend, UserID: pjAlice})
		if _, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, 1), IssueUpdate{ProjectID: &archived.ID}, 0); !errors.Is(err, ErrProjectArchived) {
			t.Errorf("moving to an archived project: %v", err)
		}
		moved, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, 1), IssueUpdate{ProjectID: &q.ID}, 0)
		if err != nil || moved.ProjectID != q.ID || moved.MilestoneID != 0 {
			t.Fatalf("moved: %+v, %v", moved, err)
		}
		if s := g.now(t, sub.ID); s.ProjectID != q.ID || s.MilestoneID != 0 || s.ParentID != parent.ID {
			t.Errorf("its sub-issue: %+v", s)
		}
		if g.taskIssue(task.ID) != sub.ID {
			t.Error("the task left the sub-issue")
		}
		h := strings.Join(g.history(parent.ID), ",")
		if !strings.HasSuffix(h, fmt.Sprintf("projectChanged %d>%d,milestoneChanged 72>0", g.p.ID, q.ID)) {
			t.Errorf("the parent's history: %s", h)
		}
		if h := strings.Join(g.history(sub.ID), ","); !strings.Contains(h, fmt.Sprintf("projectChanged %d>%d,milestoneChanged 72>0", g.p.ID, q.ID)) {
			t.Errorf("the sub-issue's history: %s", h)
		}

		v := g.now(t, parent.ID).Version
		if _, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, 1), IssueUpdate{}, 0); !isConflict(err, v) {
			t.Errorf("a stale change: %v, want a conflict at %d", err, v)
		}
		if _, err := g.r.UpdateIssue(ctx, issueChange(424242, 1), IssueUpdate{}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("no such issue: %v", err)
		}
		stranger := issueChange(parent.ID, v)
		stranger.UserID = pjCarol
		if _, err := g.r.UpdateIssue(ctx, stranger, IssueUpdate{}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger: %v", err)
		}
		lv := g.now(t, lone.ID).Version
		for name, c := range map[string]struct {
			id   int64
			u    IssueUpdate
			want error
		}{
			"a parent with sub-issues under another": {parent.ID, IssueUpdate{ParentID: &lone.ID}, ErrIssueParent},
			"under a sub-issue":                      {lone.ID, IssueUpdate{ParentID: &sub.ID}, ErrIssueParent},
			"under itself":                           {lone.ID, IssueUpdate{ParentID: &lone.ID}, ErrIssueParent},
			"under another project's":                {lone.ID, IssueUpdate{ParentID: &parent.ID}, ErrIssueParent},
			"another project's milestone":            {lone.ID, IssueUpdate{MilestoneID: ref(int64(73))}, ErrMilestoneNotInProject},
			"a stranger assigned":                    {lone.ID, IssueUpdate{AssigneeUserID: ref(pjCarol)}, ErrAssigneeNotMember},
		} {
			version := lv
			if c.id == parent.ID {
				version = v
			}
			if _, err := g.r.UpdateIssue(ctx, issueChange(c.id, version), c.u, 0); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		// Every field at once, each written to the history.
		due := teamT0.AddDate(0, 1, 0)
		high, blocked := projectmodel.IssuePriorityHigh, projectmodel.IssueStatusBlocked
		row, err := g.r.UpdateIssue(ctx, issueChange(lone.ID, lv), IssueUpdate{
			Title: ref("Renamed"), Description: ref("d"), SetDueDate: true, DueDate: &due, SortOrder: ref(9.5),
			Priority: &high, Status: &blocked, AssigneeUserID: ref(pjBob), MilestoneID: ref(int64(72)),
		}, 0)
		if err != nil || row.Title != "Renamed" || row.TitleKey != "renamed" || row.Priority != high || row.Status != blocked ||
			row.AssigneeUserID != pjBob || row.MilestoneID != 72 || row.SortOrder != 9.5 || row.DueDate == nil {
			t.Fatalf("every field: %+v, %v", row, err)
		}
		want := "edited 0>0,priorityChanged 0>2,statusChanged 1>4,assigneeChanged 0>11,milestoneChanged 0>72"
		if h := strings.Join(g.history(lone.ID)[1:], ","); h != want {
			t.Errorf("history %s, want %s", h, want)
		}
		// The same values again change nothing but the version.
		same, err := g.r.UpdateIssue(ctx, issueChange(lone.ID, row.Version), IssueUpdate{Title: ref("Renamed"), SetDueDate: true, DueDate: &due}, 0)
		if err != nil || len(g.history(lone.ID)) != 6 || same.Version != row.Version {
			t.Errorf("the same values: %+v, %v, history %v", same, err, g.history(lone.ID))
		}
		// Under a parent in the same project, then top level again.
		top := g.issue(t, g.p.ID, "Top", nil)
		row, err = g.r.UpdateIssue(ctx, issueChange(lone.ID, same.Version), IssueUpdate{ParentID: &top.ID, SetDueDate: true}, 0)
		if err != nil || row.ParentID != top.ID || row.DueDate != nil {
			t.Fatalf("under Top: %+v, %v", row, err)
		}
		row, err = g.r.UpdateIssue(ctx, issueChange(lone.ID, row.Version), IssueUpdate{ParentID: ref(int64(0))}, 0)
		if err != nil || row.ParentID != 0 {
			t.Errorf("top level again: %+v, %v", row, err)
		}
	})
}

func ref[T any](v T) *T { return &v }

func TestIssueDelete(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		parent := g.issue(t, g.p.ID, "Parent", nil)
		sub := g.issue(t, g.p.ID, "Sub", func(i *projectmodel.Issue) { i.ParentID = parent.ID })
		task := g.mustWorkOn(t, ctx, parent.ID, pjBackend, pjAlice)
		v := g.now(t, parent.ID).Version
		if err := g.r.DeleteIssue(ctx, issueChange(parent.ID, 1)); !isConflict(err, v) {
			t.Errorf("a stale delete: %v", err)
		}
		stranger := issueChange(parent.ID, v)
		stranger.UserID = pjCarol
		if err := g.r.DeleteIssue(ctx, stranger); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger: %v", err)
		}
		if err := g.r.DeleteIssue(ctx, issueChange(424242, 1)); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("no such issue: %v", err)
		}
		if err := g.r.DeleteIssue(ctx, issueChange(parent.ID, v)); err != nil {
			t.Fatal(err)
		}
		if s := g.now(t, sub.ID); s.ParentID != 0 {
			t.Errorf("its sub-issue still has a parent: %+v", s)
		}
		if h := g.history(sub.ID); h[len(h)-1] != fmt.Sprintf("parentChanged %d>0", parent.ID) {
			t.Errorf("the sub-issue's history %v", h)
		}
		if g.taskIssue(task.ID) != 0 || len(g.history(parent.ID)) != 0 {
			t.Error("its task or history outlived it")
		}
		lone := g.issue(t, g.p.ID, "Lone", nil)
		if err := g.r.DeleteIssue(ctx, issueChange(lone.ID, 1)); err != nil {
			t.Errorf("an issue with no task: %v", err)
		}
	})
}

func TestIssueSearch(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		archived := newProject(t, g.r, "Old", projectmodel.ProjectStatusOngoing)
		g.db.Create(&projectmodel.ProjectMilestone{ID: 74, TeamID: 1, ProjectID: g.p.ID, Name: "m", Version: 1})
		a := g.issue(t, g.p.ID, "Fix the login bug", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob; i.Priority = projectmodel.IssuePriorityUrgent })
		b := g.issue(t, g.p.ID, "Write 100% docs", func(i *projectmodel.Issue) { i.ParentID = a.ID; i.MilestoneID = 74 })
		c := g.issue(t, archived.ID, "Login in the old app", nil)
		g.db.Model(&projectmodel.Project{}).Where("id = ?", archived.ID).UpdateColumn("status", projectmodel.ProjectStatusArchived)
		task := g.mustWorkOn(t, ctx, b.ID, pjBobs, pjBob)
		g.status(t, ctx, task.ID, "ongoing", 1)
		ids := func(f IssueFilter) string {
			t.Helper()
			f.TeamID = 1
			if f.Limit == 0 {
				f.Limit = 20
			}
			rows, err := g.r.SearchIssues(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			out := make([]string, len(rows))
			for i, r := range rows {
				out[i] = r.Title
			}
			return strings.Join(out, "|")
		}
		for name, c := range map[string]struct {
			f    IssueFilter
			want string
		}{
			"all, archived left out":     {IssueFilter{}, "Fix the login bug|Write 100% docs"},
			"an archived project, named": {IssueFilter{ProjectID: archived.ID}, "Login in the old app"},
			"projects, named":            {IssueFilter{ProjectIDs: []int64{archived.ID, 424242}}, "Login in the old app"},
			"words":                      {IssueFilter{TitleKey: "login"}, "Fix the login bug"},
			"a percent sign":             {IssueFilter{TitleKey: "100%"}, "Write 100% docs"},
			"an identifier":              {IssueFilter{Key: "ENG", Number: b.Number}, "Write 100% docs"},
			"another team's key":         {IssueFilter{Key: "OPS", Number: b.Number}, ""},
			"a status":                   {IssueFilter{Statuses: []projectmodel.IssueStatus{projectmodel.IssueStatusOngoing}}, "Write 100% docs"},
			"a priority":                 {IssueFilter{Priorities: []projectmodel.IssuePriority{projectmodel.IssuePriorityUrgent}}, "Fix the login bug"},
			"assigned to Bob":            {IssueFilter{AssigneeID: pjBob}, "Fix the login bug|Write 100% docs"},
			"unassigned":                 {IssueFilter{AssigneeID: -1}, ""},
			"worked on by Bob":           {IssueFilter{WorkedByUserID: pjBob}, "Write 100% docs"},
			"under a":                    {IssueFilter{ParentID: a.ID}, "Write 100% docs"},
			"top level":                  {IssueFilter{TopLevel: true}, "Fix the login bug"},
			"in a milestone":             {IssueFilter{MilestoneID: 74}, "Write 100% docs"},
			"a page":                     {IssueFilter{Limit: 1}, "Fix the login bug"},
			"after the first":            {IssueFilter{After: a.ID}, "Write 100% docs"},
			"after no issue":             {IssueFilter{After: 424242}, ""},
		} {
			if got := ids(c.f); got != c.want {
				t.Errorf("%s: %q, want %q", name, got, c.want)
			}
		}
		_ = c
		counts, err := g.r.CountSubIssues(ctx, []int64{a.ID, b.ID})
		if err != nil || len(counts) != 1 || counts[0].ParentID != a.ID || counts[0].Total != 1 || counts[0].Completed != 0 {
			t.Errorf("sub-issues counted: %+v, %v", counts, err)
		}
		if none, err := g.r.CountSubIssues(ctx, nil); err != nil || len(none) != 0 {
			t.Errorf("none counted: %v, %v", none, err)
		}
		pc, err := g.r.ProjectIssueCounts(ctx, []int64{g.p.ID})
		if err != nil || len(pc) != 2 {
			t.Errorf("project counts %+v, %v", pc, err)
		}
		if none, err := g.r.ProjectIssueCounts(ctx, nil); err != nil || len(none) != 0 {
			t.Errorf("no project counted: %v, %v", none, err)
		}
		w, err := g.r.ProjectWorkers(ctx, []int64{g.p.ID, archived.ID})
		if err != nil || len(w) != 1 || w[0].UserID != pjBob || w[0].Name != "Bob" || w[0].ProjectID != g.p.ID {
			t.Errorf("workers %+v, %v", w, err)
		}
		if none, err := g.r.ProjectWorkers(ctx, nil); err != nil || len(none) != 0 {
			t.Errorf("no project's workers: %v, %v", none, err)
		}
		teams, err := g.r.ListIssueTeams(ctx, []int64{a.ID, 424242})
		if err != nil || len(teams) != 1 || teams[0].TeamID != 1 {
			t.Errorf("issue teams %+v, %v", teams, err)
		}
	})
}

func TestIssueHistoryNamesItsValues(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBackend, UserID: pjAlice})
		g.db.Create(&projectmodel.ProjectMilestone{ID: 75, TeamID: 1, ProjectID: q.ID, Name: "Beta", Version: 1})
		parent := g.issue(t, q.ID, "Parent", nil)
		iss := g.issue(t, g.p.ID, "Named", nil)
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		g.status(t, ctx, task.ID, "completed", 1)
		row, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, g.now(t, iss.ID).Version), IssueUpdate{ProjectID: &q.ID}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, row.Version), IssueUpdate{MilestoneID: ref(int64(75)), ParentID: &parent.ID}, 0); err != nil {
			t.Fatal(err)
		}
		// A linked task's title shows while it works on the issue.
		linked, err := g.r.ListIssueActivities(ctx, iss.ID, 3, 0)
		if err != nil || len(linked) != 3 || linked[2].TaskTitle != "t" {
			t.Fatalf("while linked: %+v, %v", linked, err)
		}
		if err := g.r.UnlinkIssueTask(ctx, issueChange(iss.ID, 0), task.ID); err != nil {
			t.Fatal(err)
		}
		rows, err := g.r.ListIssueActivities(ctx, iss.ID, 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range rows {
			got = append(got, fmt.Sprintf("%s:%s>%s#%d>%d[%s|%s] by %s", a.Action, a.FromName, a.ToName, a.FromNumber, a.ToNumber, a.TaskTitle, a.TeamWorkspaceName, a.ActorName))
		}
		want := []string{
			"created:>#0>0[|] by Alice",
			"assigneeChanged:>Alice#0>0[|] by Alice",
			"taskLinked:>#0>0[|Backend] by Alice",
			"statusChanged:>#0>0[|] by Alice",
			"statusChanged:>#0>0[|] by Alice",
			"projectChanged:P>Q#0>0[|] by Alice",
			"parentChanged:>#0>" + fmt.Sprint(parent.Number) + "[|] by Alice",
			"milestoneChanged:>Beta#0>0[|] by Alice",
			// Off the issue, the task's title is its owner's again.
			"taskUnlinked:>#0>0[|Backend] by Alice",
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("history\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		page, err := g.r.ListIssueActivities(ctx, iss.ID, 2, rows[1].ID)
		if err != nil || len(page) != 2 || page[0].ID != rows[2].ID {
			t.Errorf("a page after the second: %+v, %v", page, err)
		}
	})
}

// Every query on issues reads through an index: none scans a table.
func TestIssueQueriesUseIndexes(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "sqlite" {
			t.Skip("the plans are SQLite's")
		}
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Plan", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		type stmt struct {
			sql  string
			vars []any
		}
		var sent []stmt
		capture := func(tx *gorm.DB) {
			sent = append(sent, stmt{tx.Statement.SQL.String(), append([]any(nil), tx.Statement.Vars...)})
		}
		for _, cb := range []func() error{
			func() error { return g.db.Callback().Query().After("gorm:query").Register("test:plan", capture) },
			func() error { return g.db.Callback().Row().After("gorm:row").Register("test:plan", capture) },
			func() error { return g.db.Callback().Update().After("gorm:update").Register("test:plan", capture) },
			func() error { return g.db.Callback().Delete().After("gorm:delete").Register("test:plan", capture) },
		} {
			if err := cb(); err != nil {
				t.Fatal(err)
			}
		}
		defer func() {
			_ = g.db.Callback().Query().Remove("test:plan")
			_ = g.db.Callback().Row().Remove("test:plan")
			_ = g.db.Callback().Update().Remove("test:plan")
			_ = g.db.Callback().Delete().Remove("test:plan")
		}()
		for _, tc := range []struct {
			name string
			call func() error
		}{
			{"an issue", func() error { _, err := g.r.GetIssue(ctx, pjAlice, 1, iss.ID); return err }},
			{"an issue by number", func() error { _, err := g.r.GetIssueByNumber(ctx, pjAlice, 1, iss.Number); return err }},
			{"a project's issues", func() error {
				_, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, ProjectID: g.p.ID, Limit: 20, After: iss.ID})
				return err
			}},
			{"assigned to Bob", func() error {
				_, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, ProjectID: g.p.ID, AssigneeID: pjBob, Limit: 20})
				return err
			}},
			{"worked on by Alice", func() error {
				_, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, ProjectID: g.p.ID, WorkedByUserID: pjAlice, Limit: 20})
				return err
			}},
			{"under a parent", func() error {
				_, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, ProjectID: g.p.ID, ParentID: iss.ID, Limit: 20})
				return err
			}},
			{"sub-issues counted", func() error { _, err := g.r.CountSubIssues(ctx, []int64{iss.ID}); return err }},
			{"an issue's tasks", func() error { _, err := g.r.ListIssueTasks(ctx, iss.ID); return err }},
			{"an issue's history", func() error { _, err := g.r.ListIssueActivities(ctx, iss.ID, 20, 0); return err }},
			{"projects counted", func() error { _, err := g.r.ProjectIssueCounts(ctx, []int64{g.p.ID}); return err }},
			{"projects' workers", func() error { _, err := g.r.ProjectWorkers(ctx, []int64{g.p.ID}); return err }},
			{"a task moving", func() error {
				_, err := g.r.UpdateTask(ctx, model.Task{ID: task.ID, Status: "ongoing", UpdatedAt: teamT0}, "Status")
				return err
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sent = nil
				if err := tc.call(); err != nil {
					t.Fatal(err)
				}
				for _, st := range sent {
					if !strings.Contains(st.sql, "issue") {
						continue
					}
					rows, err := g.db.Raw("EXPLAIN QUERY PLAN "+st.sql, st.vars...).Rows()
					if err != nil {
						t.Fatal(err)
					}
					var plan []string
					for rows.Next() {
						var id, parent, unused int
						var detail string
						if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
							t.Fatal(err)
						}
						plan = append(plan, detail)
					}
					rows.Close()
					for _, step := range plan {
						if strings.HasPrefix(step, "SCAN ") && !strings.Contains(step, "CONSTANT ROW") {
							t.Errorf("the plan scans: %q (plan %v, for %s)", step, plan, st.sql)
						}
					}
				}
			})
		}
	})
}

// holdIssueLock runs call while another transaction holds the row of table
// id and, in it, makes the change during: call must wait for that lock,
// then see the change. On Postgres only: the app opens SQLite with every
// transaction immediate, one writer at a time.
func holdIssueLock(t *testing.T, db *gorm.DB, table string, id int64, during func(tx *gorm.DB) error, call func() error) error {
	t.Helper()
	tx := db.Begin()
	if err := tx.Exec("UPDATE "+table+" SET id = id WHERE id = ?", id).Error; err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		tx.Rollback()
		t.Fatalf("the change did not wait for the %s row: %v", table, err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := during(tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the change never finished")
		return nil
	}
}

// Each change takes its rows in the one order, task rows, then the
// project's, then the issues', and so waits for, and sees, a change that
// holds one of them.
func TestIssueChangesWaitForTheirLocks(t *testing.T) {
	ctx := context.Background()
	openTask := func(issueID int64) func(tx *gorm.DB) error {
		return func(tx *gorm.DB) error {
			return tx.Create(&model.Task{ID: testIDs(), UserID: pjBob, WorkspaceID: pjBobs, Title: "other", Status: "ongoing", IssueID: issueID}).Error
		}
	}
	for name, c := range map[string]func(t *testing.T, g issueRig) error{
		// issue: a second task starting waits for the first's issue row.
		"work on it, the issue": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Busy", nil)
			err := holdIssueLock(t, g.db, "issues", iss.ID, openTask(iss.ID), func() error { _, err := g.workOn(ctx, iss.ID, pjBackend, pjAlice); return err })
			var open *IssueOpenTask
			if !errors.As(err, &open) {
				return fmt.Errorf("got %v, want IssueOpenTask", err)
			}
			return nil
		},
		// issue: a status set by hand waits for a task starting.
		"a status by hand, the issue": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Busy", nil)
			done := projectmodel.IssueStatusCompleted
			err := holdIssueLock(t, g.db, "issues", iss.ID, openTask(iss.ID), func() error {
				_, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, 1), IssueUpdate{Status: &done}, 0)
				return err
			})
			if !errors.Is(err, ErrIssueTaskOpen) {
				return fmt.Errorf("got %v, want ErrIssueTaskOpen", err)
			}
			return nil
		},
		// task, then issue: a task moving waits for the issue's row, and
		// the issue follows it once the other change is in.
		"a task moving, the issue": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Follow", nil)
			task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
			err := holdIssueLock(t, g.db, "issues", iss.ID, func(tx *gorm.DB) error {
				return tx.Model(&projectmodel.Issue{}).Where("id = ?", iss.ID).UpdateColumn("title", "Held").Error
			}, func() error {
				_, err := g.r.UpdateTask(ctx, model.Task{ID: task.ID, Status: "ongoing", UpdatedAt: teamT0}, "Status")
				return err
			})
			if now := g.now(t, iss.ID); err != nil || now.Status != projectmodel.IssueStatusOngoing || now.Title != "Held" {
				return fmt.Errorf("got %v and %+v", err, now)
			}
			return nil
		},
		// task, then project: a move waits for its tasks' rows, then sees
		// one moved off the project.
		"a move, the tasks": func(t *testing.T, g issueRig) error {
			q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
			g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBackend, UserID: pjAlice})
			iss := g.issue(t, g.p.ID, "Move", nil)
			task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
			err := holdIssueLock(t, g.db, "tasks", task.ID, func(tx *gorm.DB) error {
				return tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("workspace_id", pjBobs).Error
			}, func() error {
				_, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, g.now(t, iss.ID).Version), IssueUpdate{ProjectID: &q.ID}, 0)
				return err
			})
			if !errors.Is(err, ErrIssueTasksElsewhere) {
				return fmt.Errorf("got %v, want ErrIssueTasksElsewhere", err)
			}
			return nil
		},
		// project, then issue: a creation waits for the project's row, then
		// counts the issue the other added.
		"a creation, the project": func(t *testing.T, g issueRig) error {
			err := holdIssueLock(t, g.db, "projects", g.p.ID, func(tx *gorm.DB) error {
				return tx.Create(&projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Number: 99, Title: "first"}).Error
			}, func() error {
				_, err := g.r.CreateIssue(ctx, projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Title: "second", CreatorUserID: pjAlice}, 1)
				return err
			})
			if !capReached(err, CapIssues, 1) {
				return fmt.Errorf("got %v, want the issues cap of 1", err)
			}
			return nil
		},
		// project, then issue: a move waits for the new project's row, then
		// sees it archived.
		"a move, the project": func(t *testing.T, g issueRig) error {
			q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
			iss := g.issue(t, g.p.ID, "Move", nil)
			err := holdIssueLock(t, g.db, "projects", q.ID, func(tx *gorm.DB) error {
				return tx.Model(&projectmodel.Project{}).Where("id = ?", q.ID).UpdateColumn("status", projectmodel.ProjectStatusArchived).Error
			}, func() error {
				_, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, 1), IssueUpdate{ProjectID: &q.ID}, 0)
				return err
			})
			if !errors.Is(err, ErrProjectArchived) {
				return fmt.Errorf("got %v, want ErrProjectArchived", err)
			}
			return nil
		},
		// project, then issue: working on it from a new workspace waits for
		// the project's row, then counts the workspace the other added.
		"work on it, the project": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Map", nil)
			g.db.Where("project_id = ?", g.p.ID).Delete(&projectmodel.ProjectWorkspace{})
			err := holdIssueLock(t, g.db, "projects", g.p.ID, func(tx *gorm.DB) error {
				return tx.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, WorkspaceID: pjBackend, UserID: pjAlice}).Error
			}, func() error {
				_, err := g.r.CreateIssueTask(ctx, model.Task{ID: testIDs(), UserID: pjBob, WorkspaceID: pjBobs, Status: "notstarted"},
					IssueWork{TeamID: 1, IssueID: iss.ID, MapID: testIDs(), MaxWorkspaces: 1, At: teamT0})
				return err
			})
			if !capReached(err, CapProjectWorkspaces, 1) {
				return fmt.Errorf("got %v, want the workspaces cap of 1", err)
			}
			return nil
		},
		// task, then issue: a project deleted waits for its issues' tasks.
		"a project deleted, the tasks": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Doomed", nil)
			task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
			pr, _ := g.r.GetProject(ctx, pjAlice, 1, g.p.ID)
			err := holdIssueLock(t, g.db, "tasks", task.ID, func(tx *gorm.DB) error {
				return tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("title", "held").Error
			}, func() error { return g.r.DeleteProject(ctx, projectChange(g.p.ID, 0, pr.Version)) })
			if err != nil || g.taskIssue(task.ID) != 0 {
				return fmt.Errorf("got %v, the task on %d", err, g.taskIssue(task.ID))
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachIssueDB(t, func(t *testing.T, g issueRig) {
				if g.db.Dialector.Name() != "postgres" {
					t.Skip("SQLite takes one writer at a time")
				}
				if err := c(t, g); err != nil {
					t.Error(err)
				}
			})
		})
	}
}

// freshIssueRig is an issue rig on a new in-memory SQLite database.
func freshIssueRig(t *testing.T) issueRig {
	t.Helper()
	db := openTeamDB(t, sqlite.Open("file::memory:"))
	if err := db.AutoMigrate(teamTables...); err != nil {
		t.Fatal(err)
	}
	r := newTestRepo(db)
	if err := r.CreateTeam(context.Background(), model.Team{ID: 1, Name: "core", CreatedAt: teamT0}, model.TeamMember{ID: 1, TeamID: 1, UserID: pjAlice}, act()); err != nil {
		t.Fatal(err)
	}
	return newIssueRig(t, db, r)
}

// A failure of any statement an issue change, read or clean-up sends is
// returned, whichever it is. Each case readies its rows, then calls arm.
func TestIssueEveryStatementFailure(t *testing.T) {
	ctx := context.Background()
	type step = func(t *testing.T, g issueRig, arm func()) error
	// family is an issue with a sub-issue in a milestone, each with a task
	// working on it, and an issue that has neither.
	type family struct{ parent, sub, lone IssueRow }
	newFamily := func(t *testing.T, g issueRig) family {
		g.db.Create(&projectmodel.ProjectMilestone{ID: 76, TeamID: 1, ProjectID: g.p.ID, Name: "m", Version: 1})
		f := family{parent: g.issue(t, g.p.ID, "Parent", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })}
		f.sub = g.issue(t, g.p.ID, "Sub", func(i *projectmodel.Issue) { i.ParentID = f.parent.ID; i.MilestoneID = 76 })
		f.lone = g.issue(t, g.p.ID, "Lone", nil)
		g.mustWorkOn(t, ctx, f.parent.ID, pjBobs, pjBob)
		g.mustWorkOn(t, ctx, f.sub.ID, pjBackend, pjAlice)
		// The parent waits on Lone, and on an issue of another project.
		g.block(t, f.parent.ID, f.lone.ID)
		q := newProject(t, g.r, "Elsewhere", projectmodel.ProjectStatusOngoing)
		g.block(t, f.parent.ID, g.issue(t, q.ID, "Elsewhere", nil).ID)
		return f
	}
	for name, call := range map[string]step{
		"create": func(t *testing.T, g issueRig, arm func()) error {
			parent := g.issue(t, g.p.ID, "Parent", nil)
			g.db.Create(&projectmodel.ProjectMilestone{ID: 76, TeamID: 1, ProjectID: g.p.ID, Name: "m", Version: 1})
			arm()
			_, err := g.r.CreateIssue(ctx, projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Title: "x", CreatorUserID: pjAlice,
				ParentID: parent.ID, MilestoneID: 76, AssigneeUserID: pjBob}, 9)
			return err
		},
		"reads": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			arm()
			if _, err := g.r.GetIssue(ctx, pjAlice, 1, f.parent.ID); err != nil {
				return err
			}
			if _, err := g.r.GetIssueByNumber(ctx, pjAlice, 1, f.parent.Number); err != nil {
				return err
			}
			if _, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, WorkedByUserID: pjBob, After: f.parent.ID, Limit: 9}); err != nil {
				return err
			}
			if _, err := g.r.CountSubIssues(ctx, []int64{f.parent.ID}); err != nil {
				return err
			}
			if _, err := g.r.ListIssueTasks(ctx, f.parent.ID); err != nil {
				return err
			}
			if _, err := g.r.ListIssueActivities(ctx, f.parent.ID, 9, 0); err != nil {
				return err
			}
			if _, err := g.r.ProjectIssueCounts(ctx, []int64{g.p.ID}); err != nil {
				return err
			}
			if _, err := g.r.ProjectWorkers(ctx, []int64{g.p.ID}); err != nil {
				return err
			}
			_, err := g.r.ListIssueTeams(ctx, []int64{f.parent.ID})
			return err
		},
		"move with its sub-issues": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
			g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBackend, UserID: pjAlice})
			g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: q.ID, WorkspaceID: pjBobs, UserID: pjBob})
			v := g.now(t, f.parent.ID).Version
			arm()
			_, err := g.r.UpdateIssue(ctx, issueChange(f.parent.ID, v), IssueUpdate{ProjectID: &q.ID}, 9)
			return err
		},
		"every field": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			top := g.issue(t, g.p.ID, "Top", nil)
			high, done := projectmodel.IssuePriorityHigh, projectmodel.IssueStatusCompleted
			arm()
			_, err := g.r.UpdateIssue(ctx, issueChange(f.lone.ID, 1), IssueUpdate{Title: ref("t"), Priority: &high, Status: &done,
				AssigneeUserID: ref(pjBob), ParentID: &top.ID, MilestoneID: ref(int64(76))}, 0)
			return err
		},
		"a status while a task is open": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			done := projectmodel.IssueStatusCompleted
			v := g.now(t, f.sub.ID).Version
			arm()
			_, err := g.r.UpdateIssue(ctx, issueChange(f.sub.ID, v), IssueUpdate{Status: &done}, 0)
			if errors.Is(err, ErrIssueTaskOpen) {
				return nil
			}
			return err
		},
		"delete": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			v := g.now(t, f.parent.ID).Version
			arm()
			return g.r.DeleteIssue(ctx, issueChange(f.parent.ID, v))
		},
		"work on it, putting the workspace on the project": func(t *testing.T, g issueRig, arm func()) error {
			iss := g.issue(t, g.p.ID, "Map", nil)
			arm()
			_, err := g.r.CreateIssueTask(ctx, model.Task{ID: testIDs(), UserID: pjBob, WorkspaceID: pjBobs, Status: "notstarted"},
				IssueWork{TeamID: 1, IssueID: iss.ID, MapID: testIDs(), MaxWorkspaces: 9, At: teamT0})
			return err
		},
		"work on it while a task is open": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			arm()
			_, err := g.workOn(ctx, f.sub.ID, pjBackend, pjAlice)
			var open *IssueOpenTask
			if errors.As(err, &open) {
				return nil
			}
			return err
		},
		"unlink": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			task := g.now(t, f.sub.ID).TaskID
			arm()
			return g.r.UnlinkIssueTask(ctx, issueChange(f.sub.ID, 0), task)
		},
		"a task moving": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			task := g.now(t, f.sub.ID).TaskID
			arm()
			_, err := g.r.UpdateTask(attribution.WithAgent(ctx, attribution.Agent{ID: 5}), model.Task{ID: task, Status: "ongoing", UpdatedAt: teamT0}, "Status")
			return err
		},
		"a task moved off the project": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			task := g.now(t, f.sub.ID).TaskID
			arm()
			_, err := g.r.UpdateTask(ctx, model.Task{ID: task, WorkspaceID: pjPrivate, UpdatedAt: teamT0}, "WorkspaceID")
			return err
		},
		"a task moved within the project": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			task := g.now(t, f.sub.ID).TaskID
			arm()
			_, err := g.r.UpdateTask(ctx, model.Task{ID: task, WorkspaceID: pjFork, UpdatedAt: teamT0}, "WorkspaceID")
			return err
		},
		"a task deleted": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			task := g.now(t, f.sub.ID).TaskID
			arm()
			return g.r.DeleteTask(ctx, pjBackend, task, pjAlice)
		},
		"a workspace archived": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			_, err := g.r.ArchiveWorkspace(ctx, model.Workspace{ID: pjBackend, UserID: pjAlice, Name: "backend", ArchivedAt: &teamT0})
			return err
		},
		"a member leaving": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			return g.db.Transaction(func(tx *gorm.DB) error { return dropMemberProjects(tx, 1, pjBob, pjBob, teamT0) })
		},
		"a share ending": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			return g.db.Transaction(func(tx *gorm.DB) error { return dropWorkspaceProjects(tx, 1, pjBackend, pjAlice, teamT0) })
		},
		"a team's projects": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			return g.db.Transaction(func(tx *gorm.DB) error { return deleteTeamProjects(tx, 1) })
		},
		"a project deleted": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			pr, _ := g.r.GetProject(ctx, pjAlice, 1, g.p.ID)
			arm()
			return g.r.DeleteProject(ctx, projectChange(g.p.ID, 0, pr.Version))
		},
		"a milestone deleted": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			return g.r.DeleteProjectMilestone(ctx, projectChange(g.p.ID, 76, 1))
		},
		"a blocker added": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			arm()
			return g.r.AddIssueBlocker(ctx, issueChange(f.sub.ID, 0), f.lone.ID, 9)
		},
		"a loop refused": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			arm()
			err := g.r.AddIssueBlocker(ctx, issueChange(f.lone.ID, 0), f.parent.ID, 9)
			if cycle := new(IssueBlockerCycle); errors.As(err, &cycle) {
				return nil
			}
			return err
		},
		"a blocker removed": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			arm()
			return g.r.RemoveIssueBlocker(ctx, issueChange(f.parent.ID, 0), f.lone.ID)
		},
		"blocker reads": func(t *testing.T, g issueRig, arm func()) error {
			f := newFamily(t, g)
			blocked := true
			arm()
			if _, _, err := g.r.ListIssueBlockers(ctx, f.parent.ID); err != nil {
				return err
			}
			if _, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, Blocked: &blocked, Limit: 9}); err != nil {
				return err
			}
			_, err := g.r.CountOpenBlockers(ctx, []int64{f.parent.ID})
			return err
		},
		"a workspace in use taken off": func(t *testing.T, g issueRig, arm func()) error {
			newFamily(t, g)
			arm()
			err := g.r.RemoveProjectWorkspace(ctx, projectChange(g.p.ID, pjBackend, 0))
			if errors.Is(err, ErrProjectWorkspaceInUse) {
				return nil
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; ; n++ {
				g := freshIssueRig(t)
				armed, seen := false, 0
				remove := failNthStatement(t, g.db, n, &armed, &seen)
				err := call(t, g, func() { armed = true })
				remove()
				if seen < n {
					if err != nil {
						t.Fatalf("with no failure: %v", err)
					}
					if n == 1 {
						t.Fatal("sent no statement")
					}
					return
				}
				if !errors.Is(err, errTeamDB) {
					t.Fatalf("a failure at statement %d returned %v, want it", n, err)
				}
			}
		})
	}
}

// The edges of the issue following its tasks: ties, no change, and an issue
// gone from under a task.
func TestIssueFollowEdges(t *testing.T) {
	g := freshIssueRig(t)
	ctx := context.Background()
	at := teamT0
	if !laterIssueTask(issueTask{ID: 2, Status: "completed", UpdatedAt: at}, issueTask{ID: 1, Status: "rejected", UpdatedAt: at}) {
		t.Error("of two closed tasks changed at once, the later id is not current")
	}
	set := map[string]any{}
	if setIssueStatus(set, projectmodel.Issue{Status: projectmodel.IssueStatusOngoing}, projectmodel.IssueStatusOngoing, at) ||
		setIssueStatus(set, projectmodel.Issue{}, projectmodel.IssueStatusUnknown, at) || len(set) != 0 {
		t.Errorf("no move set %v", set)
	}
	iss := g.issue(t, g.p.ID, "Still", nil)
	g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
	before := g.now(t, iss.ID)
	if err := followTasks(g.db, before, issueActor{At: at}, 0); err != nil || g.now(t, iss.ID).Version != before.Version {
		t.Errorf("an issue already following its task changed: %v", err)
	}
	if err := followTaskChange(g.db, model.Task{ID: 1, IssueID: 424242}); err != nil {
		t.Errorf("a task whose issue is gone: %v", err)
	}
	orphan := model.Task{ID: testIDs(), UserID: pjAlice, WorkspaceID: pjBackend, Status: "ongoing", IssueID: 424242}
	g.db.Create(&orphan)
	ids, err := unlinkTasks(g.db, g.db.Model(&model.Task{}).Where("id = ?", orphan.ID), issueActor{At: at})
	if err != nil || len(ids) != 1 || g.taskIssue(orphan.ID) != 0 {
		t.Errorf("a task of an issue gone: %v, %v, on %d", ids, err, g.taskIssue(orphan.ID))
	}
	if got := (IssueTaskRow{WorkspaceName: "own"}).ShownIn(); got != "own" {
		t.Errorf("a task in a workspace with no team name is in %q", got)
	}
}

// Every row a change writes to an issue's history names the agent its
// request carries: creating, changing, working on, unlinking, removing a
// link, and a deleted parent's sub-issue.
func TestIssueHistoryNamesTheAgent(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		g.db.Create(&model.Agent{ID: 79, Name: "claude-code"})
		ctx := attribution.WithAgent(context.Background(), attribution.Agent{ID: 79})
		iss, err := g.r.CreateIssue(ctx, projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Title: "Agent", TitleKey: "agent",
			Status: projectmodel.IssueStatusBacklog, CreatorUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}, 0)
		if err != nil {
			t.Fatal(err)
		}
		title := "Agent's"
		if _, err := g.r.UpdateIssue(ctx, issueChange(iss.ID, 1), IssueUpdate{Title: &title}, 0); err != nil {
			t.Fatal(err)
		}
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		if err := g.r.UnlinkIssueTask(ctx, issueChange(iss.ID, 0), task.ID); err != nil {
			t.Fatal(err)
		}
		l := urlLink("https://github.com/o/r/pull/1")
		l.TeamID, l.IssueID = 1, iss.ID
		row, _, err := g.r.AddIssueLink(context.Background(), l, 0, model.PanoDocShare{ID: testIDs(), CreatedAt: teamT0}, act(), teamT0)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.r.RemoveIssueLink(ctx, issueChange(iss.ID, 0), row.ID); err != nil {
			t.Fatal(err)
		}
		agents := func(id int64) []string {
			var rows []projectmodel.IssueActivity
			g.db.Where("issue_id = ?", id).Order("id").Find(&rows)
			out := make([]string, len(rows))
			for i, a := range rows {
				out[i] = fmt.Sprintf("%s %d", a.Action, a.AgentID)
			}
			return out
		}
		// The link was added with no agent.
		want := []string{"created 79", "edited 79", "assigneeChanged 79", "taskLinked 79", "statusChanged 79", "taskUnlinked 79", "linkAdded 0", "linkRemoved 79"}
		if got := agents(iss.ID); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("the history's agents %v\nwant %v", got, want)
		}
		sub := g.issue(t, g.p.ID, "Sub", func(i *projectmodel.Issue) { i.ParentID = iss.ID })
		if err := g.r.DeleteIssue(ctx, issueChange(iss.ID, g.now(t, iss.ID).Version)); err != nil {
			t.Fatal(err)
		}
		if got := agents(sub.ID); strings.Join(got, ",") != "created 0,parentChanged 79" {
			t.Errorf("the sub-issue's agents %v", got)
		}
	})
}
