// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"io"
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
		Sections: map[string]entity.AccountExportSection{"teams": {Version: 2, Data: json.RawMessage(`{"teams":[]}`)}},
	}
	got := FromAccountImportFileToEntity(bytes.NewReader(FromAccountExportResponseEntityToHTTPResponse(&export)))
	// The profile is the exporting account's, and never read back.
	if got == nil || !reflect.DeepEqual(*got, export) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, export)
	}
}

func TestAccountImportFileWithNoSettings(t *testing.T) {
	got := FromAccountImportFileToEntity(strings.NewReader(`{"version":1}`))
	if got == nil || len(got.Settings) != 0 || got.Version != 1 {
		t.Errorf("FromAccountImportFileToEntity = %+v", got)
	}
}

func TestAccountImportFileIsNilForWhatIsNotJSONOfAnExport(t *testing.T) {
	for _, file := range []string{
		"", "[]", `{"version":"1"}`, "\x1f\x8b gzip", `{"version":1`, `{"version":1} {}`, `{"version":1,`, `{"version":1,}`, `{1:2}`,
		`{"settings":[]}`, `{"workspaces":{}}`, `{"workspaces":[1]}`, `{"presets":[1]}`, `{"memories":[1]}`, `{"panoDocs":[1]}`, `{"tasks":[1]}`, `{"tasks":[{"id":1}]}`,
		`{"tasks":[{"messages":[1]}]}`, `{"tasks":[{"messages":[`, `{"sections":[]}`, `{"sections":{"teams":1}}`, `{"later":}`, `{"tasks"`,
	} {
		if got := FromAccountImportFileToEntity(strings.NewReader(file)); got != nil {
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
	got := FromAccountImportFileToEntity(strings.NewReader(file))
	ids := []int64{got.Workspaces[0].ID, got.Workspaces[0].ForkOfID, got.Presets[0].WorkspaceID, got.Memories[0].WorkspaceID, got.PanoDocs[0].ID, got.Tasks[0].ID, got.Tasks[0].WorkspaceID, got.Tasks[0].ParentID}
	if want := []int64{-1, 1, -1, -1, -1, -1, 1, 0}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids %v, want %v", ids, want)
	}
}

// Fields a newer server adds, and an older one leaves out or empty, are no
// fault; the file's names of people are not read.
func TestAccountImportFileReadsWhatItKnows(t *testing.T) {
	got := FromAccountImportFileToEntity(strings.NewReader(`{"later":{"a":[1]},"version":1,"organizationName":"Eve's","profile":{"id":"x"},"presets":null,"sections":null,
		"tasks":[null,{"id":"00000000001","createdByName":"Eve","later":[1],"messages":null},{"messages":[{"sender":"human","personName":"Eve","text":"go"}]}]}`))
	want := []entity.AccountExportTask{{}, {ID: 1}, {Messages: []entity.AccountExportMessage{{Sender: "human", Text: "go"}}}}
	if got == nil || got.Version != 1 || got.OrganizationName != "" || got.Profile != (entity.AccountExportProfile{}) || !reflect.DeepEqual(got.Tasks, want) {
		t.Errorf("read %+v", got)
	}
}

// repeated reads part times over, between before and after.
func repeated(before, part, after string, times int) io.Reader {
	parts := []io.Reader{strings.NewReader(before)}
	for ; times > 0; times -= 1000 {
		parts = append(parts, strings.NewReader(strings.Repeat(part, min(times, 1000))))
	}
	return io.MultiReader(append(parts, strings.NewReader(after))...)
}

func TestAccountImportFileIsBounded(t *testing.T) {
	const max = entity.AccountImportMaxRecords
	if got := FromAccountImportFileToEntity(repeated(`{"tasks":[{"messages":[`, `{},`, `{}]}]}`, max-2)); got == nil || got.Records() != max {
		t.Errorf("%d records were not read", max)
	}
	for name, file := range map[string]io.Reader{
		"messages": repeated(`{"tasks":[{"messages":[`, `{},`, `{}]}]}`, max+5),
		"presets":  repeated(`{"presets":[`, `{},`, `{}]}`, max+5),
	} {
		if got := FromAccountImportFileToEntity(file); got == nil || got.Records() <= max || got.Records() > max+2 {
			t.Errorf("%s: %d records read of too many, want one past the most", name, got.Records())
		}
	}
	mib := strings.Repeat("a", 1<<20)
	if got := FromAccountImportFileToEntity(repeated(`{"tasks":[{"title":"`, mib, `"}]}`, entity.AccountImportMaxRecordBytes>>20+1)); got != nil {
		t.Error("a record over the limit was read")
	}
	// Records of nearly the limit are each within it.
	big := `{"body":"` + strings.Repeat("a", entity.AccountImportMaxRecordBytes-(2<<20)) + `"},`
	if got := FromAccountImportFileToEntity(repeated(`{"tasks":[`, big, `{}]}`, 3)); got == nil || len(got.Tasks) != 4 {
		t.Error("records within the limit were refused")
	}
}
