// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
)

// theirIssue is team 2's project and issue, with Alice a member of team 2
// too, and a task of Alice's in her backend working on that issue.
func theirIssue(t *testing.T, g issueRig) (projectmodel.Project, projectmodel.Issue, model.Task) {
	t.Helper()
	p := projectmodel.Project{ID: testIDs(), TeamID: 2, Name: "Ops", NameKey: "ops", Status: projectmodel.ProjectStatusOngoing, Version: 1}
	iss := projectmodel.Issue{ID: testIDs(), TeamID: 2, ProjectID: p.ID, Number: 1, Title: "Theirs", TitleKey: "theirs", Version: 1}
	task := model.Task{ID: testIDs(), UserID: pjAlice, WorkspaceID: pjBackend, Title: "t", Status: "ongoing", IssueID: iss.ID, CreatedAt: teamT0, UpdatedAt: teamT0}
	for _, row := range []any{&model.TeamMember{ID: 9, TeamID: 2, UserID: pjAlice, CreatedAt: teamT0}, &p, &iss, &task,
		&model.WorkspaceShare{ID: 9, TeamID: 2, WorkspaceID: pjBackend, UserID: pjAlice, TeamWorkspaceID: 59}} {
		if err := g.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return p, iss, task
}

// Another team's issue, named under team 1, is never read nor changed, even
// by a member of both teams.
func TestIssueOfAnotherTeamUnderOurs(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		g.issue(t, g.p.ID, "Ours", nil)
		theirs, other, task := theirIssue(t, g)
		if _, err := g.r.GetIssue(ctx, pjAlice, 1, other.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("team 2's issue under team 1: %v", err)
		}
		if rows, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, ProjectID: theirs.ID, Limit: 9}); err != nil || len(rows) != 0 {
			t.Errorf("team 1's search in team 2's project: %+v, %v", rows, err)
		}
		if rows, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, After: other.ID, Limit: 9}); err != nil || len(rows) != 0 {
			t.Errorf("team 1's search after team 2's issue: %+v, %v", rows, err)
		}
		title := "Mine now"
		ch := IssueChange{TeamID: 1, UserID: pjAlice, IssueID: other.ID, Version: 1, At: teamT0}
		if _, err := g.r.UpdateIssue(ctx, ch, IssueUpdate{Title: &title}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("team 2's issue updated under team 1: %v", err)
		}
		if err := g.r.UnlinkIssueTask(ctx, ch, task.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a task unlinked from team 2's issue under team 1: %v", err)
		}
		if err := g.r.DeleteIssue(ctx, ch); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("team 2's issue deleted under team 1: %v", err)
		}
		if _, err := g.workOn(ctx, other.ID, pjBackend, pjAlice); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("work on team 2's issue under team 1: %v", err)
		}
		var still int64
		g.db.Model(&projectmodel.Issue{}).Where("id = ? AND title = ?", other.ID, "Theirs").Count(&still)
		if still != 1 || g.taskIssue(task.ID) != other.ID || g.taskCount(other.ID) != 1 {
			t.Errorf("team 2's issue changed: %d, its task on %d", still, g.taskIssue(task.ID))
		}
	})
}

// A task is unlinked only from the issue it works on.
func TestIssueUnlinkNamesTheTasksIssue(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		task := g.mustWorkOn(t, ctx, a.ID, pjBackend, pjAlice)
		if err := g.r.UnlinkIssueTask(ctx, IssueChange{TeamID: 1, UserID: pjAlice, IssueID: b.ID, At: teamT0}, task.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("unlinked through another issue: %v", err)
		}
		if g.taskIssue(task.ID) != a.ID {
			t.Errorf("the task left its issue: %d", g.taskIssue(task.ID))
		}
	})
}

// Ending a workspace's share with team 1 takes its tasks off team 1's
// issues only: its task on team 2's issue stays.
func TestIssueShareEndingKeepsOtherTeamsTasks(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		ours := g.mustWorkOn(t, ctx, g.issue(t, g.p.ID, "Ours", nil).ID, pjBackend, pjAlice)
		_, other, theirs := theirIssue(t, g)
		if _, err := g.r.DeleteWorkspaceShare(ctx, pjBackend, 1, pjAlice, teamVersion(g.db, 1), act(), base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		if g.taskIssue(ours.ID) != 0 || g.taskIssue(theirs.ID) != other.ID {
			t.Errorf("after the share ended: ours on %d, theirs on %d", g.taskIssue(ours.ID), g.taskIssue(theirs.ID))
		}
	})
}

// Work on it maps only a workspace its owner shares with this team, with its
// tasks, and takes no task in an archived one already on the project.
func TestIssueWorkOnItShareCheck(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Work", nil)
		g.db.Create(&model.WorkspaceShare{ID: 8, TeamID: 2, WorkspaceID: pjPrivate, UserID: pjAlice, TeamWorkspaceID: 59})
		g.db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, WorkspaceID: pjArchived, UserID: pjAlice, CreatedAt: teamT0})
		for name, ws := range map[string]int64{"shared by someone else": pjBobs, "shared with another team": pjPrivate, "archived, on the project": pjArchived} {
			if _, err := g.workOn(ctx, iss.ID, ws, pjAlice); !errors.Is(err, ErrWorkspaceTasksHidden) {
				t.Errorf("%s: %v, want ErrWorkspaceTasksHidden", name, err)
			}
		}
		if n := g.taskCount(iss.ID); n != 0 {
			t.Errorf("%d tasks started", n)
		}
	})
}

// An agent is put on the issue only when it changed the task the issue
// follows; closing an older task leaves the agent as it was. An agent
// asking a question on the task is put on it.
func TestIssueAgentOfTheCurrentTask(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		g.db.Create(&model.Agent{ID: 77, Name: "claude"})
		iss := g.issue(t, g.p.ID, "Work", nil)
		old := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		g.status(t, ctx, old.ID, "completed", 1)
		cur := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		byAgent := attribution.WithAgent(ctx, attribution.Agent{ID: 77})
		g.status(t, byAgent, old.ID, "rejected", 2)
		if now := g.now(t, iss.ID); now.AgentID != 0 || now.TaskID != cur.ID {
			t.Errorf("an older task closed by an agent: %+v", now)
		}
		ask := model.Message{ID: testIDs(), TaskID: cur.ID, Sender: "agent", Text: "which one?", Metadata: []byte(`{"status":"pending"}`), CreatedAt: teamT0.Add(3 * time.Minute)}
		if err := g.r.CreateMessage(byAgent, ask); err != nil {
			t.Fatal(err)
		}
		if now := g.now(t, iss.ID); now.AgentID != 77 {
			t.Errorf("the agent asked on the current task: %+v", now)
		}
	})
}

// A task moved into a fork of a workspace on the project still works on
// its issue.
func TestIssueTaskMovedIntoAForkStays(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Work", nil)
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		if _, err := g.r.UpdateTask(ctx, model.Task{ID: task.ID, WorkspaceID: pjFork, UpdatedAt: teamT0}, "WorkspaceID"); err != nil {
			t.Fatal(err)
		}
		if g.taskIssue(task.ID) != iss.ID {
			t.Errorf("moved into the fork, the task left its issue")
		}
	})
}

// An issue that has sub-issues is given no parent: sub-issues are one level.
func TestIssueWithSubIssuesTakesNoParent(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		top := g.issue(t, g.p.ID, "Top", nil)
		mid := g.issue(t, g.p.ID, "Mid", nil)
		g.issue(t, g.p.ID, "Leaf", func(i *projectmodel.Issue) { i.ParentID = mid.ID })
		ch := IssueChange{TeamID: 1, UserID: pjAlice, IssueID: mid.ID, Version: mid.Version, At: teamT0}
		if _, err := g.r.UpdateIssue(ctx, ch, IssueUpdate{ParentID: &top.ID}, 0); !errors.Is(err, ErrIssueParent) {
			t.Errorf("parent for an issue with sub-issues: %v", err)
		}
	})
}
