// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"gorm.io/gorm"
)

// Named Project… so CI runs them on Postgres too.

// trigger saves a trigger of user's on event 42 into a workspace or a
// project.
func (g issueRig) trigger(t *testing.T, user, workspace, project int64) (model.EventTrigger, error) {
	t.Helper()
	return g.r.CreateEventTrigger(context.Background(), model.EventTrigger{ID: testIDs(), EventID: 42, UserID: user,
		WorkspaceID: workspace, ProjectID: project, Title: "t", CreatedAt: teamT0, UpdatedAt: teamT0})
}

// mustTrigger is trigger, which must succeed.
func (g issueRig) mustTrigger(t *testing.T, user, workspace, project int64) model.EventTrigger {
	t.Helper()
	tr, err := g.trigger(t, user, workspace, project)
	if err != nil {
		t.Fatalf("trigger of %d into %d/%d: %v", user, workspace, project, err)
	}
	return tr
}

// triggerIDs are the triggers left, in id order.
func triggerIDs(t *testing.T, db *gorm.DB) []int64 {
	t.Helper()
	var ids []int64
	if err := db.Model(&model.EventTrigger{}).Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func sameIDs(got []int64, want ...int64) bool {
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestProjectEventTriggerIsSavedForAMemberOfAnOpenProject(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		archived := newProject(t, g.r, "Old", projectmodel.ProjectStatusArchived)

		tr := g.mustTrigger(t, pjAlice, 0, g.p.ID)
		var row model.EventTrigger
		if err := g.db.First(&row, tr.ID).Error; err != nil || row.ProjectID != g.p.ID || row.WorkspaceID != 0 {
			t.Fatalf("saved %+v, %v", row, err)
		}
		if _, err := g.trigger(t, pjCarol, 0, g.p.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("someone outside the team: %v", err)
		}
		if _, err := g.trigger(t, pjAlice, 0, 999); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a project that is gone: %v", err)
		}
		if _, err := g.trigger(t, pjAlice, 0, archived.ID); !errors.Is(err, ErrProjectArchived) {
			t.Errorf("an archived project: %v", err)
		}
		ws := g.mustTrigger(t, pjAlice, pjBackend, 0)

		// An update copies the project: into one, refused into an archived
		// one, and back to a workspace.
		up := func(id, workspace, project int64) (model.EventTrigger, error) {
			return g.r.UpdateEventTrigger(ctx, id, pjAlice, model.EventTrigger{WorkspaceID: workspace, ProjectID: project, Title: "u"})
		}
		if got, err := up(ws.ID, 0, g.p.ID); err != nil || got.ProjectID != g.p.ID || got.WorkspaceID != 0 {
			t.Errorf("into a project: %+v, %v", got, err)
		}
		if _, err := up(ws.ID, 0, archived.ID); !errors.Is(err, ErrProjectArchived) {
			t.Errorf("into an archived project: %v", err)
		}
		var kept model.EventTrigger
		if err := g.db.First(&kept, ws.ID).Error; err != nil || kept.ProjectID != g.p.ID || kept.Title != "u" {
			t.Errorf("a refused update changed the row: %+v, %v", kept, err)
		}
		if got, err := up(ws.ID, pjBackend, 0); err != nil || got.ProjectID != 0 || got.WorkspaceID != pjBackend {
			t.Errorf("back to a workspace: %+v, %v", got, err)
		}
	})
}

func TestProjectEventTriggerSurvivesTheStartupSweep(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		archived := newProject(t, g.r, "Old", projectmodel.ProjectStatusArchived)
		live := g.mustTrigger(t, pjAlice, pjBackend, 0)
		intoProject := g.mustTrigger(t, pjAlice, 0, g.p.ID)
		bobs := g.mustTrigger(t, pjBob, 0, g.p.ID)
		// Rows the save would refuse, as they could be left from before.
		intoArchived := model.EventTrigger{ID: testIDs(), EventID: 42, UserID: pjAlice, ProjectID: archived.ID, Title: "t"}
		intoGone := model.EventTrigger{ID: testIDs(), EventID: 42, UserID: pjAlice, ProjectID: 999, Title: "t"}
		intoArchivedWorkspace := model.EventTrigger{ID: testIDs(), EventID: 42, UserID: pjAlice, WorkspaceID: pjArchived, Title: "t"}
		intoGoneWorkspace := model.EventTrigger{ID: testIDs(), EventID: 42, UserID: pjAlice, WorkspaceID: 998, Title: "t"}
		for _, row := range []any{&intoArchived, &intoGone, &intoArchivedWorkspace, &intoGoneWorkspace,
			&model.WorkflowStep{ID: testIDs(), WorkflowID: 1, EventID: 42, WorkspaceID: pjBackend, UserID: pjAlice, Title: "s"},
			&model.WorkflowStep{ID: testIDs(), WorkflowID: 1, EventID: 42, WorkspaceID: 998, UserID: pjAlice, Title: "s"}} {
			if err := g.db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		// Bob is no longer in the team, but is still in another one: his
		// trigger into this team's project goes all the same.
		if err := g.db.Where("team_id = 1 AND user_id = ?", pjBob).Delete(&model.TeamMember{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := g.db.Create(&model.TeamMember{ID: 90, TeamID: 2, UserID: pjBob, CreatedAt: teamT0}).Error; err != nil {
			t.Fatal(err)
		}

		n, err := g.r.SystemDeleteOrphanedEventRouting(ctx)
		if err != nil || n != 5 {
			t.Errorf("the sweep deleted %d rows, %v; want 5", n, err)
		}
		if got := triggerIDs(t, g.db); !sameIDs(got, live.ID, intoProject.ID, intoArchived.ID) {
			t.Errorf("left %v, want the live workspace's, the project's and the archived project's (Bob's was %d)", got, bobs.ID)
		}
		var steps int64
		if err := g.db.Model(&model.WorkflowStep{}).Count(&steps).Error; err != nil || steps != 1 {
			t.Errorf("%d steps left, %v", steps, err)
		}
	})
}

func TestProjectEventTriggersGoWithTheirProjectAndTheirOwner(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		alicesP := g.mustTrigger(t, pjAlice, 0, g.p.ID)
		alicesQ := g.mustTrigger(t, pjAlice, 0, q.ID)
		bobsP := g.mustTrigger(t, pjBob, 0, g.p.ID)
		bobsWorkspace := g.mustTrigger(t, pjBob, pjBobs, 0)
		ops, _, err := g.r.CreateProject(ctx, projectmodel.Project{ID: testIDs(), TeamID: 2, Name: "Ops", NameKey: "ops",
			Status: projectmodel.ProjectStatusOngoing, CreatedByUserID: pjCarol, CreatedAt: teamT0, UpdatedAt: teamT0}, "", 0, act(), 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		carols := g.mustTrigger(t, pjCarol, 0, ops.ID)

		// The project deleted: its triggers go.
		if err := g.r.DeleteProject(ctx, projectChange(q.ID, 0, q.Version)); err != nil {
			t.Fatal(err)
		}
		if got := triggerIDs(t, g.db); !sameIDs(got, alicesP.ID, bobsP.ID, bobsWorkspace.ID, carols.ID) {
			t.Errorf("after the project's delete: %v (Alice's into it was %d)", got, alicesQ.ID)
		}

		// Bob leaves: his triggers into the team's projects go, his
		// workspace's stays.
		var team model.Team
		if err := g.db.First(&team, 1).Error; err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := g.r.RemoveTeamMember(ctx, 1, pjBob, pjBob, team.Version, act(), testIDs(), base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		if got := triggerIDs(t, g.db); !sameIDs(got, alicesP.ID, bobsWorkspace.ID, carols.ID) {
			t.Errorf("after Bob left: %v", got)
		}

		// The team deleted: every trigger into its projects goes, and no
		// other team's.
		if err := g.db.First(&team, 1).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := g.r.DeleteTeam(ctx, 1, pjAlice, team.Version, act(), base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		if got := triggerIDs(t, g.db); !sameIDs(got, bobsWorkspace.ID, carols.ID) {
			t.Errorf("after the team's delete: %v", got)
		}
	})
}

// A trigger into a project takes the team's row, then the project's: a
// member leaving, or the project archived, while it waits makes it fail.
func TestProjectEventTriggerSaveWaitsForItsLocks(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "postgres" {
			t.Skip("SQLite takes one writer at a time")
		}
		save := func() error { _, err := g.trigger(t, pjBob, 0, g.p.ID); return err }
		err := holdIssueLock(t, g.db, "projects", g.p.ID, func(tx *gorm.DB) error {
			return tx.Model(&projectmodel.Project{}).Where("id = ?", g.p.ID).Update("status", projectmodel.ProjectStatusArchived).Error
		}, save)
		if !errors.Is(err, ErrProjectArchived) {
			t.Errorf("a save waiting for the project's row while it was archived: %v", err)
		}
		if err := g.db.Model(&projectmodel.Project{}).Where("id = ?", g.p.ID).Update("status", projectmodel.ProjectStatusOngoing).Error; err != nil {
			t.Fatal(err)
		}
		err = holdIssueLock(t, g.db, "teams", 1, func(tx *gorm.DB) error {
			return tx.Where("team_id = 1 AND user_id = ?", pjBob).Delete(&model.TeamMember{}).Error
		}, save)
		if !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a save waiting for the team's row while its owner left: %v", err)
		}
		if got := triggerIDs(t, g.db); len(got) != 0 {
			t.Errorf("saved %v", got)
		}
	})
}

func TestProjectEventTriggerSaveFailures(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "sqlite" {
			t.Skip("one dialect proves the error paths")
		}
		// The team's row gone under a project that names it.
		if err := g.db.Create(&projectmodel.Project{ID: testIDs(), TeamID: 77, Name: "orphan", Status: projectmodel.ProjectStatusOngoing}).Error; err != nil {
			t.Fatal(err)
		}
		var orphan projectmodel.Project
		if err := g.db.Where("team_id = 77").First(&orphan).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := g.trigger(t, pjAlice, 0, orphan.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a project whose team is gone: %v", err)
		}
		// A write that fails after the checks rolls back.
		g.mustTrigger(t, pjAlice, 0, g.p.ID)
		var dup model.EventTrigger
		if err := g.db.First(&dup).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := g.r.CreateEventTrigger(context.Background(), dup); err == nil {
			t.Error("a duplicate id saved")
		}
	})
}

func TestProjectEventIssuesAreListedForMembers(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		a, err := g.r.CreateTriggeredIssue(ctx, projectmodel.Issue{ID: testIDs(), ProjectID: g.p.ID, Title: "a", TitleKey: "a", TriggerID: 42,
			Status: projectmodel.IssueStatusNotStarted, CreatorUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}, 0)
		if err != nil || a.TeamID != 1 || a.TeamKey != "ENG" || a.Number != 1 {
			t.Fatalf("created %+v, %v", a, err)
		}
		b, err := g.r.CreateTriggeredIssue(ctx, projectmodel.Issue{ID: testIDs(), ProjectID: g.p.ID, Title: "b", TitleKey: "b", TriggerID: 42,
			Status: projectmodel.IssueStatusNotStarted, CreatorUserID: pjAlice, CreatedAt: teamT0.Add(1), UpdatedAt: teamT0}, 0)
		if err != nil {
			t.Fatal(err)
		}
		g.issue(t, g.p.ID, "by hand", nil)
		if _, err := g.r.CreateTriggeredIssue(ctx, projectmodel.Issue{ID: testIDs(), ProjectID: 999, Title: "x", CreatorUserID: pjAlice}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("into a project that is gone: %v", err)
		}

		rows, err := g.r.ListEventIssues(ctx, pjBob, 42)
		if err != nil || len(rows) != 2 || rows[0].ID != b.ID || rows[1].ID != a.ID || rows[0].ProjectName != "P" {
			t.Errorf("Bob's list is %+v, %v", rows, err)
		}
		if rows, err := g.r.ListEventIssues(ctx, pjCarol, 42); err != nil || len(rows) != 0 {
			t.Errorf("Carol's list is %+v, %v", rows, err)
		}
	})
}

// The new statements on event triggers and issues read through an index.
func TestProjectEventTriggerQueriesUseIndexes(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "sqlite" {
			t.Skip("the plans are SQLite's")
		}
		ctx := context.Background()
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		g.mustTrigger(t, pjAlice, 0, q.ID)
		type stmt struct {
			sql  string
			vars []any
		}
		var sent []stmt
		capture := func(tx *gorm.DB) {
			sent = append(sent, stmt{tx.Statement.SQL.String(), append([]any(nil), tx.Statement.Vars...)})
		}
		if err := g.db.Callback().Query().After("gorm:query").Register("test:plan", capture); err != nil {
			t.Fatal(err)
		}
		if err := g.db.Callback().Delete().After("gorm:delete").Register("test:plan", capture); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = g.db.Callback().Query().Remove("test:plan")
			_ = g.db.Callback().Delete().Remove("test:plan")
		}()
		for _, tc := range []struct {
			name string
			call func() error
		}{
			{"an event's issues", func() error { _, err := g.r.ListEventIssues(ctx, pjAlice, 42); return err }},
			{"a project's triggers", func() error { return deleteProjectTriggers(g.db, q.ID) }},
			{"a member's triggers into the team's projects", func() error { return deleteTeamProjectTriggers(g.db, 1, pjAlice) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sent = nil
				if err := tc.call(); err != nil {
					t.Fatal(err)
				}
				checked := 0
				for _, st := range sent {
					if !strings.Contains(st.sql, "trigger") {
						continue
					}
					checked++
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
				if checked == 0 {
					t.Error("no statement checked")
				}
			})
		}
	})
}
