// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// What the server exports, it reads back as it was, ids and all.
func TestAccountImportFileReadsAnExport(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	archived := at.Add(time.Hour)
	export := entity.AccountExport{
		Version:    1,
		ExportedAt: at,
		Settings:   entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: "24h"}},
		Presets:    []entity.AccountExportPreset{{WorkspaceID: 0, Name: "review", Body: "b", CreatedAt: at}},
		Workspaces: []entity.AccountExportWorkspace{{ID: 7, Name: "Site", Description: "d", Icon: "i", WorkingDirectory: "/w", SelfLearningLoopNote: "n", ForkOfID: 3, CreatedAt: at, ArchivedAt: &archived}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: 7, Name: "memory.md", Content: "# m", UpdatedAt: at}},
		PanoDocs:   []entity.AccountExportPanoDoc{{ID: 4, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at}},
		Tasks: []entity.AccountExportTask{{
			ID: 10, WorkspaceID: 7, ParentID: 9, Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent",
			CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at,
			Messages: []entity.AccountExportMessage{{Sender: "agent", Text: "done", CreatedAt: at}},
		}},
	}
	got := FromAccountImportFileToEntity(FromAccountExportResponseEntityToHTTPResponse(&export))
	// The profile is the exporting account's, and never read back.
	if got == nil || !reflect.DeepEqual(*got, export) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, export)
	}
}

func TestAccountImportFileWithNoSettings(t *testing.T) {
	got := FromAccountImportFileToEntity([]byte(`{"version":1}`))
	if got == nil || len(got.Settings) != 0 || got.Tasks == nil {
		t.Errorf("FromAccountImportFileToEntity = %+v", got)
	}
}

func TestAccountImportFileIsNilForWhatIsNotJSONOfAnExport(t *testing.T) {
	for _, file := range []string{"", "[]", `{"version":"1"}`, "\x1f\x8b gzip"} {
		if got := FromAccountImportFileToEntity([]byte(file)); got != nil {
			t.Errorf("%q = %+v, want nil", file, got)
		}
	}
}

// An id the server could not have written is -1, for the controller to
// refuse; none is 0.
func TestAccountImportFileMarksIdsThatAreNotOnes(t *testing.T) {
	file := `{"version":1,
		"workspaces":[{"id":"ABC-0","forkOfId":"00000000001"}],
		"presets":[{"workspaceId":"x"}],
		"memories":[{"workspaceId":"00000000000"}],
		"panoDocs":[{"id":"0000000000000000000002"}],
		"tasks":[{"id":"!","workspaceId":"00000000001","parentId":""}]}`
	got := FromAccountImportFileToEntity([]byte(file))
	ids := []int64{got.Workspaces[0].ID, got.Workspaces[0].ForkOfID, got.Presets[0].WorkspaceID, got.Memories[0].WorkspaceID, got.PanoDocs[0].ID, got.Tasks[0].ID, got.Tasks[0].WorkspaceID, got.Tasks[0].ParentID}
	if want := []int64{-1, 1, -1, -1, -1, -1, 1, 0}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids %v, want %v", ids, want)
	}
}
