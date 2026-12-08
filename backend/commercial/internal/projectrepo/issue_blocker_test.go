// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"gorm.io/gorm"
)

// edges are the team's edges, "waiting<blocker" by number, in order; an
// edge left to a deleted issue shows it as 0, so a clean-up that misses one
// side is seen.
func (g issueRig) edges(t *testing.T) []string {
	t.Helper()
	var rows []struct{ W, B int64 }
	if err := g.db.Raw("SELECT COALESCE(w.number, 0) AS w, COALESCE(b.number, 0) AS b FROM issue_blockers " +
		"LEFT JOIN issues AS w ON w.id = issue_blockers.issue_id LEFT JOIN issues AS b ON b.id = issue_blockers.blocker_id " +
		"ORDER BY w, b").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fmt.Sprintf("%d<%d", r.W, r.B)
	}
	return out
}

// block makes waiting wait on blocker, which must succeed.
func (g issueRig) block(t *testing.T, waiting, blocker int64) {
	t.Helper()
	if err := g.r.AddIssueBlocker(context.Background(), issueChange(waiting, 0), blocker, 0); err != nil {
		t.Fatalf("block %d on %d: %v", waiting, blocker, err)
	}
}

func numbersOf(rows []IssueBlockerRow) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.Number
	}
	return out
}

func TestIssueBlockersAddListAndRemove(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := attribution.WithAgent(context.Background(), attribution.Agent{ID: 5})
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		c := g.issue(t, q.ID, "C in another project", func(i *projectmodel.Issue) { i.Status = projectmodel.IssueStatusCompleted })

		ch := issueChange(a.ID, 0)
		ch.ByWorkspaceID = pjBackend
		if err := g.r.AddIssueBlocker(ctx, ch, b.ID, 0); err != nil {
			t.Fatal(err)
		}
		if err := g.r.AddIssueBlocker(ctx, ch, c.ID, 0); err != nil {
			t.Fatalf("a blocker in another project of the team: %v", err)
		}
		if got := g.edges(t); strings.Join(got, ",") != "1<2,1<3" {
			t.Errorf("edges %v", got)
		}
		var row projectmodel.IssueBlocker
		g.db.Where("issue_id = ? AND blocker_id = ?", a.ID, b.ID).First(&row)
		if row.TeamID != 1 || row.CreatedByUserID != pjAlice || row.CreatedByWorkspaceID != pjBackend || !row.CreatedAt.Equal(ch.At) {
			t.Errorf("edge %+v", row)
		}
		// History on both, put down to the agent; no version moves.
		if got := g.history(a.ID); !slices.Contains(got, fmt.Sprintf("blockedByAdded 0>%d", b.ID)) {
			t.Errorf("the waiting issue's history %v", got)
		}
		if got := g.history(b.ID); !slices.Contains(got, fmt.Sprintf("blocksAdded 0>%d", a.ID)) {
			t.Errorf("the blocker's history %v", got)
		}
		if g.now(t, a.ID).Version != 1 || g.now(t, b.ID).Version != 1 {
			t.Error("an edge changed a version")
		}
		acts, err := g.r.ListIssueActivities(ctx, a.ID, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		last := acts[len(acts)-1]
		if last.Action != projectmodel.IssueActionBlockedByAdded || last.ToNumber != c.Number || last.AgentID != 5 || last.ByWorkspaceID != pjBackend {
			t.Errorf("the last history row %+v", last)
		}

		by, blocks, err := g.r.ListIssueBlockers(ctx, a.ID)
		if err != nil || !slices.Equal(numbersOf(by), []int64{2, 3}) || len(blocks) != 0 || by[1].Status != projectmodel.IssueStatusCompleted ||
			by[1].ProjectID != q.ID || by[0].Title != "B" {
			t.Errorf("A is blocked by %+v, blocks %+v (%v)", by, blocks, err)
		}
		if by, blocks, _ = g.r.ListIssueBlockers(ctx, b.ID); len(by) != 0 || !slices.Equal(numbersOf(blocks), []int64{1}) {
			t.Errorf("B is blocked by %+v, blocks %+v", by, blocks)
		}
		// Only the open blocker counts.
		counts, err := g.r.CountOpenBlockers(ctx, []int64{a.ID, b.ID, c.ID})
		if err != nil || len(counts) != 1 || !reflect.DeepEqual(counts[0], OpenBlockerCount{IssueID: a.ID, N: 1, Numbers: []int64{2}}) {
			t.Errorf("open counts %+v (%v)", counts, err)
		}
		if counts, err := g.r.CountOpenBlockers(ctx, nil); err != nil || len(counts) != 0 {
			t.Errorf("no issues counted %+v (%v)", counts, err)
		}

		// Refusals.
		if err := g.r.AddIssueBlocker(ctx, ch, b.ID, 0); !errors.Is(err, ErrIssueBlockerExists) {
			t.Errorf("twice: %v", err)
		}
		if err := g.r.AddIssueBlocker(ctx, ch, a.ID, 0); !errors.Is(err, ErrIssueBlockerSelf) {
			t.Errorf("itself: %v", err)
		}
		g.db.Create(&projectmodel.Project{ID: 900, TeamID: 2, Name: "O", Status: projectmodel.ProjectStatusOngoing, CreatedByUserID: pjCarol})
		g.db.Create(&projectmodel.Issue{ID: 901, TeamID: 2, Number: 1, ProjectID: 900, Title: "Theirs", TitleKey: "theirs", Status: projectmodel.IssueStatusBacklog, Version: 1})
		if err := g.r.AddIssueBlocker(ctx, ch, 901, 0); !errors.Is(err, ErrIssueBlockerTeam) {
			t.Errorf("another team's: %v", err)
		}
		if err := g.r.AddIssueBlocker(ctx, ch, 424242, 0); !errors.Is(err, ErrIssueBlockerTeam) {
			t.Errorf("no such blocker: %v", err)
		}
		if err := g.r.AddIssueBlocker(ctx, issueChange(901, 0), a.ID, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("another team's issue waiting: %v", err)
		}
		stranger := issueChange(a.ID, 0)
		stranger.UserID = pjCarol
		if err := g.r.AddIssueBlocker(ctx, stranger, b.ID, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger: %v", err)
		}
		if err := g.r.RemoveIssueBlocker(ctx, stranger, b.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a stranger removing: %v", err)
		}

		// The cap counts the waiting issue's blockers.
		d := g.issue(t, g.p.ID, "D", nil)
		var full *ProjectCapReached
		if err := g.r.AddIssueBlocker(ctx, ch, d.ID, 2); !errors.As(err, &full) || full.Cap != CapIssueBlockers || full.Limit != 2 {
			t.Errorf("at the cap: %v", err)
		}
		if err := g.r.AddIssueBlocker(ctx, ch, d.ID, 3); err != nil {
			t.Errorf("under the cap: %v", err)
		}

		// Removing.
		if err := g.r.RemoveIssueBlocker(ctx, ch, b.ID); err != nil {
			t.Fatal(err)
		}
		if err := g.r.RemoveIssueBlocker(ctx, ch, b.ID); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("removed twice: %v", err)
		}
		if err := g.r.RemoveIssueBlocker(ctx, ch, a.ID); !errors.Is(err, ErrIssueBlockerSelf) {
			t.Errorf("removing itself: %v", err)
		}
		if got := g.history(a.ID); !slices.Contains(got, fmt.Sprintf("blockedByRemoved %d>0", b.ID)) {
			t.Errorf("the waiting issue's history %v", got)
		}
		if got := g.history(b.ID); !slices.Contains(got, fmt.Sprintf("blocksRemoved %d>0", a.ID)) {
			t.Errorf("the blocker's history %v", got)
		}
		if got := g.edges(t); strings.Join(got, ",") != "1<3,1<4" {
			t.Errorf("edges %v", got)
		}
	})
}

func TestIssueBlockerCycleIsRefusedNamingThePath(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		var is []IssueRow
		for n := range 6 {
			is = append(is, g.issue(t, g.p.ID, fmt.Sprintf("I%d", n+1), nil))
		}
		id := func(n int) int64 { return is[n-1].ID }
		// 1 waits on 2 and 3; 2 on 4; 3 on 4; 4 on 5: a diamond, then a chain.
		g.block(t, id(1), id(2))
		g.block(t, id(1), id(3))
		g.block(t, id(2), id(4))
		g.block(t, id(3), id(4))
		g.block(t, id(4), id(5))
		for _, c := range []struct {
			waiting, blocker int
			path             []int64
		}{
			{2, 1, []int64{1, 2}},
			{5, 1, []int64{1, 2, 4, 5}},
			{4, 2, []int64{2, 4}},
			{5, 3, []int64{3, 4, 5}},
		} {
			err := g.r.AddIssueBlocker(ctx, issueChange(id(c.waiting), 0), id(c.blocker), 0)
			var cycle *IssueBlockerCycle
			if !errors.As(err, &cycle) || !slices.Equal(cycle.Path, c.path) || cycle.Error() == "" {
				t.Errorf("%d waiting on %d: %v, want the path %v", c.waiting, c.blocker, err, c.path)
			}
		}
		// Edges that close no loop are fine: 5 on 6, 1 on 5 (already reached).
		g.block(t, id(5), id(6))
		g.block(t, id(1), id(5))
		if got := len(g.edges(t)); got != 7 {
			t.Errorf("%d edges, want 7", got)
		}
	})
}

func TestIssueBlockedSearchFilter(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		waiting := g.issue(t, g.p.ID, "Waiting", nil)
		done := g.issue(t, g.p.ID, "Waits on done", nil)
		free := g.issue(t, g.p.ID, "Free", nil)
		blocker := g.issue(t, g.p.ID, "Blocker", nil)
		finished := g.issue(t, g.p.ID, "Finished", func(i *projectmodel.Issue) { i.Status = projectmodel.IssueStatusRejected })
		g.block(t, waiting.ID, blocker.ID)
		g.block(t, done.ID, finished.ID)
		search := func(blocked bool) []string {
			rows, err := g.r.SearchIssues(ctx, IssueFilter{TeamID: 1, Blocked: &blocked, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, r := range rows {
				out = append(out, r.Title)
			}
			return out
		}
		if got := search(true); !slices.Equal(got, []string{"Waiting"}) {
			t.Errorf("blocked: %v", got)
		}
		if got := search(false); !slices.Equal(got, []string{done.Title, free.Title, blocker.Title, finished.Title}) {
			t.Errorf("not blocked: %v", got)
		}
	})
}

// Deleting an issue, its project or its team takes its edges, both ways, in
// the same transaction, and touches the issues left at the other end;
// moving it keeps them.
func TestIssueBlockersGoWithTheirIssues(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		c := g.issue(t, q.ID, "C", nil)
		d := g.issue(t, q.ID, "D", nil)
		e := g.issue(t, q.ID, "E", nil)
		g.block(t, a.ID, b.ID)
		g.block(t, b.ID, c.ID)
		g.block(t, d.ID, a.ID)
		g.block(t, d.ID, e.ID)

		// Moved to Q: edges kept.
		if _, err := g.r.UpdateIssue(context.Background(), issueChange(b.ID, 1), IssueUpdate{ProjectID: &q.ID}, 0); err != nil {
			t.Fatal(err)
		}
		if got := g.edges(t); len(got) != 4 {
			t.Fatalf("a move dropped edges: %v", got)
		}
		if _, err := g.r.UpdateIssue(context.Background(), issueChange(b.ID, 2), IssueUpdate{ProjectID: &g.p.ID}, 0); err != nil {
			t.Fatal(err)
		}

		// The issue: its edges both ways go, and B and D are touched.
		ctx, touched := WithTouchedIssues(context.Background())
		if err := g.r.DeleteIssue(ctx, issueChange(a.ID, 1)); err != nil {
			t.Fatal(err)
		}
		if got := g.edges(t); strings.Join(got, ",") != fmt.Sprintf("%d<%d,%d<%d", b.Number, c.Number, d.Number, e.Number) {
			t.Errorf("after A's delete: %v", got)
		}
		if got := touched.IDs(); !slices.Equal(got, slices.Sorted(slices.Values([]int64{b.ID, d.ID}))) {
			t.Errorf("touched %v, want B and D", got)
		}

		// The project: B's edge to C (in Q) goes, and C is touched; D's to E,
		// both in Q, stays. F's to B, both in P, goes, and neither deleted
		// issue is touched.
		f := g.issue(t, g.p.ID, "F", nil)
		g.block(t, f.ID, b.ID)
		ctx, touched = WithTouchedIssues(context.Background())
		pr, _ := g.r.GetProject(ctx, pjAlice, 1, g.p.ID)
		if err := g.r.DeleteProject(ctx, projectChange(g.p.ID, 0, pr.Version)); err != nil {
			t.Fatal(err)
		}
		if got := g.edges(t); strings.Join(got, ",") != fmt.Sprintf("%d<%d", d.Number, e.Number) {
			t.Errorf("after P's delete: %v", got)
		}
		if got := touched.IDs(); !slices.Equal(got, []int64{c.ID}) {
			t.Errorf("touched %v, want C", got)
		}

		// The team: every edge goes.
		if _, err := g.r.DeleteTeam(context.Background(), 1, pjAlice, teamVersion(g.db, 1), act(), base.TeamSkillCopies{}); err != nil {
			t.Fatal(err)
		}
		var n int64
		g.db.Model(&projectmodel.IssueBlocker{}).Count(&n)
		if n != 0 {
			t.Errorf("a deleted team left %d edges", n)
		}
	})
}

// An issue moved out of a project while the project is deleted keeps its
// edges: only the issues the delete took lose theirs.
func TestIssueBlockersOfAnIssueMovedOutKeepThem(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		q := newProject(t, g.r, "Q", projectmodel.ProjectStatusOngoing)
		a := g.issue(t, g.p.ID, "Moving", nil)
		b := g.issue(t, q.ID, "Stays", nil)
		g.block(t, a.ID, b.ID)
		err := g.db.Transaction(func(tx *gorm.DB) error {
			// What a move commits between the delete reading the project's
			// issues and deleting them.
			tx.Callback().Delete().Before("gorm:delete").Register("test:move-out", func(d *gorm.DB) {
				if d.Statement.Table == "issue_activities" {
					d.Session(&gorm.Session{NewDB: true}).Model(&projectmodel.Issue{}).Where("id = ?", a.ID).UpdateColumn("project_id", q.ID)
				}
			})
			defer tx.Callback().Delete().Remove("test:move-out")
			return deleteProjectParts(tx, g.p.ID)
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := g.edges(t); len(got) != 1 {
			t.Errorf("the issue moved out lost its edge: %v", got)
		}
	})
}

// Two members adding edges that would close a loop together, at the same
// moment: A waits on B and B on A, or, with A on B and C on D already, B on
// C and D on A, whose four rows do not meet. Exactly one wins, the other is
// refused naming the loop: the counter row every edge write takes is what
// keeps both from passing the check.
func TestIssueBlockersConcurrentOppositeAddsExactlyOneWins(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "postgres" {
			t.Skip("Postgres only: the app runs SQLite one writer at a time")
		}
		ctx := context.Background()
		for round := range 20 {
			a := g.issue(t, g.p.ID, fmt.Sprintf("A%d", round), nil)
			b := g.issue(t, g.p.ID, fmt.Sprintf("B%d", round), nil)
			adds, loop, ids := [][2]int64{{a.ID, b.ID}, {b.ID, a.ID}}, 2, []int64{a.ID, b.ID}
			if round%2 == 1 {
				c := g.issue(t, g.p.ID, fmt.Sprintf("C%d", round), nil)
				d := g.issue(t, g.p.ID, fmt.Sprintf("D%d", round), nil)
				g.block(t, a.ID, b.ID)
				g.block(t, c.ID, d.ID)
				adds, loop, ids = [][2]int64{{b.ID, c.ID}, {d.ID, a.ID}}, 4, []int64{a.ID, b.ID, c.ID, d.ID}
			}
			var wg sync.WaitGroup
			errs := make([]error, 2)
			start := make(chan struct{})
			for i, pair := range adds {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					errs[i] = g.r.AddIssueBlocker(ctx, issueChange(pair[0], 0), pair[1], 0)
				}()
			}
			close(start)
			wg.Wait()
			var cycle *IssueBlockerCycle
			won, refused := 0, 0
			for _, err := range errs {
				switch {
				case err == nil:
					won++
				case errors.As(err, &cycle) && len(cycle.Path) == loop:
					refused++
				default:
					t.Fatalf("round %d: %v", round, err)
				}
			}
			var n int64
			g.db.Model(&projectmodel.IssueBlocker{}).Where("issue_id IN ?", ids).Count(&n)
			if won != 1 || refused != 1 || n != int64(loop-1) {
				t.Fatalf("round %d: %d won, %d refused, %d edges; want exactly one", round, won, refused, n)
			}
		}
	})
}

// holdIssueCounter holds the team's counter row in a transaction that runs
// during, starts call, which must wait for it, then commits; call's result
// is returned. On Postgres only: SQLite has one writer at a time.
func holdIssueCounter(t *testing.T, db *gorm.DB, during func(tx *gorm.DB) error, call func() error) error {
	t.Helper()
	tx := db.Begin()
	if err := tx.Exec("UPDATE team_issue_counters SET last_number = last_number WHERE team_id = ?", 1).Error; err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		tx.Rollback()
		t.Fatalf("the change did not wait for the counter row: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := during(tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	return <-done
}

// Each edge write waits for the counter row, and then sees what was
// committed under it: the loop closed meanwhile, the cap reached meanwhile.
func TestIssueBlockersWaitForTheCounterRow(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "postgres" {
			t.Skip("Postgres only: SQLite has one writer at a time")
		}
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		c := g.issue(t, g.p.ID, "C", nil)
		edge := func(waiting, blocker int64) func(tx *gorm.DB) error {
			return func(tx *gorm.DB) error {
				return tx.Create(&projectmodel.IssueBlocker{IssueID: waiting, BlockerID: blocker, TeamID: 1, CreatedAt: teamT0}).Error
			}
		}
		// The loop: B waits on A meanwhile, so A can't wait on B.
		err := holdIssueCounter(t, g.db, edge(b.ID, a.ID), func() error { return g.r.AddIssueBlocker(ctx, issueChange(a.ID, 0), b.ID, 0) })
		var cycle *IssueBlockerCycle
		if !errors.As(err, &cycle) {
			t.Errorf("a loop closed while it waited: %v", err)
		}
		// The cap: C waits on A meanwhile, its one allowed.
		err = holdIssueCounter(t, g.db, edge(c.ID, a.ID), func() error { return g.r.AddIssueBlocker(ctx, issueChange(c.ID, 0), b.ID, 1) })
		var full *ProjectCapReached
		if !errors.As(err, &full) || full.Cap != CapIssueBlockers {
			t.Errorf("the cap reached while it waited: %v", err)
		}
		// A removal takes the same row.
		if err := holdIssueCounter(t, g.db, func(*gorm.DB) error { return nil }, func() error {
			return g.r.RemoveIssueBlocker(ctx, issueChange(b.ID, 0), a.ID)
		}); err != nil {
			t.Errorf("removing: %v", err)
		}
	})
}

// The issue rows come before the counter row, on an edge's add and on a
// create with a parent alike: the other order deadlocks the two.
func TestIssueBlockersLockIssuesBeforeTheCounter(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "postgres" {
			t.Skip("Postgres only: SQLite has one writer at a time")
		}
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		for name, call := range map[string]func() error{
			"an edge": func() error { return g.r.AddIssueBlocker(ctx, issueChange(a.ID, 0), b.ID, 0) },
			"a sub-issue": func() error {
				_, err := g.r.CreateIssue(ctx, projectmodel.Issue{ID: testIDs(), TeamID: 1, ProjectID: g.p.ID, Title: "Sub", TitleKey: "sub",
					ParentID: a.ID, CreatorUserID: pjAlice, CreatedAt: teamT0, UpdatedAt: teamT0}, 0)
				return err
			},
		} {
			err := holdIssueLock(t, g.db, "issues", a.ID, func(tx *gorm.DB) error {
				if err := tx.Exec("SET LOCAL lock_timeout = '200ms'").Error; err != nil {
					return err
				}
				if err := tx.Exec("UPDATE team_issue_counters SET last_number = last_number WHERE team_id = ?", 1).Error; err != nil {
					return fmt.Errorf("%s took the counter row before the issue's: %w", name, err)
				}
				return nil
			}, call)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

// The edges' reads use their indexes on Postgres: "blocks" and the
// clean-up through blocker_id, the grouped count through the primary key.
func TestIssueBlockerQueryPlans(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		if g.db.Dialector.Name() != "postgres" {
			t.Skip("Postgres only")
		}
		var is []int64
		for n := range 40 {
			is = append(is, g.issue(t, g.p.ID, fmt.Sprintf("I%d", n), nil).ID)
		}
		for n := 1; n < len(is); n++ {
			g.block(t, is[n], is[n-1])
		}
		g.db.Exec("ANALYZE issue_blockers")
		for _, c := range []struct {
			name, index, sql string
			vars             []any
		}{
			{"blocks", "idx_issue_blockers_blocker_id", "SELECT issue_id FROM issue_blockers WHERE blocker_id = ?", []any{is[3]}},
			{"a page's open blockers", "issue_blockers_pkey", openBlockerRows,
				[]any{[]int64{is[1], is[2], is[3]}, projectmodel.OpenIssueStatuses, MaxOpenBlockerNumbers}},
		} {
			// A few rows make any plan a scan: with scans priced out, the
			// plan shows the index the query can reach.
			var plan []string
			if err := g.db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("SET LOCAL enable_seqscan = off").Error; err != nil {
					return err
				}
				return tx.Raw("EXPLAIN "+c.sql, c.vars...).Scan(&plan).Error
			}); err != nil {
				t.Fatal(err)
			}
			if text := strings.Join(plan, "\n"); !strings.Contains(text, c.index) || strings.Contains(text, "Seq Scan on issue_blockers") {
				t.Errorf("%s does not use %s:\n%s", c.name, c.index, text)
			}
		}
	})
}

func TestIssueBlockerShortestPath(t *testing.T) {
	edges := []projectmodel.IssueBlocker{{IssueID: 1, BlockerID: 2}, {IssueID: 2, BlockerID: 3}, {IssueID: 1, BlockerID: 4},
		{IssueID: 4, BlockerID: 3}, {IssueID: 3, BlockerID: 5}, {IssueID: 5, BlockerID: 2}}
	for _, c := range []struct {
		from, to int64
		want     []int64
	}{
		{1, 2, []int64{1, 2}},
		{1, 5, []int64{1, 2, 3, 5}},
		{3, 2, []int64{3, 5, 2}},
		{2, 1, nil},
		{6, 1, nil},
	} {
		if got := shortestPath(edges, c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%d to %d: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

// An edge write of a team whose counter row is gone is refused: the row
// is the lock two adds at once meet on.
func TestIssueBlockerWithoutTheCounterRow(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		a := g.issue(t, g.p.ID, "A", nil)
		b := g.issue(t, g.p.ID, "B", nil)
		if err := g.db.Exec("DELETE FROM team_issue_counters").Error; err != nil {
			t.Fatal(err)
		}
		if err := g.r.AddIssueBlocker(context.Background(), issueChange(a.ID, 0), b.ID, 0); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("got %v, want not found", err)
		}
		if got := g.edges(t); len(got) != 0 {
			t.Errorf("edges %v", got)
		}
	})
}

// A page's rows name their first three open blockers by number and count
// them all, in one statement whatever the page holds.
func TestIssueOpenBlockersOfAPageInOneStatement(t *testing.T) {
	forEachIssueDB(t, func(t *testing.T, g issueRig) {
		ctx := context.Background()
		a := g.issue(t, g.p.ID, "A", nil) // 1
		b := g.issue(t, g.p.ID, "B", nil) // 2
		var blockers []int64
		for n := range 6 { // 3..8; 3 is done
			blockers = append(blockers, g.issue(t, g.p.ID, fmt.Sprintf("X%d", n), func(i *projectmodel.Issue) {
				if n == 0 {
					i.Status = projectmodel.IssueStatusCompleted
				}
			}).ID)
		}
		// A waits on 8, 7, 6, 4 (open) and 3 (done), added out of order; B on 5.
		for _, i := range []int{5, 0, 4, 1, 3} {
			g.block(t, a.ID, blockers[i])
		}
		g.block(t, b.ID, blockers[2])

		statements := 0
		count := func(*gorm.DB) { statements++ }
		if err := g.db.Callback().Query().After("gorm:query").Register("test:open-blockers", count); err != nil {
			t.Fatal(err)
		}
		if err := g.db.Callback().Row().After("gorm:row").Register("test:open-blockers", count); err != nil {
			t.Fatal(err)
		}
		got, err := g.r.CountOpenBlockers(ctx, []int64{a.ID, b.ID, blockers[0]})
		_ = g.db.Callback().Query().Remove("test:open-blockers")
		_ = g.db.Callback().Row().Remove("test:open-blockers")
		want := []OpenBlockerCount{{IssueID: a.ID, N: 4, Numbers: []int64{4, 6, 7}}, {IssueID: b.ID, N: 1, Numbers: []int64{5}}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("open blockers %+v (%v), want %+v", got, err, want)
		}
		if statements != 1 {
			t.Errorf("%d statements, want 1", statements)
		}
	})
}
