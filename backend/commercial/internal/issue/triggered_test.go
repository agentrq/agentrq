// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// triggered is a controller on the fixture's database whose limiter lets
// nothing through, as an account that just hit the creation limit.
func (f *fixture) triggered(c Caps) (Controller, *events) {
	ev := &events{}
	return New(Params{Repository: newRepo(testConn{f.db}), IDGen: &sequence{}, PubSub: ev, Limiter: &limiter{n: 0}, Caps: c,
		Now: func() time.Time { return t0 }}), ev
}

func TestIssueTriggeredByAnEventIsCreatedOutsideTheCreationLimit(t *testing.T) {
	f := newFixture(t)
	c, ev := f.triggered(caps())

	iss, err := c.CreateTriggeredIssue(f.ctx, projectentity.TriggeredIssueRequest{
		UserID: alice, ProjectID: project, TriggerID: 77, Title: "  Deploy failed ", Description: "the log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if iss.Identifier != "ENG-1" || iss.Title != "Deploy failed" || iss.Status != projectentity.IssueStatusNotStarted ||
		iss.CreatedBy.UserID != alice || iss.CreatedBy.Name != "Alice" || iss.TeamID != 1 || iss.ProjectName != "P" {
		t.Errorf("the issue is %+v", iss)
	}
	var row projectmodel.Issue
	if err := f.db.First(&row, iss.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.TriggerID != 77 || row.Description != "the log" || row.TitleKey != "deploy failed" || row.CreatedByWorkspaceID != 0 {
		t.Errorf("the stored issue is %+v", row)
	}
	if got := ev.take(); got != "issue_triggered team_issue:"+itoa(iss.ID)+" team:1 ws:0" {
		t.Errorf("published %q", got)
	}

	// Listed for a member, not for someone outside the team.
	list, err := c.ListEventIssues(f.ctx, alice, 77)
	if err != nil || len(list) != 1 || list[0].ID != iss.ID || list[0].Identifier != "ENG-1" {
		t.Errorf("Alice's list is %+v, %v", list, err)
	}
	if list, err := c.ListEventIssues(f.ctx, carol, 77); err != nil || len(list) != 0 {
		t.Errorf("Carol's list is %+v, %v", list, err)
	}
	if list, err := c.ListEventIssues(f.ctx, alice, 78); err != nil || len(list) != 0 {
		t.Errorf("another event's list is %+v, %v", list, err)
	}
}

func TestIssueTriggeredPublishesAsAnAgent(t *testing.T) {
	f := newFixture(t)
	c, ev := f.triggered(caps())
	if _, err := c.CreateTriggeredIssue(f.ctx, projectentity.TriggeredIssueRequest{UserID: bob, ProjectID: project, TriggerID: 5, Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if len(ev.seen) != 1 || ev.seen[0].Actor != entity.ActorAgent || ev.seen[0].Origin != entity.OriginAPI || ev.seen[0].UserID != bob {
		t.Errorf("published %+v", ev.seen)
	}
	// Without a publisher it still creates.
	ids := &sequence{}
	ids.n.Store(50)
	quiet := New(Params{Repository: newRepo(testConn{f.db}), IDGen: ids, Caps: caps(), Now: func() time.Time { return t0 }})
	if _, err := quiet.CreateTriggeredIssue(f.ctx, projectentity.TriggeredIssueRequest{UserID: bob, ProjectID: project, TriggerID: 5, Title: "y"}); err != nil {
		t.Fatal(err)
	}
}

func TestIssueTriggeredRefusals(t *testing.T) {
	f := newFixture(t)
	c, ev := f.triggered(caps())
	req := func(set func(*projectentity.TriggeredIssueRequest)) projectentity.TriggeredIssueRequest {
		r := projectentity.TriggeredIssueRequest{UserID: alice, ProjectID: project, TriggerID: 9, Title: "Deploy"}
		set(&r)
		return r
	}

	if _, err := c.CreateTriggeredIssue(f.ctx, req(func(r *projectentity.TriggeredIssueRequest) { r.Title = "a\tb" })); !teamErr(err, entity.TeamInvalid, "title") {
		t.Errorf("a title with a control character: %v", err)
	}
	if _, err := c.CreateTriggeredIssue(f.ctx, req(func(r *projectentity.TriggeredIssueRequest) { r.UserID = carol })); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("an owner outside the team: %v", err)
	}
	if _, err := c.CreateTriggeredIssue(f.ctx, req(func(r *projectentity.TriggeredIssueRequest) { r.ProjectID = 404 })); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("a project that is gone: %v", err)
	}
	if err := f.db.Model(&projectmodel.Project{}).Where("id = ?", project).Update("status", projectmodel.ProjectStatusArchived).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTriggeredIssue(f.ctx, req(func(*projectentity.TriggeredIssueRequest) {})); !teamErr(err, entity.TeamConflict, "archived") {
		t.Errorf("an archived project: %v", err)
	}
	if err := f.db.Model(&projectmodel.Project{}).Where("id = ?", project).Update("status", projectmodel.ProjectStatusOngoing).Error; err != nil {
		t.Fatal(err)
	}

	// Inside the project's issue cap.
	capped, _ := f.triggered(Caps{Enabled: true, MaxIssuesPerProject: 1})
	if _, err := capped.CreateTriggeredIssue(f.ctx, req(func(*projectentity.TriggeredIssueRequest) {})); err != nil {
		t.Fatal(err)
	}
	if _, err := capped.CreateTriggeredIssue(f.ctx, req(func(*projectentity.TriggeredIssueRequest) {})); !teamErr(err, entity.TeamThrottled, "limit of 1 issue:") {
		t.Errorf("a full project: %v", err)
	}

	// Projects turned off.
	off, _ := f.triggered(Caps{})
	if _, err := off.CreateTriggeredIssue(f.ctx, req(func(*projectentity.TriggeredIssueRequest) {})); !teamErr(err, entity.TeamForbidden, "turned off") {
		t.Errorf("projects off: %v", err)
	}
	if got := ev.take(); got != "" {
		t.Errorf("a refusal published %q", got)
	}
}

func TestIssueTriggeredDescriptionIsCutAtACharacter(t *testing.T) {
	if got := cutDescription("short"); got != "short" {
		t.Errorf("a short description became %q", got)
	}
	exact := strings.Repeat("a", maxDescription)
	if got := cutDescription(exact); got != exact {
		t.Error("a description at the limit was cut")
	}
	// Two-byte characters put the cut inside one: it steps back to the
	// character before.
	long := "a" + strings.Repeat("é", maxDescription)
	got := cutDescription(long)
	if len(got) > maxDescription || !utf8.ValidString(got) || !strings.HasSuffix(got, "é…") || !strings.HasPrefix(got, "aé") {
		t.Errorf("the cut description is %d bytes, valid %v, ends %q", len(got), utf8.ValidString(got), got[len(got)-8:])
	}
	// One byte later the cut falls inside a character, and steps back.
	inside := cutDescription("aa" + strings.Repeat("é", maxDescription))
	if len(inside) != maxDescription-1 || !utf8.ValidString(inside) || !strings.HasSuffix(inside, "é…") {
		t.Errorf("the cut inside a character is %d bytes, valid %v", len(inside), utf8.ValidString(inside))
	}

	f := newFixture(t)
	c, _ := f.triggered(caps())
	iss, err := c.CreateTriggeredIssue(f.ctx, projectentity.TriggeredIssueRequest{UserID: alice, ProjectID: project, TriggerID: 1, Title: "big", Description: long})
	if err != nil {
		t.Fatal(err)
	}
	var row projectmodel.Issue
	if err := f.db.First(&row, iss.ID).Error; err != nil || row.Description != got {
		t.Errorf("stored %d bytes, %v", len(row.Description), err)
	}
}

func TestListEventIssuesFails(t *testing.T) {
	repo := NewMockRepository(gomock.NewController(t))
	repo.EXPECT().ListEventIssues(gomock.Any(), alice, int64(7)).Return(nil, errDB)
	c := New(Params{Repository: repo, Caps: caps()})
	if _, err := c.ListEventIssues(context.Background(), alice, 7); !errors.Is(err, errDB) {
		t.Errorf("ListEventIssues = %v", err)
	}
}
