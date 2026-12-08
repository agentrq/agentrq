// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package teamtools

import (
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/mustafaturan/monoflake"
)

func ptr[T any](v T) *T { return &v }

// Each group reads its payload as the team's pages read their requests.
func TestFieldGroupsReadAsThePagesDo(t *testing.T) {
	lead := monoflake.ID(7).String()
	if f := (NewProject{Name: "P", LeadUserID: &lead}).Fields(); f == nil || *f.Name != "P" || *f.LeadUserID != 7 {
		t.Errorf("NewProject.Fields = %+v", f)
	}
	if f := (NewProject{Name: "P", LeadUserID: ptr("!!")}).Fields(); f != nil {
		t.Errorf("a lead that is no id read %+v", f)
	}
	if f := ProjectChanges(ProjectEdit{Name: ptr("Q")}, ptr("ongoing"), ProjectPlanEdit{}, ptr(1.5)); f == nil || *f.Name != "Q" || *f.SortOrder != 1.5 {
		t.Errorf("ProjectChanges = %+v", f)
	}
	if f := (NewMilestone{Name: "Beta"}).Fields(); f.Name == nil || *f.Name != "Beta" {
		t.Errorf("NewMilestone.Fields = %+v", f)
	}
	edit := MilestoneEdit{MilestoneID: monoflake.ID(9).String(), Version: 3, Name: ptr("GA"), SortOrder: ptr(2.0)}
	if f := edit.Fields(); *f.Name != "GA" || *f.SortOrder != 2 {
		t.Errorf("MilestoneEdit.Fields = %+v", f)
	}
	if ref, err := edit.MilestoneRef(projectentity.ProjectRef{ProjectID: 5}); err != nil || ref.ID != 9 || ref.Version != 3 || ref.ProjectID != 5 {
		t.Errorf("MilestoneRef = %+v, %v", ref, err)
	}
	if _, err := (MilestoneEdit{MilestoneID: "!!"}).MilestoneRef(projectentity.ProjectRef{}); err == nil {
		t.Error("a milestone id that is no id was read")
	}
	if rq := (IssueFilter{Q: "login", Limit: 5}).Request(1, 2); rq == nil || rq.Limit != 5 || rq.TeamID != 2 {
		t.Errorf("IssueFilter.Request = %+v", rq)
	}
	if rq := (IssueFilter{Blocked: ptr(true)}).Request(1, 2); rq == nil || rq.Blocked == nil || !*rq.Blocked {
		t.Errorf("IssueFilter.Request(blocked) = %+v", rq)
	}
	if rq := (IssueFilter{Blocked: ptr(false)}).Request(1, 2); rq == nil || rq.Blocked == nil || *rq.Blocked {
		t.Errorf("IssueFilter.Request(not blocked) = %+v", rq)
	}
	if rq := (IssueFilter{}).Request(1, 2); rq == nil || rq.Blocked != nil {
		t.Errorf("IssueFilter.Request() = %+v, want no blocked filter", rq)
	}
	ref := projectentity.IssueRef{UserID: 1, TeamID: 2, IssueID: 3}
	if rq, err := (IssueBlocker{BlockerID: "ENG-3"}).Request(ref); err != nil || rq.Ref != ref || rq.Blocker.Key != "ENG" || rq.Blocker.Number != 3 || rq.Blocker.TeamID != 2 {
		t.Errorf("IssueBlocker.Request = %+v, %v", rq, err)
	}
	if _, err := (IssueBlocker{BlockerID: "!!"}).Request(ref); err == nil || err.Error() != `blockerId "!!" is neither an id nor an identifier like ENG-3` {
		t.Errorf("IssueBlocker.Request(!!) refused with %v", err)
	}
	if rq := (IssueFilter{Status: "nope"}).Request(1, 2); rq != nil {
		t.Errorf("a bad status read %+v", rq)
	}
	project := monoflake.ID(5).String()
	if f := (NewIssue{Title: "T"}).Fields(project); f == nil || *f.Title != "T" || *f.ProjectID != 5 {
		t.Errorf("NewIssue.Fields = %+v", f)
	}
	if f := IssueChanges(IssueEdit{Title: ptr("U")}, nil, IssuePlanEdit{ParentID: ptr("")}, nil); f == nil || *f.Title != "U" {
		t.Errorf("IssueChanges = %+v", f)
	}
	if f := IssueChanges(IssueEdit{}, nil, IssuePlanEdit{ParentID: ptr("!!")}, nil); f != nil {
		t.Errorf("a parent that is no id read %+v", f)
	}
}

func TestRefsAndIDs(t *testing.T) {
	if ref, err := IssueRef("ENG-42", 1); err != nil || ref.Key != "ENG" || ref.Number != 42 {
		t.Errorf("IssueRef = %+v, %v", ref, err)
	}
	if _, err := IssueRef("!!", 1); err == nil {
		t.Error("IssueRef read !!")
	}
	if id, err := PartID("projectId", monoflake.ID(3).String()); err != nil || id != 3 {
		t.Errorf("PartID = %d, %v", id, err)
	}
	if _, err := PartID("projectId", "!!"); err == nil || err.Error() != `projectId "!!" is not an id` {
		t.Errorf("PartID refused with %v", err)
	}
	if BoolQuery(nil) != "" || BoolQuery(ptr(true)) != "true" || BoolQuery(ptr(false)) != "false" {
		t.Error("BoolQuery")
	}
	if LimitText(0) != "" || LimitText(7) != "7" {
		t.Error("LimitText")
	}
	if err := Searchable(projectentity.Project{Status: projectentity.ProjectStatusArchived}); !errors.Is(err, ErrArchivedIssues) {
		t.Errorf("Searchable(archived) = %v", err)
	}
	if err := Searchable(projectentity.Project{Status: projectentity.ProjectStatusOngoing}); err != nil {
		t.Errorf("Searchable(ongoing) = %v", err)
	}
}
