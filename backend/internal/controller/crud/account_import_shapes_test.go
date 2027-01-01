// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// taskNamed is the account's one task by that title.
func taskNamed(t *testing.T, e *importEnv, title string) model.Task {
	t.Helper()
	var row model.Task
	if err := e.db.Where("title = ?", title).Take(&row).Error; err != nil {
		t.Fatalf("task %q: %v", title, err)
	}
	return row
}

// An ordinary export has runs of a schedule that was deleted, and may have a
// subtask of a task elsewhere: each comes in, under no task.
func TestImportAccountData_AParentThatIsNotThere(t *testing.T) {
	for name, parent := range map[string]int64{"deleted": mfID(mon09, 99), "elsewhere": mfID(mon09, 98), "not an id of a task": monSite} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			f := mondayFile()
			other := mfID(mon09, 50)
			f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: other, Name: "Other", CreatedAt: mon09})
			f.Tasks = append(f.Tasks, cutoffTask(mfID(mon09, 98), other, 0, "There", mon09),
				cutoffTask(mfID(mon09, 60), monSite, parent, "Run 1", mon09), cutoffTask(mfID(mon09, 61), monSite, parent, "Run 2", mon09))
			n, err := e.bring(context.Background(), impUser, 1, f)
			if err != nil || n.Tasks != 5 || len(n.Skipped) != 0 {
				t.Fatalf("imported %+v, %v", n, err)
			}
			if got := taskNamed(t, e, "Run 1").ParentID; got != 0 {
				t.Errorf("under task %d", got)
			}
			if got := taskNamed(t, e, "Part").ParentID; got != monFix {
				t.Errorf("Part is under %d, want %d", got, monFix)
			}
		})
	}
}

// What was made while an older server wrote the file is left out, and does
// not cost the rest.
func TestImportAccountData_WhatWasMadeDuringTheExport(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	during := f.ExportedAt.Add(time.Second)
	site, doc, task := mfID(during, 1), mfID(during, 2), mfID(during, 3)
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: site, Name: "Late", CreatedAt: during})
	f.PanoDocs = append(f.PanoDocs, entity.AccountExportPanoDoc{ID: doc, Title: "Late doc", Markdown: "x", CreatedAt: during})
	f.Presets = append(f.Presets, entity.AccountExportPreset{WorkspaceID: site, Name: "late", Body: "x", CreatedAt: during})
	f.Tasks = append(f.Tasks, cutoffTask(task, monSite, 0, "Late task", during), cutoffTask(mfID(mon09, 70), site, 0, "In it", mon09))
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Workspaces != 1 || n.Tasks != 2 || n.PanoDocs != 1 || n.Presets != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	want := []string{
		`workspace "Late": it was made while the file was exported; a later export has it`,
		`preset "late" is left out: workspace "Late": it was made while the file was exported; a later export has it`,
		`Pano doc "Late doc" is left out: it was made while the file was exported; a later export has it`,
		`task "Late task" is left out: it was made while the file was exported; a later export has it`,
		`task "In it" is left out: workspace "Late": it was made while the file was exported; a later export has it`,
	}
	if !reflect.DeepEqual(n.Skipped, want) {
		t.Errorf("left out %q", n.Skipped)
	}
}

// An export has nothing made after its own time, nor what is in it.
func TestDropLater(t *testing.T) {
	at := mon10
	was, late := mfID(at, 1), mfID(at.Add(time.Millisecond), 1)
	e := &entity.AccountExport{
		ExportedAt: at,
		Workspaces: []entity.AccountExportWorkspace{{ID: was}, {ID: late}},
		Presets:    []entity.AccountExportPreset{{}, {WorkspaceID: was}, {WorkspaceID: late}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: late}, {WorkspaceID: was}},
		PanoDocs:   []entity.AccountExportPanoDoc{{ID: late}, {ID: was}},
		Tasks:      []entity.AccountExportTask{{ID: was}, {ID: late}},
		Events:     []entity.AccountExportEvent{{ID: late}, {ID: was}}, Triggers: []entity.AccountExportTrigger{{ID: late}, {ID: was}},
		Workflows: []entity.AccountExportWorkflow{{ID: was}, {ID: late}}, WorkflowSteps: []entity.AccountExportWorkflowStep{{ID: late, WorkflowID: was}, {ID: was, WorkflowID: was}, {ID: was, WorkflowID: late}},
		Skills: []entity.AccountExportSkill{{ID: late}, {ID: was}}, SkillFiles: []entity.AccountExportSkillFile{{SkillID: was}, {SkillID: late}},
		SkillWorkspaces: []entity.AccountExportSkillWorkspace{{SkillID: was, WorkspaceID: was}, {SkillID: late, WorkspaceID: was}, {SkillID: was, WorkspaceID: late}},
	}
	dropLater(e)
	want := &entity.AccountExport{
		ExportedAt: at,
		Workspaces: []entity.AccountExportWorkspace{{ID: was}},
		Presets:    []entity.AccountExportPreset{{}, {WorkspaceID: was}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: was}},
		PanoDocs:   []entity.AccountExportPanoDoc{{ID: was}},
		Tasks:      []entity.AccountExportTask{{ID: was}},
		Events:     []entity.AccountExportEvent{{ID: was}}, Triggers: []entity.AccountExportTrigger{{ID: was}},
		Workflows: []entity.AccountExportWorkflow{{ID: was}}, WorkflowSteps: []entity.AccountExportWorkflowStep{{ID: was, WorkflowID: was}},
		Skills: []entity.AccountExportSkill{{ID: was}}, SkillFiles: []entity.AccountExportSkillFile{{SkillID: was}}, SkillWorkspaces: []entity.AccountExportSkillWorkspace{{SkillID: was, WorkspaceID: was}},
	}
	if !reflect.DeepEqual(e, want) {
		t.Errorf("left %+v", e)
	}
}

// A file may nest its tasks, or give one many runs, as deep and as many as it
// holds: planning them takes no longer for it.
func TestCheckAccountImport_DeepAndWideTasks(t *testing.T) {
	const many = 50_000
	for name, parent := range map[string]func(i int) int64{
		"each under the last": func(i int) int64 { return mfID(mon09.Add(-time.Hour), int64(i)) },
		"all under one":       func(int) int64 { return monFix },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			f := mondayFile()
			for i := range many {
				under := monFix
				if i > 0 {
					under = parent(i - 1)
				}
				at := mon09.Add(-time.Hour).Add(time.Duration(i) * time.Microsecond)
				f.Tasks = append(f.Tasks, cutoffTask(mfID(mon09.Add(-time.Hour), int64(i)), monSite, under, "T", at))
			}
			start := time.Now()
			n, err := e.check(context.Background(), impUser, f)
			if err != nil || n.Tasks != many+2 {
				t.Fatalf("checked %d tasks, %v", n.Tasks, err)
			}
			// Quadratic, it is minutes.
			if took := time.Since(start); took > 30*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
}

// A file makes no second supervisor, whatever it writes the name with, nor by
// a fork of its own: the fork's tasks come into the account's supervisor.
func TestImportAccountData_NoSecondSupervisor(t *testing.T) {
	e := newImportEnv(t, true, "")
	e.image.EXPECT().ResizeBase64(impIcon, 32, 32).Return("small-icon", nil).Times(2) // checked, and imported
	f := importFile()
	f.Workspaces[0].Name = " supervisor "
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: fid(9), Name: "supervisor (fork)", ForkOfID: fid(1), CreatedAt: impAt})
	f.Tasks = append(f.Tasks, entity.AccountExportTask{ID: fid(40), WorkspaceID: fid(9), Title: "Forked", Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: impAt, UpdatedAt: impAt})
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Workspaces != 3 ||
		!reflect.DeepEqual(n.Skipped, []string{`workspace "supervisor (fork)" is left out, as a fork of the supervisor: its tasks come into the supervisor`}) {
		t.Fatalf("imported %+v, %v", n, err)
	}
	for _, title := range []string{"Route", "Forked"} {
		if ws := taskNamed(t, e, title).WorkspaceID; ws != impSupervisor {
			t.Errorf("%s is in %d, want the supervisor", title, ws)
		}
	}
	if left := count(t, e, &model.Workspace{}, "user_id = ? AND (TRIM(name) = 'supervisor' OR fork_of_id = ?)", impUser, impSupervisor); left != 1 {
		t.Errorf("%d supervisors", left)
	}
}

// A section over what an import takes is left out and said so; the rest of
// the file comes in, and a later file may bring the section.
func TestImportAccountData_ASectionThatIsTooLarge(t *testing.T) {
	e := newCutoffEnv(t)
	rec := &sectionRec{}
	e.c.addOns.AccountData = []AccountDataSection{rec.section("projects", 1)}
	f := mondayFile()
	f.Sections = map[string]entity.AccountExportSection{"projects": {Version: 9, TooLarge: true}}
	n, err := e.bring(context.Background(), impUser, 1, f)
	want := []string{fmt.Sprintf(`section "projects" is left out: it is larger than %d MB, the most an import takes of one`, entity.AccountImportMaxSectionBytes>>20)}
	if err != nil || n.Tasks != 2 || !reflect.DeepEqual(n.Skipped, want) {
		t.Fatalf("imported %+v, %v", n, err)
	}
	var last model.AccountImport
	if err := e.db.Take(&last).Error; err != nil || strings.Contains(last.Sections, "projects") {
		t.Errorf("last %+v, %v: want no cutoff for the section", last, err)
	}
}

// What an add-on does not find is its failure, and never read as the account
// or a page that is gone.
func TestImportAccountData_AnAddOnThatFindsNothing(t *testing.T) {
	e := newCutoffEnv(t)
	s := (&sectionRec{}).section("teams", 1)
	s.Write = func(base.Tx, addon.AccountDataImport) (addon.AccountDataResult, error) {
		return addon.AccountDataResult{}, addon.ErrNotFound
	}
	e.c.addOns.AccountData = []AccountDataSection{s}
	f := mondayFile()
	f.Sections = map[string]entity.AccountExportSection{"teams": {Version: 1, Data: json.RawMessage(`{}`)}}
	if _, err := e.bring(context.Background(), impUser, 1, f); err == nil || errors.Is(err, entity.ErrNotFound) || !strings.Contains(err.Error(), "teams") {
		t.Errorf("answered %v", err)
	}
}
