// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// The people, workspaces and docs of the project tests. Team 1 has Alice (10)
// and Bob (11); Carol (12) is in team 2 only.
const (
	pjAlice, pjBob, pjCarol = int64(10), int64(11), int64(12)
	pjBackend               = int64(100) // Alice's, shared with its tasks
	pjFork                  = int64(101) // a fork of pjBackend
	pjPrivate               = int64(102) // Alice's, not shared
	pjHidden                = int64(103) // Alice's, shared holding its tasks back
	pjArchived              = int64(104) // Alice's, shared and archived
	pjBobs                  = int64(200) // Bob's, shared with its tasks
	pjPlan                  = int64(7)   // Alice's doc, not shared
	pjSpec                  = int64(8)   // Bob's doc, shared with team 1
	pjSecret                = int64(9)   // Bob's doc, not shared
	pjOld                   = int64(6)   // Alice's doc, expired
)

// projectSeed fills forEachTeamDB's team with the people, workspaces, shares
// and docs above, and gives it the issue key key ("" for none).
func projectSeed(t *testing.T, db *gorm.DB, key string) {
	t.Helper()
	archived := teamT0
	for _, row := range []any{
		&model.User{ID: pjAlice, Email: "alice@x.io", Name: "Alice", Picture: "a.png"},
		&model.User{ID: pjBob, Email: "bob@x.io", Name: "Bob"},
		&model.User{ID: pjCarol, Email: "carol@x.io", Name: "Carol"},
		&model.TeamMember{ID: 2, TeamID: 1, UserID: pjBob, CreatedAt: teamT0},
		&model.Team{ID: 2, Name: "ops", Version: 1, IssueKey: "OPS", CreatedAt: teamT0},
		&model.TeamMember{ID: 3, TeamID: 2, UserID: pjCarol, CreatedAt: teamT0},
		&model.Workspace{ID: pjBackend, UserID: pjAlice, Name: "backend"},
		&model.Workspace{ID: pjFork, UserID: pjAlice, Name: "backend-fork", ForkOfID: pjBackend},
		&model.Workspace{ID: pjPrivate, UserID: pjAlice, Name: "private"},
		&model.Workspace{ID: pjHidden, UserID: pjAlice, Name: "hidden"},
		&model.Workspace{ID: pjArchived, UserID: pjAlice, Name: "archived", ArchivedAt: &archived},
		&model.Workspace{ID: pjBobs, UserID: pjBob, Name: "docs"},
		&model.TeamWorkspace{ID: 50, TeamID: 1, Name: "Backend", NameKey: "backend"},
		&model.TeamWorkspace{ID: 52, TeamID: 1, Name: "Docs", NameKey: "docs"},
		&model.WorkspaceShare{ID: 1, TeamID: 1, WorkspaceID: pjBackend, UserID: pjAlice, TeamWorkspaceID: 50},
		&model.WorkspaceShare{ID: 2, TeamID: 1, WorkspaceID: pjHidden, UserID: pjAlice, TeamWorkspaceID: 50, HideTasks: true},
		&model.WorkspaceShare{ID: 3, TeamID: 1, WorkspaceID: pjArchived, UserID: pjAlice, TeamWorkspaceID: 50},
		&model.WorkspaceShare{ID: 4, TeamID: 1, WorkspaceID: pjBobs, UserID: pjBob, TeamWorkspaceID: 52},
		&model.PanoDoc{ID: pjPlan, UserID: pjAlice, Title: "plan", ExpiresAt: teamT0.Add(time.Hour)},
		&model.PanoDoc{ID: pjSpec, UserID: pjBob, Title: "spec", ExpiresAt: teamT0.Add(time.Hour)},
		&model.PanoDoc{ID: pjSecret, UserID: pjBob, Title: "secret", ExpiresAt: teamT0.Add(time.Hour)},
		&model.PanoDoc{ID: pjOld, UserID: pjAlice, Title: "old", ExpiresAt: teamT0.Add(-time.Hour)},
		&model.PanoDocShare{ID: 1, TeamID: 1, DocID: pjSpec, UserID: pjBob, CreatedAt: teamT0},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	if key != "" {
		if err := db.Model(&model.Team{}).Where("id = ?", 1).UpdateColumn("issue_key", key).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// newProject creates a project in team 1 as Alice, with no caps that bind.
func newProject(t *testing.T, r testRepo, name string, status projectmodel.ProjectStatus) ProjectRow {
	t.Helper()
	p, _, err := r.CreateProject(context.Background(), projectmodel.Project{
		ID: testIDs(), TeamID: 1, Name: name, NameKey: strings.ToLower(name), Status: status,
		CreatedByUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0,
	}, "", 0, act(), 100, 0)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return p
}

// capReached reports whether err is the cap named, at limit.
func capReached(err error, name string, limit int64) bool {
	var c *ProjectCapReached
	return errors.As(err, &c) && c.Cap == name && c.Limit == limit
}

func projectChange(projectID, id, version int64) ProjectChange {
	return ProjectChange{TeamID: 1, UserID: pjAlice, ProjectID: projectID, ID: id, Version: version, At: teamT0.Add(time.Minute)}
}

func TestProjectIssueKeyIsSetOnce(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "")
		ctx := context.Background()
		if _, err := r.SetTeamIssueKey(ctx, 1, pjCarol, 1, "ENG", act()); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger setting the key returned %v, want ErrNotFound", err)
		}
		if _, err := r.SetTeamIssueKey(ctx, 1, pjAlice, 9, "ENG", act()); !isConflict(err, 1) {
			t.Errorf("a key set from a stale version returned %v, want a conflict at 1", err)
		}
		next, err := r.SetTeamIssueKey(ctx, 1, pjAlice, 1, "ENG", act())
		if err != nil || next != 2 {
			t.Fatalf("SetTeamIssueKey = %d, %v; want 2", next, err)
		}
		if got := lastActivity(db, 1); got != `team.issueKeySet 10 {"issueKey":"ENG"}` {
			t.Errorf("recorded %q", got)
		}
		// The same key again changes and records nothing, from any version;
		// another is refused.
		if next, err := r.SetTeamIssueKey(ctx, 1, pjAlice, 1, "ENG", act()); err != nil || next != 0 {
			t.Errorf("setting the same key again returned %d, %v; want 0 and no error", next, err)
		}
		if n := len(activities(db, 1)); n != 2 {
			t.Errorf("the log has %d rows, want the creation and one key", n)
		}
		if _, err := r.SetTeamIssueKey(ctx, 1, pjAlice, 3, "OPS", act()); !errors.Is(err, base.ErrIssueKeySet) {
			t.Errorf("another key returned %v, want ErrIssueKeySet", err)
		}
		var team model.Team
		db.First(&team, 1)
		if team.IssueKey != "ENG" || team.Version != 2 {
			t.Errorf("the team has key %q at version %d, want ENG at 2", team.IssueKey, team.Version)
		}
	})
}

func TestProjectCreateNeedsAKeyAndHoldsTheCaps(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "")
		ctx := context.Background()
		p := projectmodel.Project{TeamID: 1, Name: "Alpha", NameKey: "alpha", Status: projectmodel.ProjectStatusBacklog, CreatedByUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}
		create := func(p projectmodel.Project, key string, version, max, active int64) (ProjectRow, int64, error) {
			p.ID = testIDs()
			return r.CreateProject(ctx, p, key, version, act(), max, active)
		}
		if _, _, err := create(p, "", 0, 5, 0); !errors.Is(err, ErrNoIssueKey) {
			t.Errorf("a project in a team with no key returned %v, want ErrNoIssueKey", err)
		}
		stranger := p
		stranger.CreatedByUserID = pjCarol
		if _, _, err := create(stranger, "", 0, 5, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's project returned %v, want ErrNotFound", err)
		}
		if _, _, err := create(stranger, "ENG", 1, 5, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger setting the key returned %v, want ErrNotFound", err)
		}
		if _, _, err := create(p, "ENG", 7, 5, 0); !isConflict(err, 1) {
			t.Errorf("a key from a stale version returned %v, want a conflict at 1", err)
		}
		if _, _, err := r.CreateProject(ctx, projectmodel.Project{ID: testIDs(), TeamID: 9, CreatedByUserID: pjAlice}, "", 0, act(), 5, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a project in a team that is gone returned %v, want ErrNotFound", err)
		}
		led := p
		led.LeadUserID = pjBob
		first, next, err := create(led, "ENG", 1, 3, 2)
		if err != nil || next != 2 {
			t.Fatalf("the first project, setting the key: %d, %v", next, err)
		}
		if first.Version != 1 || first.SortOrder != 1 || first.LeadName != "Bob" || first.CreatorName != "Alice" || first.CreatorPicture != "a.png" {
			t.Errorf("created %+v", first)
		}
		if _, _, err := create(p, "OPS", 2, 3, 2); !errors.Is(err, base.ErrIssueKeySet) {
			t.Errorf("another key on create returned %v, want ErrIssueKeySet", err)
		}
		// The key it has, from a stale version, changes nothing on the team.
		second, next, err := create(p, "ENG", 1, 3, 2)
		if err != nil || next != 0 || second.SortOrder != 2 || teamVersion(db, 1) != 2 {
			t.Fatalf("the second project: sort %v, next %d, %v", second.SortOrder, next, err)
		}
		if _, _, err := create(p, "", 0, 3, 2); !capReached(err, CapActiveProjects, 2) {
			t.Errorf("a third active project returned %v, want the active cap", err)
		}
		archived := p
		archived.Status = projectmodel.ProjectStatusArchived
		if _, _, err := create(archived, "", 0, 3, 2); err != nil {
			t.Errorf("an archived project past the active cap returned %v", err)
		}
		if _, _, err := create(archived, "", 0, 3, 2); !capReached(err, CapProjects, 3) {
			t.Errorf("a fourth project returned %v, want the projects cap", err)
		}
		if _, _, err := create(archived, "", 0, 0, 2); err != nil {
			t.Errorf("a fourth project with no projects cap (0) returned %v", err)
		}
		carol := p
		carol.LeadUserID = pjCarol
		if _, _, err := create(carol, "", 0, 9, 0); !errors.Is(err, ErrLeadNotMember) {
			t.Errorf("a lead from outside the team returned %v, want ErrLeadNotMember", err)
		}
		all, active, err := r.CountTeamProjects(ctx, 1)
		if err != nil || all != 4 || active != 2 {
			t.Errorf("CountTeamProjects = %d, %d, %v; want 4 and 2", all, active, err)
		}
	})
}

func TestProjectGetAndSearch(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		a := newProject(t, r, "Alpha 100%", projectmodel.ProjectStatusOngoing)
		b := newProject(t, r, "Beta", projectmodel.ProjectStatusBacklog)
		c := newProject(t, r, "Gamma", projectmodel.ProjectStatusArchived)
		d := newProject(t, r, "alphabet", projectmodel.ProjectStatusCompleted)
		if got, err := r.GetProject(ctx, pjBob, 1, a.ID); err != nil || got.Name != "Alpha 100%" {
			t.Errorf("a member's GetProject = %+v, %v", got, err)
		}
		if _, err := r.GetProject(ctx, pjCarol, 1, a.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's GetProject returned %v, want ErrNotFound", err)
		}
		if _, err := r.GetProject(ctx, pjCarol, 2, a.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("another team's GetProject returned %v, want ErrNotFound", err)
		}
		names := func(f ProjectFilter) string {
			t.Helper()
			if f.Limit == 0 {
				f.Limit = 10
			}
			f.TeamID = 1
			rows, err := r.SearchProjects(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			out := []string{}
			for _, p := range rows {
				out = append(out, p.Name)
			}
			return strings.Join(out, ",")
		}
		every := []projectmodel.ProjectStatus{projectmodel.ProjectStatusBacklog, projectmodel.ProjectStatusOngoing, projectmodel.ProjectStatusCompleted}
		for name, c := range map[string]struct {
			f    ProjectFilter
			want string
		}{
			"by status":             {ProjectFilter{Statuses: every}, "Alpha 100%,Beta,alphabet"},
			"archived":              {ProjectFilter{Statuses: []projectmodel.ProjectStatus{projectmodel.ProjectStatusArchived}}, "Gamma"},
			"by name":               {ProjectFilter{Statuses: every, NameKey: "alpha"}, "Alpha 100%,alphabet"},
			"a % is a %":            {ProjectFilter{Statuses: every, NameKey: "0%"}, "Alpha 100%"},
			"a page":                {ProjectFilter{Statuses: every, Limit: 2}, "Alpha 100%,Beta"},
			"after a project":       {ProjectFilter{Statuses: every, After: b.ID}, "alphabet"},
			"after one that's gone": {ProjectFilter{Statuses: every, After: 999}, ""},
		} {
			if got := names(c.f); got != c.want {
				t.Errorf("%s: %q, want %q", name, got, c.want)
			}
		}
		// Rows of one sort order are paged by id.
		db.Model(&projectmodel.Project{}).Where("id IN ?", []int64{a.ID, b.ID, c.ID, d.ID}).UpdateColumn("sort_order", 1)
		if got := names(ProjectFilter{Statuses: every, After: a.ID}); got != "Beta,alphabet" {
			t.Errorf("after the first of a tie: %q", got)
		}
	})
}

func TestProjectUpdateAndDelete(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		open := newProject(t, r, "Open", projectmodel.ProjectStatusOngoing)
		done := newProject(t, r, "Done", projectmodel.ProjectStatusCompleted)
		p, err := r.UpdateProject(ctx, projectChange(open.ID, 0, 1), map[string]any{"name": "Opened", "lead_user_id": pjBob}, 1)
		if err != nil || p.Version != 2 || p.Name != "Opened" || p.LeadName != "Bob" || !p.UpdatedAt.Equal(teamT0.Add(time.Minute)) {
			t.Fatalf("UpdateProject = %+v, %v", p, err)
		}
		var vc *base.TeamVersionConflict
		if _, err := r.UpdateProject(ctx, projectChange(open.ID, 0, 1), map[string]any{"name": "x"}, 1); !errors.As(err, &vc) || vc.Current != 2 || vc.Of != "project" {
			t.Errorf("a stale update returned %v, want a project conflict at 2", err)
		}
		if _, err := r.UpdateProject(ctx, projectChange(999, 0, 1), map[string]any{"name": "x"}, 1); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("updating a project that is not there returned %v", err)
		}
		stranger := projectChange(open.ID, 0, 2)
		stranger.UserID = pjCarol
		if _, err := r.UpdateProject(ctx, stranger, map[string]any{"name": "x"}, 1); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's update returned %v", err)
		}
		if _, err := r.UpdateProject(ctx, projectChange(open.ID, 0, 2), map[string]any{"lead_user_id": pjCarol}, 1); !errors.Is(err, ErrLeadNotMember) {
			t.Errorf("a lead from outside returned %v, want ErrLeadNotMember", err)
		}
		// Reopening the done one would make two active, past the cap of 1;
		// a status change of the active one is not reopening.
		if _, err := r.UpdateProject(ctx, projectChange(done.ID, 0, 1), map[string]any{"status": projectmodel.ProjectStatusOngoing}, 1); !capReached(err, CapActiveProjects, 1) {
			t.Errorf("reopening past the cap returned %v", err)
		}
		if _, err := r.UpdateProject(ctx, projectChange(open.ID, 0, 2), map[string]any{"status": projectmodel.ProjectStatusBlocked, "lead_user_id": int64(0)}, 1); err != nil {
			t.Errorf("moving an active project between active statuses returned %v", err)
		}
		if p, _ := r.GetProject(ctx, pjAlice, 1, open.ID); p.LeadUserID != 0 || p.LeadName != "" {
			t.Errorf("the lead was not cleared: %+v", p)
		}
		if _, err := r.UpdateProject(ctx, projectChange(done.ID, 0, 1), map[string]any{"status": projectmodel.ProjectStatusOngoing}, 0); err != nil {
			t.Errorf("reopening with no active cap returned %v", err)
		}

		// A delete takes its milestones, links and workspaces, and nothing of
		// another project.
		for _, id := range []int64{open.ID, done.ID} {
			if _, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: id, Name: "m", CreatedAt: teamT0}, pjAlice, 0); err != nil {
				t.Fatal(err)
			}
			if _, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: id, Kind: projectmodel.LinkKindExternal, URL: "https://x.io", KeyHash: 1, UserID: pjAlice, CreatedAt: teamT0}, 0, model.PanoDocShare{}, act(), teamT0); err != nil {
				t.Fatal(err)
			}
			if _, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: id, WorkspaceID: pjBackend, UserID: pjAlice, CreatedAt: teamT0}, 0); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.DeleteProject(ctx, projectChange(open.ID, 0, 1)); !isConflict(err, 3) {
			t.Errorf("a stale delete returned %v, want a conflict at 3", err)
		}
		if err := r.DeleteProject(ctx, stranger); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's delete returned %v", err)
		}
		if err := r.DeleteProject(ctx, projectChange(open.ID, 0, 3)); err != nil {
			t.Fatal(err)
		}
		for _, m := range []any{&projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{}} {
			var n int64
			db.Model(m).Where("project_id = ?", open.ID).Count(&n)
			var left int64
			db.Model(m).Where("project_id = ?", done.ID).Count(&left)
			if n != 0 || left != 1 {
				t.Errorf("%T: %d rows of the deleted project left and %d of the other, want 0 and 1", m, n, left)
			}
		}
		if err := r.DeleteProject(ctx, projectChange(open.ID, 0, 3)); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("deleting it again returned %v", err)
		}
	})
}

func TestProjectMilestones(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
		add := func(name string, userID, max int64) (projectmodel.ProjectMilestone, error) {
			return r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: name, CreatedAt: teamT0, UpdatedAt: teamT0}, userID, max)
		}
		beta, err := add("Beta", pjAlice, 2)
		if err != nil || beta.Version != 1 || beta.SortOrder != 1 {
			t.Fatalf("the first milestone: %+v, %v", beta, err)
		}
		ga, err := add("GA", pjBob, 2)
		if err != nil || ga.SortOrder != 2 {
			t.Fatalf("the second milestone: %+v, %v", ga, err)
		}
		if _, err := add("RC", pjAlice, 2); !capReached(err, CapProjectMilestones, 2) {
			t.Errorf("a third returned %v, want the milestones cap", err)
		}
		if _, err := add("RC", pjCarol, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's milestone returned %v", err)
		}
		if _, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: 999, Name: "x"}, pjAlice, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a milestone of a project that is not there returned %v", err)
		}
		m, err := r.UpdateProjectMilestone(ctx, projectChange(p.ID, beta.ID, 1), map[string]any{"name": "Beta 2", "sort_order": 3.0})
		if err != nil || m.Name != "Beta 2" || m.Version != 2 {
			t.Fatalf("UpdateProjectMilestone = %+v, %v", m, err)
		}
		var vc *base.TeamVersionConflict
		if _, err := r.UpdateProjectMilestone(ctx, projectChange(p.ID, beta.ID, 1), map[string]any{"name": "x"}); !errors.As(err, &vc) || vc.Current != 2 || vc.Of != "milestone" {
			t.Errorf("a stale milestone update returned %v", err)
		}
		stranger := projectChange(p.ID, beta.ID, 2)
		stranger.UserID = pjCarol
		if _, err := r.UpdateProjectMilestone(ctx, stranger, map[string]any{"name": "x"}); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's milestone update returned %v", err)
		}
		list, err := r.ListProjectMilestones(ctx, p.ID)
		if err != nil || len(list) != 2 || list[0].Name != "GA" || list[1].Name != "Beta 2" {
			t.Errorf("ListProjectMilestones = %+v, %v", list, err)
		}
		if err := r.DeleteProjectMilestone(ctx, projectChange(p.ID, beta.ID, 1)); !isConflict(err, 2) {
			t.Errorf("a stale milestone delete returned %v", err)
		}
		if err := r.DeleteProjectMilestone(ctx, stranger); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's milestone delete returned %v", err)
		}
		if err := r.DeleteProjectMilestone(ctx, projectChange(p.ID, beta.ID, 2)); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteProjectMilestone(ctx, projectChange(p.ID, beta.ID, 2)); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("deleting it again returned %v", err)
		}
		if p2, _ := r.GetProject(ctx, pjAlice, 1, p.ID); p2.Version != 1 {
			t.Errorf("milestone changes moved the project's version to %d", p2.Version)
		}
	})
}

func TestProjectLinks(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
		q := newProject(t, r, "Q", projectmodel.ProjectStatusOngoing)
		link := func(project, user int64, kind projectmodel.LinkKind, target, hash, max int64) (ProjectLinkRow, bool, error) {
			l := projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: project, Kind: kind, TargetID: target, KeyHash: hash, UserID: user, CreatedAt: teamT0}
			if kind != projectmodel.LinkKindPano {
				l.URL, l.Title, l.Provider = "https://github.com/o/r/pull/1", "o/r#1", projectmodel.LinkProviderGitHub
			}
			return r.AddProjectLink(ctx, l, max, model.PanoDocShare{ID: testIDs(), CreatedAt: teamT0}, act(), teamT0)
		}
		pr, shared, err := link(p.ID, pjAlice, projectmodel.LinkKindPullRequest, 0, 1, 3)
		if err != nil || shared || pr.Title != "o/r#1" || pr.AdderName != "Alice" || pr.SortOrder != 1 {
			t.Fatalf("a URL link: %+v, %v, %v", pr, shared, err)
		}
		if _, _, err := link(p.ID, pjAlice, projectmodel.LinkKindPullRequest, 0, 1, 3); !errors.Is(err, ErrProjectLinkExists) {
			t.Errorf("the same link again returned %v, want ErrProjectLinkExists", err)
		}
		if _, _, err := link(p.ID, pjCarol, projectmodel.LinkKindPullRequest, 0, 2, 3); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's link returned %v", err)
		}
		if _, _, err := link(999, pjAlice, projectmodel.LinkKindPullRequest, 0, 2, 3); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a link on a project that is not there returned %v", err)
		}

		// Alice's own doc is shared with the team as it is linked, once.
		before := len(activities(db, 1))
		plan, shared, err := link(p.ID, pjAlice, projectmodel.LinkKindPano, pjPlan, pjPlan, 3)
		if err != nil || !shared || plan.Title != "plan" || plan.TargetID != pjPlan {
			t.Fatalf("Alice's doc: %+v, %v, %v", plan, shared, err)
		}
		var share model.PanoDocShare
		if err := db.Where("team_id = 1 AND doc_id = ?", pjPlan).First(&share).Error; err != nil || share.UserID != pjAlice {
			t.Errorf("the doc is not shared with the team: %+v, %v", share, err)
		}
		if acts := activities(db, 1); len(acts) != before+1 || !strings.HasPrefix(acts[len(acts)-1], model.TeamActivityPanoShared+" 10") {
			t.Errorf("the share was recorded as %v", acts[before:])
		}
		if _, shared, err := link(q.ID, pjAlice, projectmodel.LinkKindPano, pjPlan, pjPlan, 3); err != nil || shared {
			t.Errorf("the doc on another project: shared %v, %v; want no second share", shared, err)
		}
		// Bob's doc shared with the team links; his unshared one, a doc
		// that is gone and one expired, do not.
		if _, _, err := link(p.ID, pjAlice, projectmodel.LinkKindPano, pjSpec, pjSpec, 3); err != nil {
			t.Errorf("a doc shared with the team returned %v", err)
		}
		for name, doc := range map[string]int64{"unshared": pjSecret, "expired": pjOld, "gone": 999} {
			if _, _, err := link(q.ID, pjAlice, projectmodel.LinkKindPano, doc, doc, 3); !errors.Is(err, base.ErrNotFound) {
				t.Errorf("a doc %s returned %v, want ErrNotFound", name, err)
			}
		}
		if _, _, err := link(p.ID, pjAlice, projectmodel.LinkKindPullRequest, 0, 9, 3); !capReached(err, CapProjectLinks, 3) {
			t.Errorf("a fourth link returned %v, want the links cap", err)
		}
		if _, _, err := link(p.ID, pjAlice, projectmodel.LinkKindPullRequest, 0, 1, 3); !errors.Is(err, ErrProjectLinkExists) {
			t.Errorf("a link the project has, at the cap, returned %v, want ErrProjectLinkExists", err)
		}

		// A doc's title is the doc's now, and a doc that expired is left out.
		db.Model(&model.PanoDoc{}).Where("id = ?", pjPlan).UpdateColumn("title", "the plan")
		db.Model(&model.PanoDoc{}).Where("id = ?", pjSpec).UpdateColumn("expires_at", teamT0)
		links, err := r.ListProjectLinks(ctx, p.ID, teamT0)
		if err != nil || len(links) != 2 || links[0].Title != "o/r#1" || links[1].Title != "the plan" {
			t.Errorf("ListProjectLinks = %+v, %v", links, err)
		}
		if err := r.RemoveProjectLink(ctx, ProjectChange{TeamID: 1, UserID: pjCarol, ProjectID: p.ID, ID: plan.ID}); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger's removal returned %v", err)
		}
		if err := r.RemoveProjectLink(ctx, projectChange(p.ID, plan.ID, 0)); err != nil {
			t.Fatal(err)
		}
		if err := r.RemoveProjectLink(ctx, projectChange(p.ID, plan.ID, 0)); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("removing it again returned %v", err)
		}
		// Removing the link does not unshare the doc.
		var n int64
		db.Model(&model.PanoDocShare{}).Where("team_id = 1 AND doc_id = ?", pjPlan).Count(&n)
		if n != 1 {
			t.Error("removing a link unshared its doc")
		}
	})
}

func TestProjectWorkspaces(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
		add := func(user, ws, max int64) (ProjectWorkspaceRow, error) {
			return r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: ws, UserID: user, CreatedAt: teamT0}, max)
		}
		// A fork puts its parent on the project; adding it again answers it.
		w, err := add(pjAlice, pjFork, 2)
		if err != nil || w.WorkspaceID != pjBackend || w.Name != "backend" || w.TeamWorkspaceID != 50 || w.SharedName != "Backend" || w.OwnerName != "Alice" {
			t.Fatalf("a fork: %+v, %v", w, err)
		}
		if again, err := add(pjAlice, pjBackend, 1); err != nil || again.ID != w.ID {
			t.Errorf("adding it again: %+v, %v; want the same row", again, err)
		}
		for name, c := range map[string]struct {
			user, ws int64
			want     error
		}{
			"not shared":           {pjAlice, pjPrivate, ErrWorkspaceTasksHidden},
			"holding tasks back":   {pjAlice, pjHidden, ErrWorkspaceTasksHidden},
			"archived":             {pjAlice, pjArchived, base.ErrNotFound},
			"someone else's":       {pjAlice, pjBobs, base.ErrNotFound},
			"by someone not in it": {pjCarol, pjBackend, base.ErrNotFound},
		} {
			if _, err := add(c.user, c.ws, 0); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		if _, err := add(pjBob, pjBobs, 1); !capReached(err, CapProjectWorkspaces, 1) {
			t.Errorf("past the cap: %v", err)
		}
		if _, err := add(pjBob, pjBobs, 2); err != nil {
			t.Fatal(err)
		}
		if _, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: 999, WorkspaceID: pjBackend, UserID: pjAlice}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a project that is not there: %v", err)
		}
		if _, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 9, ProjectID: p.ID, WorkspaceID: pjBackend, UserID: pjAlice}, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a team that is gone: %v", err)
		}
		list, err := r.ListProjectWorkspaces(ctx, p.ID)
		if err != nil || len(list) != 2 || list[0].Name != "backend" || list[1].Name != "docs" {
			t.Fatalf("ListProjectWorkspaces = %+v, %v", list, err)
		}
		// Only its owner takes it off, by it or its fork.
		bob := ProjectChange{TeamID: 1, UserID: pjBob, ProjectID: p.ID, ID: pjBackend}
		if err := r.RemoveProjectWorkspace(ctx, bob); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("someone else taking it off: %v", err)
		}
		bob.UserID = pjCarol
		if err := r.RemoveProjectWorkspace(ctx, bob); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger taking it off: %v", err)
		}
		if err := r.RemoveProjectWorkspace(ctx, projectChange(p.ID, pjFork, 0)); err != nil {
			t.Fatal(err)
		}
		if err := r.RemoveProjectWorkspace(ctx, projectChange(p.ID, pjBackend, 0)); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("taking it off again: %v", err)
		}
	})
}

// projectParts counts, in team 1, the projects led by someone, the
// workspaces on them and the links to Pano docs, as "led ws links".
func projectParts(db *gorm.DB) [3]int64 {
	var out [3]int64
	db.Model(&projectmodel.Project{}).Where("team_id = 1 AND lead_user_id <> 0").Count(&out[0])
	db.Model(&projectmodel.ProjectWorkspace{}).Where("team_id = 1").Count(&out[1])
	db.Model(&projectmodel.ProjectLink{}).Where("team_id = 1 AND kind = ?", projectmodel.LinkKindPano).Count(&out[2])
	return out
}

// projectWithParts gives team 1 a project led by Bob, with Alice's and
// Bob's workspaces on it and links to Alice's and Bob's docs.
func projectWithParts(t *testing.T, r testRepo) ProjectRow {
	t.Helper()
	ctx := context.Background()
	p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
	p, err := r.UpdateProject(ctx, projectChange(p.ID, 0, 1), map[string]any{"lead_user_id": pjBob}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []projectmodel.ProjectWorkspace{{UserID: pjAlice, WorkspaceID: pjBackend}, {UserID: pjBob, WorkspaceID: pjBobs}} {
		w.ID, w.TeamID, w.ProjectID = testIDs(), 1, p.ID
		if _, err := r.AddProjectWorkspace(ctx, w, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, doc := range []int64{pjPlan, pjSpec} {
		l := projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Kind: projectmodel.LinkKindPano, TargetID: doc, KeyHash: doc, UserID: pjAlice}
		if _, _, err := r.AddProjectLink(ctx, l, 0, model.PanoDocShare{ID: testIDs()}, act(), teamT0); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// Each change that ends what a project's parts rest on takes them with it,
// in its own transaction.
func TestProjectPartsGoWithWhatTheyRestOn(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(t *testing.T, db *gorm.DB, r testRepo) error
		want   [3]int64
	}{
		"Bob is removed": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			_, _, _, err := r.RemoveTeamMember(ctx, 1, pjAlice, pjBob, teamVersion(db, 1), act(), 0, base.TeamSkillCopies{})
			return err
		}, [3]int64{0, 1, 1}},
		"Bob's workspace is unshared": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			_, err := r.DeleteWorkspaceShare(ctx, pjBobs, 1, pjBob, teamVersion(db, 1), act(), base.TeamSkillCopies{})
			return err
		}, [3]int64{1, 1, 2}},
		"Bob's workspace holds its tasks back": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			s := model.WorkspaceShare{ID: testIDs(), TeamID: 1, WorkspaceID: pjBobs, UserID: pjBob, HideTasks: true, CreatedAt: teamT0}
			_, _, err := r.SetWorkspaceShare(ctx, s, model.TeamWorkspace{ID: 52}, testIDs, teamVersion(db, 1), act())
			return err
		}, [3]int64{1, 1, 2}},
		"Bob's workspace shares its memory only": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			s := model.WorkspaceShare{ID: testIDs(), TeamID: 1, WorkspaceID: pjBobs, UserID: pjBob, HideMemory: true, CreatedAt: teamT0}
			_, _, err := r.SetWorkspaceShare(ctx, s, model.TeamWorkspace{ID: 52}, testIDs, teamVersion(db, 1), act())
			return err
		}, [3]int64{1, 2, 2}},
		"Bob's workspace is archived": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			var w model.Workspace
			db.First(&w, pjBobs)
			at := teamT0
			w.ArchivedAt = &at
			_, err := r.ArchiveWorkspace(ctx, w)
			return err
		}, [3]int64{1, 1, 2}},
		"Bob's workspace is deleted": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			return r.DeleteWorkspace(ctx, pjBobs, pjBob)
		}, [3]int64{1, 1, 2}},
		"Bob's doc is unshared": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			_, err := r.DeletePanoDocShare(ctx, pjSpec, 1, pjBob, teamVersion(db, 1), act())
			return err
		}, [3]int64{1, 2, 1}},
		"Bob's doc is deleted": {func(t *testing.T, db *gorm.DB, r testRepo) error {
			_, err := r.DeletePanoDoc(ctx, pjBob, pjSpec)
			return err
		}, [3]int64{1, 2, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
				// What a workspace's or a doc's delete touches besides.
				tables := append(append([]any{}, base.WorkspaceIDTables()...), &model.Message{}, &model.ToolCall{}, &model.PanoFile{}, &model.PanoComment{}, &model.PanoDocTask{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{},
					&model.AgentNote{}, &model.RevokedWorkspace{}, &model.SiteShare{}, &model.SlackTaskThread{}, &model.TaskAgentSession{},
					&model.TaskPlan{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.HourlyTaskLatency{},
					&model.DailyTaskLatency{}, &model.MonthlyTaskLatency{})
				if err := db.AutoMigrate(tables...); err != nil {
					t.Fatal(err)
				}
				projectSeed(t, db, "ENG")
				p := projectWithParts(t, r)
				if got := projectParts(db); got != [3]int64{1, 2, 2} {
					t.Fatalf("before: %v", got)
				}
				if err := c.change(t, db, r); err != nil {
					t.Fatal(err)
				}
				if got := projectParts(db); got != c.want {
					t.Errorf("after: %v, want %v (led, workspaces, doc links)", got, c.want)
				}
				// A lead cleared moves the project's version.
				if got, _ := r.GetProject(ctx, pjAlice, 1, p.ID); c.want[0] == 0 && got.Version != p.Version+1 {
					t.Errorf("the project is at version %d after its lead left, want %d", got.Version, p.Version+1)
				}
			})
		})
	}
}

func TestProjectsGoWithTheTeam(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		p := projectWithParts(t, r)
		if _, err := r.CreateProjectMilestone(context.Background(), projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: "m"}, pjAlice, 0); err != nil {
			t.Fatal(err)
		}
		other, _, err := r.CreateProject(context.Background(), projectmodel.Project{ID: testIDs(), TeamID: 2, Name: "ops", CreatedByUserID: pjCarol}, "", 0, act(), 9, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := dropBlobs(r.DeleteTeam(context.Background(), 1, pjAlice, teamVersion(db, 1), act(), base.TeamSkillCopies{})); err != nil {
			t.Fatal(err)
		}
		for _, m := range []any{&projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{}} {
			var n int64
			db.Model(m).Where("team_id = 1").Count(&n)
			if n != 0 {
				t.Errorf("%d rows of %T outlived the team", n, m)
			}
		}
		if _, err := r.GetProject(context.Background(), pjCarol, 2, other.ID); err != nil {
			t.Errorf("another team's project went too: %v", err)
		}
	})
}

// Every statement a project page or change sends reaches its rows by an
// index: a team's projects are read on every page load.
func TestProjectQueriesUseAnIndex(t *testing.T) {
	ctx := context.Background()
	db := teamDBs(t)["sqlite"]
	r := newTestRepo(db)
	if err := r.CreateTeam(ctx, model.Team{ID: 1, Name: "core", CreatedAt: teamT0}, model.TeamMember{ID: 1, TeamID: 1, UserID: pjAlice}, act()); err != nil {
		t.Fatal(err)
	}
	projectSeed(t, db, "ENG")
	p := projectWithParts(t, r)
	type statement struct {
		sql  string
		vars []any
	}
	var sent []statement
	capture := func(tx *gorm.DB) {
		sent = append(sent, statement{tx.Statement.SQL.String(), append([]any(nil), tx.Statement.Vars...)})
	}
	for _, cb := range []func() error{
		func() error { return db.Callback().Query().After("gorm:query").Register("test:plan", capture) },
		func() error { return db.Callback().Row().After("gorm:row").Register("test:plan", capture) },
		func() error { return db.Callback().Update().After("gorm:update").Register("test:plan", capture) },
		func() error { return db.Callback().Delete().After("gorm:delete").Register("test:plan", capture) },
	} {
		if err := cb(); err != nil {
			t.Fatal(err)
		}
	}
	statuses := []projectmodel.ProjectStatus{projectmodel.ProjectStatusOngoing}
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"a project", func() error { _, err := r.GetProject(ctx, pjAlice, 1, p.ID); return err }},
		{"a team's projects", func() error {
			_, err := r.SearchProjects(ctx, ProjectFilter{TeamID: 1, Statuses: statuses, Limit: 20, After: p.ID})
			return err
		}},
		{"a team's counts", func() error { _, _, err := r.CountTeamProjects(ctx, 1); return err }},
		{"a project's milestones", func() error { _, err := r.ListProjectMilestones(ctx, p.ID); return err }},
		{"a project's links", func() error { _, err := r.ListProjectLinks(ctx, p.ID, teamT0); return err }},
		{"a project's workspaces", func() error { _, err := r.ListProjectWorkspaces(ctx, p.ID); return err }},
		{"a member's parts, as they leave", func() error { return dropMemberProjects(db, 1, pjBob, pjBob, teamT0) }},
		{"a workspace's projects", func() error { return dropWorkspaceProjects(db, 1, pjBobs, pjBob, teamT0) }},
		{"a doc's links", func() error { return dropPanoDocLinks(db, 0, pjSpec) }},
		{"a doc's links in a team", func() error { return dropPanoDocLinks(db, 1, pjSpec) }},
		{"a team's projects, as it goes", func() error { return deleteTeamProjects(db, 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent = nil
			if err := tc.call(); err != nil {
				t.Fatal(err)
			}
			if len(sent) == 0 {
				t.Fatal("sent no statement")
			}
			for _, st := range sent {
				rows, err := db.Raw("EXPLAIN QUERY PLAN "+st.sql, st.vars...).Rows()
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
					if strings.HasPrefix(step, "SCAN ") {
						t.Errorf("the plan scans: %q (plan %v, for %s)", step, plan, st.sql)
					}
				}
			}
		})
	}
}

// holdProjectLock runs call while another transaction holds the row of lock
// and adds, in that transaction, the row that reaches the cap: call must wait
// for the lock, then see that row and be refused. On Postgres only: the app
// opens SQLite with every transaction immediate, one writer at a time.
func holdProjectLock(t *testing.T, db *gorm.DB, lock string, lockID int64, reach any, call func() error) error {
	t.Helper()
	tx := db.Begin()
	if err := tx.Exec("UPDATE "+lock+" SET id = id WHERE id = ?", lockID).Error; err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- call() }()
	time.Sleep(200 * time.Millisecond) // waiting for the lock by now
	if err := tx.Create(reach).Error; err != nil {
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

func TestProjectCapsAreCountedUnderTheirLock(t *testing.T) {
	ctx := context.Background()
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		if db.Dialector.Name() != "postgres" {
			t.Skip("SQLite takes one writer at a time")
		}
		projectSeed(t, db, "ENG")
		p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
		done := newProject(t, r, "Done", projectmodel.ProjectStatusCompleted)
		project := func(status projectmodel.ProjectStatus) *projectmodel.Project {
			return &projectmodel.Project{ID: testIDs(), TeamID: 1, Name: "x", Status: status, CreatedByUserID: pjAlice}
		}
		create := func(max, active int64) func() error {
			return func() error {
				_, _, err := r.CreateProject(ctx, *project(projectmodel.ProjectStatusOngoing), "", 0, act(), max, active)
				return err
			}
		}
		for _, c := range []struct {
			name   string
			lock   string
			lockID int64
			reach  any
			call   func() error
			cap    string
			limit  int64
		}{
			{"projects", "teams", 1, project(projectmodel.ProjectStatusArchived), create(3, 0), CapProjects, 3},
			{"active projects", "teams", 1, project(projectmodel.ProjectStatusOngoing), create(9, 2), CapActiveProjects, 2},
			{"active projects, reopening", "teams", 1, project(projectmodel.ProjectStatusOngoing), func() error {
				_, err := r.UpdateProject(ctx, projectChange(done.ID, 0, 1), map[string]any{"status": projectmodel.ProjectStatusOngoing}, 3)
				return err
			}, CapActiveProjects, 3},
			{"milestones", "projects", p.ID, &projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: "m"}, func() error {
				_, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: "n"}, pjAlice, 1)
				return err
			}, CapProjectMilestones, 1},
			{"links", "projects", p.ID, &projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Kind: projectmodel.LinkKindExternal, KeyHash: 1}, func() error {
				_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Kind: projectmodel.LinkKindExternal, KeyHash: 2, UserID: pjAlice}, 1, model.PanoDocShare{}, act(), teamT0)
				return err
			}, CapProjectLinks, 1},
			{"workspaces", "projects", p.ID, &projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjBobs, UserID: pjBob}, func() error {
				_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjBackend, UserID: pjAlice}, 1)
				return err
			}, CapProjectWorkspaces, 1},
		} {
			t.Run(c.name, func(t *testing.T) {
				if err := holdProjectLock(t, db, c.lock, c.lockID, c.reach, c.call); !capReached(err, c.cap, c.limit) {
					t.Errorf("a change past the cap once the other committed returned %v, want the %s cap of %d", err, c.cap, c.limit)
				}
			})
		}
	})
}

// A link or a workspace being added while what it rests on goes waits for
// that, and is refused, rather than outliving it.
func TestProjectPartsCannotOutliveWhatTheyRestOnUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		hold string // the row the going change holds
		id   int64
		gone func(tx *gorm.DB) error
		add  func(r testRepo, projectID int64) error
	}{
		"a doc deleted": {"pano_docs", pjSpec, func(tx *gorm.DB) error {
			return tx.Delete(&model.PanoDoc{}, pjSpec).Error
		}, func(r testRepo, projectID int64) error {
			_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: projectID, Kind: projectmodel.LinkKindPano, TargetID: pjSpec, KeyHash: pjSpec, UserID: pjAlice}, 0, model.PanoDocShare{}, act(), teamT0)
			return err
		}},
		"a doc unshared": {"teams", 1, func(tx *gorm.DB) error {
			return tx.Where("team_id = 1 AND doc_id = ?", pjSpec).Delete(&model.PanoDocShare{}).Error
		}, func(r testRepo, projectID int64) error {
			_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: projectID, Kind: projectmodel.LinkKindPano, TargetID: pjSpec, KeyHash: pjSpec, UserID: pjAlice}, 0, model.PanoDocShare{}, act(), teamT0)
			return err
		}},
		"a workspace archived": {"workspaces", pjBackend, func(tx *gorm.DB) error {
			return tx.Model(&model.Workspace{}).Where("id = ?", pjBackend).UpdateColumn("archived_at", teamT0).Error
		}, func(r testRepo, projectID int64) error {
			_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: projectID, WorkspaceID: pjBackend, UserID: pjAlice}, 0)
			return err
		}},
		"a workspace unshared": {"teams", 1, func(tx *gorm.DB) error {
			return tx.Where("team_id = 1 AND workspace_id = ?", pjBackend).Delete(&model.WorkspaceShare{}).Error
		}, func(r testRepo, projectID int64) error {
			_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: projectID, WorkspaceID: pjBackend, UserID: pjAlice}, 0)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
				if db.Dialector.Name() != "postgres" {
					t.Skip("SQLite takes one writer at a time")
				}
				projectSeed(t, db, "ENG")
				p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
				tx := db.Begin()
				if err := tx.Exec("UPDATE "+c.hold+" SET id = id WHERE id = ?", c.id).Error; err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				var err error
				wg.Add(1)
				go func() { defer wg.Done(); err = c.add(r, p.ID) }()
				time.Sleep(200 * time.Millisecond)
				if err := c.gone(tx); err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				if err := tx.Commit().Error; err != nil {
					t.Fatal(err)
				}
				wg.Wait()
				if err == nil {
					t.Error("the part was added though what it rests on went first")
				}
			})
		})
	}
}

// A member of one team reaches no other team's project, nor its milestones
// or links, by naming their ids: in their own team's path or in the other's.
func TestProjectAnotherTeamsPartsAreNotFound(t *testing.T) {
	ctx := context.Background()
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
		p2 := newProject(t, r, "P2", projectmodel.ProjectStatusOngoing)
		ops, _, err := r.CreateProject(ctx, projectmodel.Project{ID: testIDs(), TeamID: 2, Name: "ops", NameKey: "ops", Status: projectmodel.ProjectStatusOngoing,
			CreatedByUserID: pjCarol, CreatedAt: teamT0, UpdatedAt: teamT0}, "", 0, act(), 9, 0)
		if err != nil {
			t.Fatal(err)
		}
		m, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 2, ProjectID: ops.ID, Name: "m"}, pjCarol, 0)
		if err != nil {
			t.Fatal(err)
		}
		l, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 2, ProjectID: ops.ID, Kind: projectmodel.LinkKindExternal, KeyHash: 5, UserID: pjCarol}, 0, model.PanoDocShare{}, act(), teamT0)
		if err != nil {
			t.Fatal(err)
		}
		// Alice's private workspace, shared with team 2 only.
		if err := db.Create(&model.WorkspaceShare{ID: 9, TeamID: 2, WorkspaceID: pjPrivate, UserID: pjAlice}).Error; err != nil {
			t.Fatal(err)
		}
		for name, call := range map[string]func() error{
			"a milestone on their project": func() error {
				_, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: ops.ID, Name: "x"}, pjAlice, 0)
				return err
			},
			"a link on their project": func() error {
				_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: ops.ID, Kind: projectmodel.LinkKindExternal, KeyHash: 6, UserID: pjAlice}, 0, model.PanoDocShare{}, act(), teamT0)
				return err
			},
			"a workspace on their project": func() error {
				_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: ops.ID, WorkspaceID: pjBackend, UserID: pjAlice}, 0)
				return err
			},
			"their project changed": func() error {
				_, err := r.UpdateProject(ctx, projectChange(ops.ID, 0, 1), map[string]any{"name": "mine"}, 0)
				return err
			},
			"their project deleted": func() error { return r.DeleteProject(ctx, projectChange(ops.ID, 0, 1)) },
			"their milestone changed, by its project": func() error {
				_, err := r.UpdateProjectMilestone(ctx, projectChange(ops.ID, m.ID, 1), map[string]any{"name": "mine"})
				return err
			},
			"their milestone changed, under ours": func() error {
				_, err := r.UpdateProjectMilestone(ctx, projectChange(p.ID, m.ID, 1), map[string]any{"name": "mine"})
				return err
			},
			"their milestone deleted, by its project": func() error {
				return r.DeleteProjectMilestone(ctx, projectChange(ops.ID, m.ID, 1))
			},
			"their milestone deleted, under ours": func() error {
				return r.DeleteProjectMilestone(ctx, projectChange(p.ID, m.ID, 1))
			},
			"their link removed, by its project": func() error { return r.RemoveProjectLink(ctx, projectChange(ops.ID, l.ID, 0)) },
			"their link removed, under ours":     func() error { return r.RemoveProjectLink(ctx, projectChange(p.ID, l.ID, 0)) },
		} {
			if err := call(); !errors.Is(err, base.ErrNotFound) {
				t.Errorf("%s returned %v, want ErrNotFound", name, err)
			}
		}
		// A workspace shared with another team only is not shared with this one.
		if _, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjPrivate, UserID: pjAlice}, 0); !errors.Is(err, ErrWorkspaceTasksHidden) {
			t.Errorf("a workspace shared with team 2 only returned %v, want ErrWorkspaceTasksHidden", err)
		}
		// Their project as a cursor reads nothing of ours.
		if rows, err := r.SearchProjects(ctx, ProjectFilter{TeamID: 1, Statuses: projectmodel.ActiveProjectStatuses, Limit: 9, After: ops.ID}); err != nil || len(rows) != 0 {
			t.Errorf("our projects after theirs: %d rows, %v; want none", len(rows), err)
		}
		// Nothing of theirs moved.
		got, err := r.GetProject(ctx, pjCarol, 2, ops.ID)
		if err != nil || got.Name != "ops" || got.Version != 1 {
			t.Errorf("their project is %+v, %v", got, err)
		}
		if ms, _ := r.ListProjectMilestones(ctx, ops.ID); len(ms) != 1 || ms[0].Name != "m" || ms[0].Version != 1 {
			t.Errorf("their milestones are %+v", ms)
		}
		if ls, _ := r.ListProjectLinks(ctx, ops.ID, teamT0); len(ls) != 1 {
			t.Errorf("their links are %+v", ls)
		}
		for _, id := range []int64{p.ID, p2.ID} {
			if ms, _ := r.ListProjectMilestones(ctx, id); len(ms) != 0 {
				t.Errorf("our project %d has milestones %+v", id, ms)
			}
		}
	})
}

// A milestone or a link added to a project while its team goes holds the
// project's row, not the team's: the team's delete waits for it on the
// project, and must still delete it after.
func TestProjectPartsAddedWhileTheTeamGoesGoWithIt(t *testing.T) {
	ctx := context.Background()
	for name, part := range map[string]func(projectID int64) any{
		"a milestone": func(projectID int64) any {
			return &projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: projectID, Name: "m"}
		},
		"a link": func(projectID int64) any {
			return &projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: projectID, Kind: projectmodel.LinkKindExternal, KeyHash: 7}
		},
	} {
		t.Run(name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
				if db.Dialector.Name() != "postgres" {
					t.Skip("SQLite takes one writer at a time")
				}
				projectSeed(t, db, "ENG")
				p := newProject(t, r, "P", projectmodel.ProjectStatusOngoing)
				tx := db.Begin()
				if err := tx.Exec("UPDATE projects SET id = id WHERE id = ?", p.ID).Error; err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				if err := tx.Create(part(p.ID)).Error; err != nil {
					tx.Rollback()
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() {
					_, err := r.DeleteTeam(ctx, 1, pjAlice, teamVersion(db, 1), act(), base.TeamSkillCopies{})
					done <- err
				}()
				time.Sleep(200 * time.Millisecond) // the delete waits on the project by now
				if err := tx.Commit().Error; err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("the team's delete never finished")
				}
				for _, m := range []any{&projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}} {
					var n int64
					db.Model(m).Where("team_id = 1").Count(&n)
					if n != 0 {
						t.Errorf("%d rows of %T outlived the team", n, m)
					}
				}
			})
		})
	}
}

// failNthStatement makes the nth statement of any kind sent to db once armed
// fail with errTeamDB, counting them in seen; remove undoes it.
func failNthStatement(t *testing.T, db *gorm.DB, n int, armed *bool, seen *int) (remove func()) {
	t.Helper()
	fail := func(tx *gorm.DB) {
		// A subquery is built by a dry run, which sends nothing.
		if !*armed || tx.DryRun {
			return
		}
		if *seen++; *seen == n {
			_ = tx.AddError(errTeamDB)
		}
	}
	const name = "test:project-fail-nth"
	cb := db.Callback()
	for _, err := range []error{
		cb.Create().Before("gorm:create").Register(name, fail),
		cb.Query().Before("gorm:query").Register(name, fail),
		cb.Update().Before("gorm:update").Register(name, fail),
		cb.Delete().Before("gorm:delete").Register(name, fail),
		cb.Row().Before("gorm:row").Register(name, fail),
		cb.Raw().Before("gorm:raw").Register(name, fail),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return func() {
		*armed = false
		_ = cb.Create().Remove(name)
		_ = cb.Query().Remove(name)
		_ = cb.Update().Remove(name)
		_ = cb.Delete().Remove(name)
		_ = cb.Row().Remove(name)
		_ = cb.Raw().Remove(name)
	}
}

// A failure of any statement a project change or read sends is returned,
// whichever it is. Each case readies its rows, then calls arm.
func TestProjectEveryStatementFailure(t *testing.T) {
	ctx := context.Background()
	type step = func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error
	for name, call := range map[string]step{
		"set the key": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Model(&model.Team{}).Where("id = 1").UpdateColumn("issue_key", "")
			v := teamVersion(db, 1)
			arm()
			_, err := r.SetTeamIssueKey(ctx, 1, pjAlice, v, "ENG", act())
			return err
		},
		"set the same key": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			v := teamVersion(db, 1)
			arm()
			_, err := r.SetTeamIssueKey(ctx, 1, pjAlice, v, "ENG", act())
			return err
		},
		"create, setting the key": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Model(&model.Team{}).Where("id = 1").UpdateColumn("issue_key", "")
			v := teamVersion(db, 1)
			arm()
			_, _, err := r.CreateProject(ctx, projectmodel.Project{ID: testIDs(), TeamID: 1, Name: "n", Status: projectmodel.ProjectStatusOngoing, LeadUserID: pjBob, CreatedByUserID: pjAlice}, "ENG", v, act(), 9, 9)
			return err
		},
		"create": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, _, err := r.CreateProject(ctx, projectmodel.Project{ID: testIDs(), TeamID: 1, Name: "n", Status: projectmodel.ProjectStatusOngoing, LeadUserID: pjBob, CreatedByUserID: pjAlice}, "", 0, act(), 9, 9)
			return err
		},
		"get": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, err := r.GetProject(ctx, pjAlice, 1, p.ID)
			return err
		},
		"search": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, err := r.SearchProjects(ctx, ProjectFilter{TeamID: 1, Statuses: []projectmodel.ProjectStatus{projectmodel.ProjectStatusOngoing}, Limit: 5, After: p.ID})
			return err
		},
		"count": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, _, err := r.CountTeamProjects(ctx, 1)
			return err
		},
		"reopen": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			o := newProject(t, r, "Other", projectmodel.ProjectStatusCompleted)
			arm()
			_, err := r.UpdateProject(ctx, projectChange(o.ID, 0, 1), map[string]any{"status": projectmodel.ProjectStatusOngoing, "lead_user_id": pjBob}, 9)
			return err
		},
		"update a stale version": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, err := r.UpdateProject(ctx, projectChange(p.ID, 0, 1), map[string]any{"name": "x"}, 0)
			if isConflict(err, p.Version) {
				return nil
			}
			return err
		},
		"delete": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			return r.DeleteProject(ctx, projectChange(p.ID, 0, p.Version))
		},
		"delete a stale version": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			err := r.DeleteProject(ctx, projectChange(p.ID, 0, 1))
			if isConflict(err, p.Version) {
				return nil
			}
			return err
		},
		"add a milestone": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: "m"}, pjAlice, 9)
			return err
		},
		"a milestone listed, changed and deleted": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Create(&projectmodel.ProjectMilestone{ID: 77, TeamID: 1, ProjectID: p.ID, Name: "m", Version: 1})
			arm()
			if _, err := r.ListProjectMilestones(ctx, p.ID); err != nil {
				return err
			}
			if _, err := r.UpdateProjectMilestone(ctx, projectChange(p.ID, 77, 1), map[string]any{"name": "n"}); err != nil {
				return err
			}
			if _, err := r.UpdateProjectMilestone(ctx, projectChange(p.ID, 77, 1), map[string]any{"name": "n"}); !isConflict(err, 2) {
				return err
			}
			if err := r.DeleteProjectMilestone(ctx, projectChange(p.ID, 77, 1)); !isConflict(err, 2) {
				return err
			}
			return r.DeleteProjectMilestone(ctx, projectChange(p.ID, 77, 2))
		},
		"link a doc of your own": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Where("doc_id = ?", pjPlan).Delete(&model.PanoDocShare{})
			db.Where("target_id = ?", pjPlan).Delete(&projectmodel.ProjectLink{})
			arm()
			_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Kind: projectmodel.LinkKindPano, TargetID: pjPlan, KeyHash: pjPlan, UserID: pjAlice}, 9, model.PanoDocShare{ID: testIDs()}, act(), teamT0)
			return err
		},
		"link a shared doc": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Where("target_id = ?", pjSpec).Delete(&projectmodel.ProjectLink{})
			arm()
			_, _, err := r.AddProjectLink(ctx, projectmodel.ProjectLink{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Kind: projectmodel.LinkKindPano, TargetID: pjSpec, KeyHash: pjSpec, UserID: pjAlice}, 9, model.PanoDocShare{}, act(), teamT0)
			return err
		},
		"links listed and removed": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			links, err := r.ListProjectLinks(ctx, p.ID, teamT0)
			if err != nil {
				return err
			}
			return r.RemoveProjectLink(ctx, projectChange(p.ID, links[0].ID, 0))
		},
		"add a workspace": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			db.Where("workspace_id = ?", pjBackend).Delete(&projectmodel.ProjectWorkspace{})
			arm()
			_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjFork, UserID: pjAlice}, 9)
			return err
		},
		"add a workspace on it": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			_, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p.ID, WorkspaceID: pjBackend, UserID: pjAlice}, 9)
			return err
		},
		"workspaces listed and removed": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			if _, err := r.ListProjectWorkspaces(ctx, p.ID); err != nil {
				return err
			}
			return r.RemoveProjectWorkspace(ctx, projectChange(p.ID, pjFork, 0))
		},
		"a member's parts": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			return db.Transaction(func(tx *gorm.DB) error { return dropMemberProjects(tx, 1, pjBob, pjBob, teamT0) })
		},
		"a team's projects": func(db *gorm.DB, r testRepo, p ProjectRow, arm func()) error {
			arm()
			return db.Transaction(func(tx *gorm.DB) error { return deleteTeamProjects(tx, 1) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; ; n++ {
				db := openTeamDB(t, sqlite.Open("file::memory:"))
				if err := db.AutoMigrate(teamTables...); err != nil {
					t.Fatal(err)
				}
				r := newTestRepo(db)
				if err := r.CreateTeam(ctx, model.Team{ID: 1, Name: "core", CreatedAt: teamT0}, model.TeamMember{ID: 1, TeamID: 1, UserID: pjAlice}, act()); err != nil {
					t.Fatal(err)
				}
				projectSeed(t, db, "ENG")
				p := projectWithParts(t, r)
				armed, seen := false, 0
				remove := failNthStatement(t, db, n, &armed, &seen)
				err := call(db, r, p, func() { armed = true })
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
	if got := (&ProjectCapReached{Cap: CapProjects, Limit: 3}).Error(); got != "the projects cap of 3 is reached" {
		t.Errorf("Error() = %q", got)
	}
}

// A failure clearing a project's parts fails the change that ends what they
// rest on, which then changes nothing.
func TestProjectCleanUpFailuresFailTheChange(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		kind, table string
		change      func(db *gorm.DB, r testRepo) error
	}{
		"the team deleted": {"delete", "project_milestones", func(db *gorm.DB, r testRepo) error {
			_, err := r.DeleteTeam(ctx, 1, pjAlice, teamVersion(db, 1), act(), base.TeamSkillCopies{})
			return err
		}},
		"a member removed": {"update", "projects", func(db *gorm.DB, r testRepo) error {
			_, _, _, err := r.RemoveTeamMember(ctx, 1, pjAlice, pjBob, teamVersion(db, 1), act(), 0, base.TeamSkillCopies{})
			return err
		}},
		"a workspace holding its tasks back": {"delete", "project_workspaces", func(db *gorm.DB, r testRepo) error {
			s := model.WorkspaceShare{ID: testIDs(), TeamID: 1, WorkspaceID: pjBobs, UserID: pjBob, HideTasks: true, CreatedAt: teamT0}
			_, _, err := r.SetWorkspaceShare(ctx, s, model.TeamWorkspace{ID: 52}, testIDs, teamVersion(db, 1), act())
			return err
		}},
		"a workspace unshared": {"delete", "project_workspaces", func(db *gorm.DB, r testRepo) error {
			_, err := r.DeleteWorkspaceShare(ctx, pjBobs, 1, pjBob, teamVersion(db, 1), act(), base.TeamSkillCopies{})
			return err
		}},
		"a workspace archived": {"delete", "project_workspaces", func(db *gorm.DB, r testRepo) error {
			var w model.Workspace
			db.First(&w, pjBobs)
			at := teamT0
			w.ArchivedAt = &at
			_, err := r.ArchiveWorkspace(ctx, w)
			return err
		}},
		"a doc unshared": {"delete", "project_links", func(db *gorm.DB, r testRepo) error {
			_, err := r.DeletePanoDocShare(ctx, pjSpec, 1, pjBob, teamVersion(db, 1), act())
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			db := openTeamDB(t, sqlite.Open("file::memory:"))
			if err := db.AutoMigrate(teamTables...); err != nil {
				t.Fatal(err)
			}
			r := newTestRepo(db)
			if err := r.CreateTeam(ctx, model.Team{ID: 1, Name: "core", CreatedAt: teamT0}, model.TeamMember{ID: 1, TeamID: 1, UserID: pjAlice}, act()); err != nil {
				t.Fatal(err)
			}
			projectSeed(t, db, "ENG")
			p := projectWithParts(t, r)
			if _, err := r.CreateProjectMilestone(ctx, projectmodel.ProjectMilestone{ID: testIDs(), TeamID: 1, ProjectID: p.ID, Name: "m"}, pjAlice, 0); err != nil {
				t.Fatal(err)
			}
			before := teamVersion(db, 1)
			failTeamStatement(t, db, c.kind, c.table, 0)
			if err := c.change(db, r); !errors.Is(err, errTeamDB) {
				t.Fatalf("returned %v, want the failure", err)
			}
			if got := teamVersion(db, 1); got != before {
				t.Errorf("the team moved from version %d to %d", before, got)
			}
		})
	}
}

// A project made with its workspace has it on, in one transaction: a
// workspace the team cannot read leaves no project behind, and the caps
// of both hold.
func TestProjectCreateWithItsWorkspace(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "")
		ctx := context.Background()
		create := func(ws, maxProjects, maxWorkspaces int64, key string, version int64) (ProjectRow, int64, error) {
			id := testIDs()
			return r.CreateProjectWithWorkspace(ctx, projectmodel.Project{ID: id, TeamID: 1, Name: "P", NameKey: "p", Status: projectmodel.ProjectStatusOngoing,
				CreatedByUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}, key, version, act(), maxProjects, 0,
				projectmodel.ProjectWorkspace{ID: testIDs(), WorkspaceID: ws, CreatedAt: teamT0}, maxWorkspaces)
		}
		count := func() (n int64) { db.Model(&projectmodel.Project{}).Where("team_id = 1").Count(&n); return }
		if _, _, err := create(pjBackend, 10, 1, "", 0); !errors.Is(err, ErrNoIssueKey) {
			t.Errorf("no key: %v", err)
		}
		p, next, err := create(pjFork, 10, 1, "ENG", 1)
		if err != nil || next != 2 || p.TeamID != 1 {
			t.Fatalf("created %+v, %d, %v", p, next, err)
		}
		on, err := r.ListProjectWorkspaces(ctx, p.ID)
		if err != nil || len(on) != 1 || on[0].WorkspaceID != pjBackend || on[0].UserID != pjAlice {
			t.Errorf("a fork's project is on %+v, %v; want its parent", on, err)
		}
		for name, c := range map[string]struct {
			ws, maxProjects, maxWorkspaces int64
			want                           func(error) bool
		}{
			"holding tasks back": {pjHidden, 10, 1, func(err error) bool { return errors.Is(err, ErrWorkspaceTasksHidden) }},
			"not shared":         {pjPrivate, 10, 1, func(err error) bool { return errors.Is(err, ErrWorkspaceTasksHidden) }},
			"someone else's":     {pjBobs, 10, 1, func(err error) bool { return errors.Is(err, base.ErrNotFound) }},
			"past the cap":       {pjBackend, 1, 1, func(err error) bool { return capReached(err, CapProjects, 1) }},
		} {
			before := count()
			if _, _, err := create(c.ws, c.maxProjects, c.maxWorkspaces, "", 0); !c.want(err) {
				t.Errorf("%s: %v", name, err)
			}
			if count() != before {
				t.Errorf("%s left a project behind", name)
			}
		}
	})
}

// A workspace's projects are those it is on, a fork's its parent's, by
// team and order, archived ones included, its owner's alone.
func TestProjectsOfAWorkspace(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r testRepo) {
		projectSeed(t, db, "ENG")
		ctx := context.Background()
		a := newProject(t, r, "A", projectmodel.ProjectStatusOngoing)
		b := newProject(t, r, "B", projectmodel.ProjectStatusArchived)
		c := newProject(t, r, "C", projectmodel.ProjectStatusOngoing)
		// Rows that pair a workspace with someone who does not own it, as
		// no write here makes: they put neither on C.
		for _, w := range []struct{ ws, user int64 }{{pjBackend, pjBob}, {pjBobs, pjAlice}} {
			if err := db.Create(&projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: c.ID, WorkspaceID: w.ws, UserID: w.user, CreatedAt: teamT0}).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range []int64{b.ID, a.ID} {
			if _, err := r.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{ID: testIDs(), TeamID: 1, ProjectID: p, WorkspaceID: pjBackend, UserID: pjAlice}, 0); err != nil {
				t.Fatal(err)
			}
		}
		names := func(ws, user int64) string {
			t.Helper()
			rows, err := r.ListWorkspaceProjects(ctx, ws, user)
			if err != nil {
				t.Fatal(err)
			}
			out := []string{}
			for _, p := range rows {
				out = append(out, p.Name+":"+p.TeamKey)
			}
			return strings.Join(out, " ")
		}
		for name, c := range map[string]struct {
			ws, user int64
			want     string
		}{
			"its own":         {pjBackend, pjAlice, "A:ENG B:ENG"},
			"a fork":          {pjFork, pjAlice, "A:ENG B:ENG"},
			"on none":         {pjPrivate, pjAlice, ""},
			"someone else's":  {pjBackend, pjBob, ""},
			"not its owner's": {pjBobs, pjAlice, ""},
		} {
			if got := names(c.ws, c.user); got != c.want {
				t.Errorf("%s: %q, want %q", name, got, c.want)
			}
		}
	})
}
