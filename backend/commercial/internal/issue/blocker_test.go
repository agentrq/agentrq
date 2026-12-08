// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func blockerReq(issueID int64, blocker projectentity.IssueRef) projectentity.IssueBlockerRequest {
	return projectentity.IssueBlockerRequest{Ref: ref(issueID), Blocker: blocker}
}

func byID(id int64) projectentity.IssueRef { return projectentity.IssueRef{IssueID: id} }

func identifiers(bs []projectentity.IssueBlocker) []string {
	out := []string{}
	for _, b := range bs {
		out = append(out, b.Identifier)
	}
	return out
}

func TestIssueBlockersByIDAndIdentifier(t *testing.T) {
	f := newFixture(t)
	a := f.create(t, "A", nil).Issue // ENG-1
	b := f.create(t, "B", nil).Issue // ENG-2
	c := f.create(t, "C", nil).Issue // ENG-3
	d := f.create(t, "D", nil).Issue // ENG-4
	f.events.take()

	// A waits on B by its id, and on C and D by their identifiers, any case.
	got, err := f.c.AddBlocker(f.ctx, blockerReq(a.ID, byID(b.ID)))
	if err != nil || len(got.BlockedBy) != 1 || got.Issue.BlockedByOpen != 1 {
		t.Fatalf("by id: %+v, %v", got, err)
	}
	if ev := f.events.take(); ev != "issue_blocker_add team_issue:"+itoa(a.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(b.ID)+" team:1 ws:0" {
		t.Errorf("events %q", ev)
	}
	// Each issue's history names the other.
	for id, want := range map[int64]string{a.ID: "blockedByAdded >ENG-2", b.ID: "blocksAdded >ENG-1"} {
		h, err := f.c.ListHistory(f.ctx, ref(id))
		if last := h.Activities[len(h.Activities)-1]; err != nil || fmt.Sprintf("%s %s>%s", last.Action, last.From, last.To) != want {
			t.Errorf("history of %d: %+v, %v; want %s", id, last, err, want)
		}
	}
	for _, n := range []int64{3, 4} {
		if _, err := f.c.AddBlocker(f.ctx, blockerReq(a.ID, projectentity.IssueRef{Key: "eng", Number: n})); err != nil {
			t.Fatalf("ENG-%d: %v", n, err)
		}
	}
	// A done blocker goes after the open ones.
	f.db.Model(&projectmodel.Issue{}).Where("id = ?", c.ID).Update("status", projectmodel.IssueStatusCompleted)
	got, err = f.c.GetIssue(f.ctx, ref(a.ID))
	if err != nil || !reflect.DeepEqual(identifiers(got.BlockedBy), []string{"ENG-2", "ENG-4", "ENG-3"}) || got.Issue.BlockedByOpen != 2 ||
		!reflect.DeepEqual(got.Issue.OpenBlockers, []string{"ENG-2", "ENG-4"}) {
		t.Fatalf("A waits on %v (%d open), %v", identifiers(got.BlockedBy), got.Issue.BlockedByOpen, err)
	}
	if got.BlockedBy[0].Title != "B" || got.BlockedBy[0].ProjectID != project || got.BlockedBy[0].Status != projectentity.IssueStatusBacklog {
		t.Errorf("its first blocker %+v", got.BlockedBy[0])
	}
	blocks, _ := f.c.GetIssue(f.ctx, ref(b.ID))
	if !reflect.DeepEqual(identifiers(blocks.Blocks), []string{"ENG-1"}) || len(blocks.BlockedBy) != 0 {
		t.Errorf("B blocks %v", identifiers(blocks.Blocks))
	}
	page, err := f.c.SearchIssues(f.ctx, projectentity.SearchIssuesRequest{UserID: alice, TeamID: 1, Blocked: ptr(true)})
	if err != nil || len(page.Issues) != 1 || page.Issues[0].ID != a.ID || page.Issues[0].BlockedByOpen != 2 ||
		!reflect.DeepEqual(page.Issues[0].OpenBlockers, []string{"ENG-2", "ENG-4"}) {
		t.Errorf("the blocked: %+v, %v", page.Issues, err)
	}

	// Refusals.
	for name, c := range map[string]struct {
		blocker projectentity.IssueRef
		kind    entity.TeamErrorKind
		want    string
	}{
		"again":        {byID(b.ID), entity.TeamConflict, "already waits on that one"},
		"itself":       {byID(a.ID), entity.TeamInvalid, "can't wait on itself"},
		"another team": {projectentity.IssueRef{Key: "OPS", Number: 1}, entity.TeamInvalid, "OPS-1 is not an issue of this team"},
		"no such":      {projectentity.IssueRef{Key: "ENG", Number: 99}, entity.TeamInvalid, "this team has no issue ENG-99"},
	} {
		if _, err := f.c.AddBlocker(f.ctx, blockerReq(a.ID, c.blocker)); !teamErr(err, c.kind, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A loop is refused naming its path: D waits on nothing, so D can.
	var cycle *projectentity.IssueCycleError
	if _, err := f.c.AddBlocker(f.ctx, blockerReq(b.ID, byID(a.ID))); !errors.As(err, &cycle) ||
		cycle.Message != "ENG-1 already waits on ENG-2, so ENG-2 can't wait on ENG-1" || !reflect.DeepEqual(cycle.Path, []string{"ENG-1", "ENG-2"}) {
		t.Errorf("B on A: %v", err)
	}
	if _, err := f.c.AddBlocker(f.ctx, blockerReq(d.ID, byID(b.ID))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.AddBlocker(f.ctx, blockerReq(b.ID, byID(a.ID))); !errors.As(err, &cycle) || cycle.Error() != "ENG-1 already waits on ENG-2, so ENG-2 can't wait on ENG-1" {
		t.Errorf("B on A again: %v", err)
	}
	if _, err := f.c.AddBlocker(f.ctx, blockerReq(b.ID, byID(d.ID))); !errors.As(err, &cycle) {
		t.Errorf("B on D: %v", err)
	}
	f.events.take()

	// Removed, by identifier.
	got, err = f.c.RemoveBlocker(f.ctx, blockerReq(a.ID, projectentity.IssueRef{Key: "ENG", Number: 2}))
	if err != nil || !reflect.DeepEqual(identifiers(got.BlockedBy), []string{"ENG-4", "ENG-3"}) {
		t.Fatalf("removed: %v, %v", identifiers(got.BlockedBy), err)
	}
	if ev := f.events.take(); ev != "issue_blocker_remove team_issue:"+itoa(a.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(b.ID)+" team:1 ws:0" {
		t.Errorf("events %q", ev)
	}
	if _, err := f.c.RemoveBlocker(f.ctx, blockerReq(a.ID, byID(b.ID))); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("removed again: %v", err)
	}
	if _, err := f.c.AddBlocker(f.ctx, blockerReq(999, byID(b.ID))); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("on no issue: %v", err)
	}
	if _, err := New(Params{}).AddBlocker(f.ctx, blockerReq(a.ID, byID(b.ID))); !teamErr(err, entity.TeamForbidden, "turned off") {
		t.Errorf("turned off: %v", err)
	}

	// Deleting D tells B, which D waited on, to read itself again.
	dd, _ := f.c.GetIssue(f.ctx, ref(d.ID))
	if err := f.c.DeleteIssue(f.ctx, projectentity.IssueRef{UserID: alice, TeamID: 1, IssueID: d.ID, Version: dd.Issue.Version}); err != nil {
		t.Fatal(err)
	}
	if ev := f.events.take(); ev != "issue_delete team_issue:"+itoa(d.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(a.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(b.ID)+" team:1 ws:0" &&
		ev != "issue_delete team_issue:"+itoa(d.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(b.ID)+" team:1 ws:0,issue_sync team_issue:"+itoa(a.ID)+" team:1 ws:0" {
		t.Errorf("events %q", ev)
	}
}

func TestIssueCycleNamesTheIssuesBetween(t *testing.T) {
	for _, c := range []struct {
		numbers []int64
		want    string
	}{
		{[]int64{9, 5, 3}, "ENG-9 already waits on ENG-3 (through ENG-5), so ENG-3 can't wait on ENG-9"},
		{[]int64{9, 5, 4, 3}, "ENG-9 already waits on ENG-3 (through ENG-5 and ENG-4), so ENG-3 can't wait on ENG-9"},
		{[]int64{9, 6, 5, 4, 3}, "ENG-9 already waits on ENG-3 (through ENG-6, ENG-5 and ENG-4), so ENG-3 can't wait on ENG-9"},
	} {
		if got := cycleError("ENG", c.numbers).Error(); got != c.want {
			t.Errorf("%v: %q, want %q", c.numbers, got, c.want)
		}
	}
	if got := fromRepo(&projectrepo.ProjectCapReached{Cap: projectrepo.CapIssueBlockers, Limit: 2}, ""); !teamErr(got, entity.TeamThrottled,
		"this issue already waits on its limit of 2 issues: remove one of its blockers first") {
		t.Errorf("the cap: %v", got)
	}
	if got := fromRepo(projectrepo.ErrIssueBlockerTeam, ""); !teamErr(got, entity.TeamInvalid, "own team") {
		t.Errorf("another team's: %v", got)
	}
}

func TestIssueBlockersCap(t *testing.T) {
	f := newFixture(t)
	a := f.create(t, "A", nil).Issue
	b := f.create(t, "B", nil).Issue
	cp := caps()
	cp.MaxBlockersPerIssue = 1
	c := New(Params{Repository: newRepo(testConn{f.db}), IDGen: &sequence{}, Caps: cp})
	if _, err := c.AddBlocker(f.ctx, blockerReq(a.ID, byID(b.ID))); err != nil {
		t.Fatal(err)
	}
	cc := f.create(t, "C", nil).Issue
	if _, err := c.AddBlocker(f.ctx, blockerReq(a.ID, byID(cc.ID))); !teamErr(err, entity.TeamThrottled, "limit of 1 issue:") {
		t.Errorf("past the cap: %v", err)
	}
}

func TestIssueBlockerRepositoryFailures(t *testing.T) {
	row := projectrepo.IssueRow{Issue: projectmodel.Issue{ID: 5, TeamID: 1, ProjectID: project, Version: 1}, TeamKey: "ENG"}
	any := gomock.Any()
	for name, c := range map[string]struct {
		expect func(m *MockRepository)
		req    projectentity.IssueBlockerRequest
	}{
		"the issue": {func(m *MockRepository) {
			m.EXPECT().GetIssue(any, any, any, any).Return(projectrepo.IssueRow{}, errDB)
		}, blockerReq(5, byID(6))},
		"the blocker by its identifier": {func(m *MockRepository) {
			m.EXPECT().GetIssue(any, any, any, any).Return(row, nil)
			m.EXPECT().GetIssueByNumber(any, any, any, any).Return(projectrepo.IssueRow{}, errDB)
		}, blockerReq(5, projectentity.IssueRef{Key: "ENG", Number: 6})},
		"the write": {func(m *MockRepository) {
			m.EXPECT().GetIssue(any, any, any, any).Return(row, nil)
			m.EXPECT().AddIssueBlocker(any, any, any, any).Return(errDB)
		}, blockerReq(5, byID(6))},
		"reading it again": {func(m *MockRepository) {
			m.EXPECT().GetIssue(any, any, any, any).Return(row, nil)
			m.EXPECT().AddIssueBlocker(any, any, any, any).Return(nil)
			m.EXPECT().GetIssue(any, any, any, any).Return(projectrepo.IssueRow{}, errDB)
		}, blockerReq(5, byID(6))},
	} {
		t.Run(name, func(t *testing.T) {
			m := NewMockRepository(gomock.NewController(t))
			c.expect(m)
			cn := New(Params{Repository: m, IDGen: &sequence{}, Caps: caps()})
			if _, err := cn.AddBlocker(context.Background(), c.req); !errors.Is(err, errDB) {
				t.Errorf("got %v, want the database's error", err)
			}
		})
	}
	// Searching, the open blockers' count.
	m := NewMockRepository(gomock.NewController(t))
	m.EXPECT().GetTeamMember(any, any, any).Return(model.TeamMember{}, nil)
	m.EXPECT().SearchIssues(any, any).Return([]projectrepo.IssueRow{row}, nil)
	m.EXPECT().CountSubIssues(any, any).Return(nil, nil)
	m.EXPECT().CountOpenBlockers(any, any).Return(nil, errDB)
	if _, err := New(Params{Repository: m, Caps: caps()}).SearchIssues(context.Background(), projectentity.SearchIssuesRequest{}); !errors.Is(err, errDB) {
		t.Errorf("search: %v", err)
	}
}

// A search row names its first three open blockers by number, and counts
// them all; the detail's issue does the same.
func TestIssueRowsNameThreeOpenBlockers(t *testing.T) {
	f := newFixture(t)
	a := f.create(t, "A", nil).Issue // ENG-1
	var bs []int64
	for _, title := range []string{"B", "C", "D", "E", "F"} { // ENG-2..6
		bs = append(bs, f.create(t, title, nil).Issue.ID)
	}
	f.db.Model(&projectmodel.Issue{}).Where("id = ?", bs[0]).Update("status", projectmodel.IssueStatusRejected)
	for _, i := range []int{4, 0, 2, 3, 1} {
		if _, err := f.c.AddBlocker(f.ctx, blockerReq(a.ID, byID(bs[i]))); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.c.SearchIssues(f.ctx, projectentity.SearchIssuesRequest{UserID: alice, TeamID: 1, Blocked: ptr(true)})
	if err != nil || len(page.Issues) != 1 || page.Issues[0].BlockedByOpen != 4 ||
		!reflect.DeepEqual(page.Issues[0].OpenBlockers, []string{"ENG-3", "ENG-4", "ENG-5"}) {
		t.Errorf("the row %+v, %v", page.Issues, err)
	}
	d, err := f.c.GetIssue(f.ctx, ref(a.ID))
	if err != nil || d.Issue.BlockedByOpen != 4 || !reflect.DeepEqual(d.Issue.OpenBlockers, []string{"ENG-3", "ENG-4", "ENG-5"}) {
		t.Errorf("the detail's issue %+v, %v", d.Issue, err)
	}
	if page, _ := f.c.SearchIssues(f.ctx, projectentity.SearchIssuesRequest{UserID: alice, TeamID: 1, Blocked: ptr(false)}); len(page.Issues) != 5 || page.Issues[0].OpenBlockers != nil {
		t.Errorf("the rows blocked by none %+v", page.Issues)
	}
}

// The parent's page marks a blocked sub-issue as a search row does, from
// one grouped query for all its sub-issues.
func TestIssueSubIssuesNameTheirOpenBlockers(t *testing.T) {
	f := newFixture(t)
	parent := f.create(t, "Parent", nil).Issue // ENG-1
	sub := func(title string) projectentity.Issue {
		return f.create(t, title, func(x *projectentity.IssueFields) { x.ParentID = ptr(parent.ID) }).Issue
	}
	a, b := sub("A"), sub("B") // ENG-2, ENG-3
	var blockers []int64
	for _, title := range []string{"C", "D", "E", "F", "G"} { // ENG-4..8
		blockers = append(blockers, f.create(t, title, nil).Issue.ID)
	}
	f.db.Model(&projectmodel.Issue{}).Where("id = ?", blockers[1]).Update("status", projectmodel.IssueStatusCompleted)
	for _, id := range blockers {
		if _, err := f.c.AddBlocker(f.ctx, blockerReq(a.ID, byID(id))); err != nil {
			t.Fatal(err)
		}
	}
	queries := 0
	f.db.Callback().Row().After("gorm:row").Register("count_open_blockers", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "ROW_NUMBER() OVER (PARTITION BY issue_blockers.issue_id") {
			queries++
		}
	})
	d, err := f.c.GetIssue(f.ctx, ref(parent.ID))
	if err != nil || len(d.SubIssues) != 2 {
		t.Fatalf("the parent %+v, %v", d, err)
	}
	if queries != 1 {
		t.Errorf("%d grouped queries for the sub-issues' blockers, want 1", queries)
	}
	got := map[int64]projectentity.Issue{}
	for _, s := range d.SubIssues {
		got[s.ID] = s
	}
	if s := got[a.ID]; s.BlockedByOpen != 4 || !reflect.DeepEqual(s.OpenBlockers, []string{"ENG-4", "ENG-6", "ENG-7"}) {
		t.Errorf("the blocked sub-issue %d open, %v", s.BlockedByOpen, s.OpenBlockers)
	}
	if s := got[b.ID]; s.BlockedByOpen != 0 || s.OpenBlockers != nil {
		t.Errorf("the free sub-issue %d open, %v", s.BlockedByOpen, s.OpenBlockers)
	}
}
