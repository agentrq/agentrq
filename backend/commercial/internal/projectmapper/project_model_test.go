// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
)

// Every value maps to the one of the same name, both ways; one past the
// last maps to the zero value.
func TestProjectEnumsMapByName(t *testing.T) {
	for i := 0; i < 10; i++ {
		u := uint8(i)
		for what, c := range map[string]struct{ entity, model, back, forth string }{
			"status": {projectentity.ProjectStatus(u).String(), projectmodel.ProjectStatus(u).String(),
				FromProjectStatusModelToEntity(projectmodel.ProjectStatus(u)).String(), FromProjectStatusEntityToModel(projectentity.ProjectStatus(u)).String()},
			"priority": {projectentity.IssuePriority(u).String(), projectmodel.IssuePriority(u).String(),
				FromIssuePriorityModelToEntity(projectmodel.IssuePriority(u)).String(), FromIssuePriorityEntityToModel(projectentity.IssuePriority(u)).String()},
			"kind": {projectentity.LinkKind(u).String(), projectmodel.LinkKind(u).String(),
				FromLinkKindModelToEntity(projectmodel.LinkKind(u)).String(), FromLinkKindEntityToModel(projectentity.LinkKind(u)).String()},
			"provider": {projectentity.LinkProvider(u).String(), projectmodel.LinkProvider(u).String(),
				FromLinkProviderModelToEntity(projectmodel.LinkProvider(u)).String(), FromLinkProviderEntityToModel(projectentity.LinkProvider(u)).String()},
			"colour": {projectentity.ProjectColor(u).String(), projectmodel.ProjectColor(u).String(),
				FromProjectColorModelToEntity(projectmodel.ProjectColor(u)).String(), FromProjectColorEntityToModel(projectentity.ProjectColor(u)).String()},
		} {
			if c.entity != c.model || c.back != c.entity || c.forth != c.entity {
				t.Errorf("%s %d: entity %q, model %q, mapped %q and %q", what, i, c.entity, c.model, c.back, c.forth)
			}
		}
	}
	got := FromProjectStatusEntitiesToModels([]projectentity.ProjectStatus{projectentity.ProjectStatusOngoing, projectentity.ProjectStatusArchived})
	if len(got) != 2 || got[0] != projectmodel.ProjectStatusOngoing || got[1] != projectmodel.ProjectStatusArchived {
		t.Errorf("FromProjectStatusEntitiesToModels = %v", got)
	}
}

func TestProjectDaysAreCalendarDays(t *testing.T) {
	if FromDayModelToEntity(nil) != "" || FromDayEntityToModel("") != nil || FromDayEntityToModel("2027-02-30") != nil {
		t.Error("no day is not mapped to none")
	}
	d := FromDayEntityToModel("2027-02-01")
	if d == nil || !d.Equal(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("2027-02-01 is stored as %v", d)
	}
	// Read back in another zone, it is still the same day.
	late := d.In(time.FixedZone("west", -10*3600))
	if got := FromDayModelToEntity(&late); got != "2027-02-01" {
		t.Errorf("read back as %q", got)
	}
}

func TestProjectRowsMapToEntities(t *testing.T) {
	day := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	p := FromProjectModelToProjectEntity(projectmodel.Project{ID: 1, LeadUserID: 2, CreatedByUserID: 3, StartDate: &day, Status: projectmodel.ProjectStatusBlocked}, "Bob", "b", "Carol", "c")
	if p.Lead == nil || p.Lead.Name != "Bob" || p.CreatedBy.Name != "Carol" || p.StartDate != "2027-01-04" || p.TargetDate != "" || p.Status != projectentity.ProjectStatusBlocked {
		t.Errorf("a project: %+v", p)
	}
	if p := FromProjectModelToProjectEntity(projectmodel.Project{ID: 1}, "", "", "", ""); p.Lead != nil {
		t.Errorf("a project with no lead has %+v", p.Lead)
	}
	if m := FromProjectMilestoneModelToEntity(projectmodel.ProjectMilestone{ID: 4, TargetDate: &day}); m.TargetDate != "2027-01-04" {
		t.Errorf("a milestone: %+v", m)
	}
	doc := FromProjectLinkModelToEntity(projectmodel.ProjectLink{Kind: projectmodel.LinkKindPano, Provider: projectmodel.LinkProviderAgentRQ, TargetID: 7, UserID: 2}, "Bob", "b")
	url := FromProjectLinkModelToEntity(projectmodel.ProjectLink{Kind: projectmodel.LinkKindRun, TargetID: 0, URL: "https://x.io"}, "", "")
	if doc.DocID != 7 || doc.Kind != projectentity.LinkKindPano || doc.AddedBy.Name != "Bob" || url.DocID != 0 || url.URL != "https://x.io" {
		t.Errorf("links: %+v and %+v", doc, url)
	}
	w := FromProjectWorkspaceModelToEntity(projectmodel.ProjectWorkspace{ProjectID: 1, WorkspaceID: 5, UserID: 2}, "backend", 50, "Backend", "Bob", "b")
	if w.Name != "backend" || w.TeamWorkspaceID != 50 || w.SharedName != "Backend" || w.Owner.UserID != 2 || w.Owner.Name != "Bob" {
		t.Errorf("a workspace: %+v", w)
	}
}
