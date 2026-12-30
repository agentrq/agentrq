// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

func exportsOff(t *testing.T, off entity.ExportSwitches) {
	t.Helper()
	t.Cleanup(func() { entity.ExportsOff = entity.ExportSwitches{} })
	entity.ExportsOff = off
}

// The mock fails on any read: an export switched off is neither counted nor read.
func TestExportAccountData_SwitchedOff(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	exportsOff(t, entity.ExportSwitches{Accounts: true})
	if _, err := exportWhole(e.controller, exportRequest()); !errors.Is(err, entity.ErrExportOff) {
		t.Errorf("exported with %v", err)
	}
}

// Teams kept on the server are not in an account's file either, which says so.
func TestExportAccountData_LeavesOutWhatIsSwitchedOff(t *testing.T) {
	noExportCap(t)
	exportsOff(t, entity.ExportSwitches{Teams: true})
	e := newMachineTelemetryEnv(t)
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, gomock.Any(), gomock.Any()).Return(nil, nil)
	of := func(name string) AccountDataSection {
		s := (&sectionRec{}).section(name, 1)
		s.Export = func(context.Context, int64) (json.RawMessage, error) {
			if name == "teams" {
				t.Error("the teams were read")
			}
			return json.RawMessage(`{}`), nil
		}
		return s
	}
	c := e.controller.(*controller)
	c.addOns.AccountData = []AccountDataSection{of("teams"), of("projects")}
	c.addOns.ExportNotes = []ExportNotes{
		{Name: "teams", Say: func(context.Context, int64, int64) ([]addon.DataNote, error) {
			return []addon.DataNote{{Text: "Export your teams on their own page"}}, nil
		}},
		{Name: "projects", Say: func(ctx context.Context, _, _ int64) ([]addon.DataNote, error) {
			return []addon.DataNote{{Text: strings.Join(addon.ExportWithout(ctx), " ") + " asked"}}, nil
		}},
	}
	var sections []string
	rs, err := e.controller.ExportAccountData(context.Background(), exportRequest(), func(part *entity.AccountExport) error {
		for name := range part.Sections {
			sections = append(sections, name)
		}
		return nil
	})
	if err != nil || !slices.Equal(sections, []string{"projects"}) {
		t.Fatalf("exported %q, %v", sections, err)
	}
	if len(rs.Notes) != 2 || !strings.Contains(rs.Notes[0].Text, "switched off exports of teams") || rs.Notes[1].Text != "teams asked" {
		t.Errorf("said %+v", rs.Notes)
	}
}

// A trigger into a project says what the project is asked to do.
func TestExportAccountData_LeavesOutTriggersIntoWhatIsSwitchedOff(t *testing.T) {
	noExportCap(t)
	e := newCutoffEnv(t)
	for _, row := range []any{
		&model.Event{ID: 71, UserID: impUser, Name: "done"},
		&model.EventTrigger{ID: 72, EventID: 71, UserID: impUser, Title: "Task", WorkspaceID: 5},
		&model.EventTrigger{ID: 73, EventID: 71, UserID: impUser, Title: "Issue", TargetKind: "project", TargetID: 9},
	} {
		if err := e.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	titles := func() (out []string) {
		var x entity.AccountExport
		if err := e.c.exportEvents(context.Background(), impUser, &x); err != nil {
			t.Fatal(err)
		}
		for _, trigger := range x.Triggers {
			out = append(out, trigger.Title)
		}
		return out
	}
	if got := titles(); !slices.Equal(got, []string{"Task", "Issue"}) {
		t.Errorf("exported %q", got)
	}
	exportsOff(t, entity.ExportSwitches{Projects: true})
	if got := titles(); !slices.Equal(got, []string{"Task"}) {
		t.Errorf("exported %q with projects off", got)
	}
}

func TestExportDataFile_SwitchedOff(t *testing.T) {
	e, r := newFileEnv(t)
	export := func() error {
		_, err := e.c.ExportDataFile(context.Background(), teamOf(fileTeam), mapper.NewDataFileWriter(&bytes.Buffer{}))
		return err
	}
	exportsOff(t, entity.ExportSwitches{Accounts: true, Teams: true})
	if err := export(); !errors.Is(err, entity.ErrExportOff) || len(r.exported) != 0 {
		t.Errorf("exported %d with %v", len(r.exported), err)
	}
	// Who may not know of the team learns nothing of it.
	r.mayExport = addon.ErrNotFound
	if err := export(); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("somebody not in it is told %v", err)
	}
	r.mayExport = nil
	entity.ExportsOff = entity.ExportSwitches{Projects: true}
	if err := export(); err != nil || !slices.Equal(r.without, []string{"projects"}) {
		t.Errorf("exported without %q, %v", r.without, err)
	}
}
