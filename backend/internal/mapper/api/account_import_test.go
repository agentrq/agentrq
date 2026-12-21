// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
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
	got, err := FromAccountImportFileToEntity(FromAccountExportResponseEntityToHTTPResponse(&export))
	if err != nil {
		t.Fatalf("FromAccountImportFileToEntity: %v", err)
	}
	// The profile is the exporting account's, and never read back.
	if !reflect.DeepEqual(got, export) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, export)
	}
}

func TestAccountImportFileWithNoSettings(t *testing.T) {
	got, err := FromAccountImportFileToEntity([]byte(`{"version":1}`))
	if err != nil || len(got.Settings) != 0 || got.Tasks == nil {
		t.Errorf("FromAccountImportFileToEntity = %+v, %v", got, err)
	}
}

func TestAccountImportFileRefusesWhatIsNotAnExport(t *testing.T) {
	for _, file := range []string{"", "[]", `{"version":0}`, `{"tasks":[]}`, "\x1f\x8b gzip"} {
		_, err := FromAccountImportFileToEntity([]byte(file))
		var refused *entity.AccountImportRefused
		if !errors.As(err, &refused) || refused.Problems[0] != "it is not an AgentRQ data export" {
			t.Errorf("%q = %v", file, err)
		}
	}
}

func TestAccountImportFileRefusesIdsThatAreNotOnes(t *testing.T) {
	file := `{"version":1,
		"workspaces":[{"id":"ABC-0","name":"Site","forkOfId":"00000000001"}],
		"presets":[{"workspaceId":"x","name":"review"}],
		"memories":[{"workspaceId":"00000000000","name":"memory.md"}],
		"panoDocs":[{"id":"0000000000000000000002","title":"Plan"}],
		"tasks":[{"id":"!","workspaceId":"00000000001","parentId":"zz","title":"Fix"}]}`
	_, err := FromAccountImportFileToEntity([]byte(file))
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) {
		t.Fatalf("FromAccountImportFileToEntity = %v", err)
	}
	want := []string{
		`workspace "Site" has an id that is not one: "ABC-0"`,
		`preset "review" has an id that is not one: "x"`,
		`memory "memory.md" has an id that is not one: "00000000000"`,
		`Pano doc "Plan" has an id that is not one: "0000000000000000000002"`,
		`task "Fix" has an id that is not one: "!"`,
		`task "Fix" has an id that is not one: "zz"`,
	}
	if !reflect.DeepEqual(refused.Problems, want) {
		t.Errorf("problems\n%s\nwant\n%s", strings.Join(refused.Problems, "\n"), strings.Join(want, "\n"))
	}
}

func TestAccountImportFileNamesSoManyBadIdsAndCountsTheRest(t *testing.T) {
	var tasks []string
	for i := range entity.AccountImportMaxProblems + 3 {
		tasks = append(tasks, fmt.Sprintf(`{"id":"bad-%d","title":"T"}`, i))
	}
	_, err := FromAccountImportFileToEntity([]byte(`{"version":1,"tasks":[` + strings.Join(tasks, ",") + `]}`))
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) || len(refused.Problems) != entity.AccountImportMaxProblems+1 || refused.Problems[entity.AccountImportMaxProblems] != "and 3 more problems" {
		t.Errorf("FromAccountImportFileToEntity = %v", err)
	}
}
