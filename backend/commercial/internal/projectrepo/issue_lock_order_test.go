// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"gorm.io/gorm"
)

// holdThenTry holds the row id of table in a transaction, starts call, and
// once it waits, tries the row next of table nextTable with a short lock
// timeout: an error there means call took that row before the one held, in
// the wrong order. The held transaction then commits, and call's result is
// returned.
func holdThenTry(t *testing.T, db *gorm.DB, table string, id int64, nextTable string, next int64, call func() error) error {
	t.Helper()
	return holdIssueLock(t, db, table, id, func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '200ms'").Error; err != nil {
			return err
		}
		if err := tx.Exec("UPDATE "+nextTable+" SET id = id WHERE id = ?", next).Error; err != nil {
			return fmt.Errorf("the change took the %s row before the %s row: %w", nextTable, table, err)
		}
		return nil
	}, call)
}

// The races review of PR 1757 found: each change waits for the row the
// other holds, in the one order (team, workspace, tasks, project, the
// project's workspace, issues), and sees what the other committed.
func TestIssueLockOrderUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	linkTask := func(issueID, workspaceID int64) func(tx *gorm.DB) error {
		return func(tx *gorm.DB) error {
			return tx.Create(&model.Task{ID: testIDs(), UserID: pjAlice, WorkspaceID: workspaceID, Title: "raced", Status: "ongoing", IssueID: issueID}).Error
		}
	}
	projectWorkspace := func(g issueRig, projectID int64) int64 {
		var pw projectmodel.ProjectWorkspace
		g.db.Where("project_id = ? AND workspace_id = ?", projectID, pjBackend).First(&pw)
		return pw.ID
	}
	for name, c := range map[string]func(t *testing.T, g issueRig) error{
		// team: a member leaving meanwhile is no longer one.
		"work on it, the team": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Leaving", nil)
			err := holdIssueLock(t, g.db, "teams", 1, func(tx *gorm.DB) error {
				return tx.Where("team_id = ? AND user_id = ?", 1, pjBob).Delete(&model.TeamMember{}).Error
			}, func() error { _, err := g.workOn(ctx, iss.ID, pjBobs, pjBob); return err })
			if !errors.Is(err, base.ErrNotFound) {
				return fmt.Errorf("got %v, want ErrNotFound", err)
			}
			return nil
		},
		// workspace: one archived meanwhile takes no task.
		"work on it, the workspace": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Archived", nil)
			err := holdIssueLock(t, g.db, "workspaces", pjBackend, func(tx *gorm.DB) error {
				return tx.Model(&model.Workspace{}).Where("id = ?", pjBackend).UpdateColumn("archived_at", teamT0).Error
			}, func() error { _, err := g.workOn(ctx, iss.ID, pjBackend, pjAlice); return err })
			if !errors.Is(err, ErrWorkspaceTasksHidden) {
				return fmt.Errorf("got %v, want ErrWorkspaceTasksHidden", err)
			}
			return nil
		},
		// the project's workspace: one taken off meanwhile is put back on,
		// so the task is never in a workspace off its issue's project.
		"work on it, the project's workspace": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Remapped", nil)
			var res IssueWorkResult
			err := holdIssueLock(t, g.db, "project_workspaces", projectWorkspace(g, g.p.ID), func(tx *gorm.DB) error {
				return tx.Where("project_id = ? AND workspace_id = ?", g.p.ID, pjBackend).Delete(&projectmodel.ProjectWorkspace{}).Error
			}, func() error { var err error; res, err = g.workOn(ctx, iss.ID, pjBackend, pjAlice); return err })
			if err != nil || res.MappedWorkspace != pjBackend {
				return fmt.Errorf("got %v, mapped %d", err, res.MappedWorkspace)
			}
			return nil
		},
		// the project's workspace: taking it off waits for a task being
		// started in it, then counts it.
		"a workspace taken off, the project's workspace": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Busy", nil)
			err := holdIssueLock(t, g.db, "project_workspaces", projectWorkspace(g, g.p.ID), linkTask(iss.ID, pjBackend),
				func() error { return g.r.RemoveProjectWorkspace(ctx, projectChange(g.p.ID, pjBackend, 0)) })
			if !errors.Is(err, ErrProjectWorkspaceInUse) {
				return fmt.Errorf("got %v, want ErrProjectWorkspaceInUse", err)
			}
			return nil
		},
		// issue: one moved to another project meanwhile is a conflict.
		"work on it, an issue moved": func(t *testing.T, g issueRig) error {
			q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
			iss := g.issue(t, g.p.ID, "Moved", nil)
			err := holdIssueLock(t, g.db, "issues", iss.ID, func(tx *gorm.DB) error {
				return tx.Model(&projectmodel.Issue{}).Where("id = ?", iss.ID).Updates(map[string]any{"project_id": q.ID, "version": 2}).Error
			}, func() error { _, err := g.workOn(ctx, iss.ID, pjBackend, pjAlice); return err })
			var vc *base.TeamVersionConflict
			if !errors.As(err, &vc) || vc.Current != 2 || g.taskCount(iss.ID) != 0 {
				return fmt.Errorf("got %v, want a conflict at version 2 and no task", err)
			}
			return nil
		},
		// project: a delete waits for a task being started on one of its
		// issues, then takes it off the issue too.
		"a project deleted, a task started": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Doomed", nil)
			pr, _ := g.r.GetProject(ctx, pjAlice, 1, g.p.ID)
			var raced int64
			err := holdIssueLock(t, g.db, "projects", g.p.ID, func(tx *gorm.DB) error {
				raced = testIDs()
				return tx.Create(&model.Task{ID: raced, UserID: pjAlice, WorkspaceID: pjBackend, Title: "raced", Status: "ongoing", IssueID: iss.ID}).Error
			}, func() error { return g.r.DeleteProject(ctx, projectChange(g.p.ID, 0, pr.Version)) })
			if err != nil || g.taskIssue(raced) != 0 {
				return fmt.Errorf("got %v, the task on %d", err, g.taskIssue(raced))
			}
			return nil
		},
		// a member leaving: their tasks, then the projects they lead, then
		// their issues; never an issue before a project.
		"a member leaving, the project before the issues": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Theirs", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
			g.db.Model(&projectmodel.Project{}).Where("id = ?", g.p.ID).UpdateColumn("lead_user_id", pjBob)
			err := holdThenTry(t, g.db, "projects", g.p.ID, "issues", iss.ID, func() error {
				return g.db.Transaction(func(tx *gorm.DB) error { return dropMemberProjects(tx, 1, pjAlice, pjBob, teamT0) })
			})
			if now := g.now(t, iss.ID); err != nil || now.AssigneeUserID != 0 {
				return fmt.Errorf("got %v, assignee %d", err, now.AssigneeUserID)
			}
			return nil
		},
		// a member leaving: every issue in id order, those they are
		// assigned and those they worked on together.
		"a member leaving, issues in id order": func(t *testing.T, g issueRig) error {
			low := g.issue(t, g.p.ID, "Worked", nil)
			high := g.issue(t, g.p.ID, "Assigned", func(i *projectmodel.Issue) { i.AssigneeUserID = pjBob })
			g.db.Model(&projectmodel.Issue{}).Where("id = ?", low.ID).UpdateColumn("worker_user_id", pjBob)
			err := holdThenTry(t, g.db, "issues", low.ID, "issues", high.ID, func() error {
				return g.db.Transaction(func(tx *gorm.DB) error { return dropMemberProjects(tx, 1, pjAlice, pjBob, teamT0) })
			})
			if err != nil || g.now(t, low.ID).WorkerUserID != 0 || g.now(t, high.ID).AssigneeUserID != 0 {
				return fmt.Errorf("got %v", err)
			}
			return nil
		},
		// the team going: its tasks' rows before its projects'.
		"a team's projects, the tasks before the projects": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Gone", nil)
			task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
			err := holdThenTry(t, g.db, "tasks", task.ID, "projects", g.p.ID, func() error {
				return g.db.Transaction(func(tx *gorm.DB) error { return deleteTeamProjects(tx, 1) })
			})
			if err != nil || g.taskIssue(task.ID) != 0 {
				return fmt.Errorf("got %v, the task on %d", err, g.taskIssue(task.ID))
			}
			return nil
		},
		// sub-issues: one added under an issue being moved is a conflict,
		// never left in the old project.
		"a move, a sub-issue added": func(t *testing.T, g issueRig) error {
			q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
			parent := g.issue(t, g.p.ID, "Parent", nil)
			err := holdIssueLock(t, g.db, "issues", parent.ID, func(tx *gorm.DB) error {
				return tx.Create(&projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, ParentID: parent.ID, Number: 90, Title: "sub", Version: 1}).Error
			}, func() error {
				_, err := g.r.UpdateIssue(ctx, issueChange(parent.ID, parent.Version), IssueUpdate{ProjectID: &q.ID}, 0)
				return err
			})
			var vc *base.TeamVersionConflict
			if !errors.As(err, &vc) || g.now(t, parent.ID).ProjectID != g.p.ID {
				return fmt.Errorf("got %v, want a conflict and no move", err)
			}
			return nil
		},
		// sub-issues: a delete takes the issue's and its sub-issues' rows
		// in id order, a sub-issue older than its parent first.
		"a delete, issues in id order": func(t *testing.T, g issueRig) error {
			sub := g.issue(t, g.p.ID, "Older", nil)
			parent := g.issue(t, g.p.ID, "Newer", nil)
			g.db.Model(&projectmodel.Issue{}).Where("id = ?", sub.ID).UpdateColumn("parent_id", parent.ID)
			err := holdThenTry(t, g.db, "issues", sub.ID, "issues", parent.ID, func() error {
				return g.r.DeleteIssue(ctx, issueChange(parent.ID, parent.Version))
			})
			if err != nil || g.now(t, sub.ID).ParentID != 0 {
				return fmt.Errorf("got %v, sub-issue's parent %d", err, g.now(t, sub.ID).ParentID)
			}
			return nil
		},
		// sub-issues: one added under an issue being deleted is a conflict.
		"a delete, a sub-issue added": func(t *testing.T, g issueRig) error {
			parent := g.issue(t, g.p.ID, "Parent", nil)
			err := holdIssueLock(t, g.db, "issues", parent.ID, func(tx *gorm.DB) error {
				return tx.Create(&projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, ParentID: parent.ID, Number: 91, Title: "sub", Version: 1}).Error
			}, func() error { return g.r.DeleteIssue(ctx, issueChange(parent.ID, parent.Version)) })
			var vc *base.TeamVersionConflict
			if !errors.As(err, &vc) {
				return fmt.Errorf("got %v, want a conflict", err)
			}
			return nil
		},
		// issue: one deleted meanwhile is not found.
		"a delete, the issue deleted": func(t *testing.T, g issueRig) error {
			iss := g.issue(t, g.p.ID, "Twice", nil)
			err := holdIssueLock(t, g.db, "issues", iss.ID, func(tx *gorm.DB) error {
				return tx.Where("id = ?", iss.ID).Delete(&projectmodel.Issue{}).Error
			}, func() error { return g.r.DeleteIssue(ctx, issueChange(iss.ID, iss.Version)) })
			if !errors.Is(err, base.ErrNotFound) {
				return fmt.Errorf("got %v, want ErrNotFound", err)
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

// taskCount is how many tasks work on the issue.
func (g issueRig) taskCount(issueID int64) int64 {
	var n int64
	g.db.Model(&model.Task{}).Where("issue_id = ?", issueID).Count(&n)
	return n
}

// An archived workspace takes no task for an issue, and a task's title
// leaves an issue's history with the task.
func TestIssueReviewEdges(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		iss := g.issue(t, g.p.ID, "Edge", nil)
		if _, err := g.workOn(ctx, iss.ID, pjArchived, pjAlice); !errors.Is(err, ErrWorkspaceTasksHidden) {
			t.Errorf("an archived workspace: %v, want ErrWorkspaceTasksHidden", err)
		}
		task := g.mustWorkOn(t, ctx, iss.ID, pjBackend, pjAlice)
		g.db.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("title", "private plans")
		// Hiding its share's tasks takes the task off the issue.
		if err := g.db.Transaction(func(tx *gorm.DB) error { return dropWorkspaceProjects(tx, 1, pjBackend, pjAlice, teamT0) }); err != nil {
			t.Fatal(err)
		}
		rows, err := g.r.ListIssueActivities(ctx, iss.ID, 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range rows {
			if a.TaskTitle != "" {
				t.Errorf("%s shows the unlinked task's title %q", a.Action, a.TaskTitle)
			}
		}
		// A milestone deleted is collected for each issue it leaves.
		g.db.Create(&projectmodel.ProjectMilestone{ID: 77, TeamID: 1, ProjectID: g.p.ID, Name: "m", Version: 1})
		a := g.issue(t, g.p.ID, "A", func(i *projectmodel.Issue) { i.MilestoneID = 77 })
		b := g.issue(t, g.p.ID, "B", func(i *projectmodel.Issue) { i.MilestoneID = 77 })
		tctx, touched := WithTouchedIssues(ctx)
		if err := g.r.DeleteProjectMilestone(tctx, projectChange(g.p.ID, 77, 1)); err != nil {
			t.Fatal(err)
		}
		if got := touched.IDs(); fmt.Sprint(got) != fmt.Sprint([]int64{a.ID, b.ID}) || g.now(t, a.ID).MilestoneID != 0 || g.now(t, b.ID).Version != 2 {
			t.Errorf("touched %v", got)
		}
		// Text shaped like an identifier finds titles holding it too.
		fix := g.issue(t, g.p.ID, "Fix-2 regression", nil)
		found, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, Key: "FIX", Number: 2, TitleKey: "fix-2", Limit: 9})
		if err != nil || len(found) != 1 || found[0].ID != fix.ID {
			t.Errorf("search fix-2: %+v, %v", found, err)
		}
	})
}
