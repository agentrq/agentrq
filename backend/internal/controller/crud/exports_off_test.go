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
	e.controller.(*controller).addOns.AccountData = []AccountDataSection{of("teams"), of("projects")}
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
	if !slices.ContainsFunc(rs.Notes, func(n addon.DataNote) bool { return strings.Contains(n.Text, "switched off exports of teams") }) {
		t.Errorf("said %+v", rs.Notes)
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
