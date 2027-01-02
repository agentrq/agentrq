// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

// exportFileOf is the file of an export, written in the parts given.
func exportFileOf(t *testing.T, parts ...*entity.AccountExport) []byte {
	t.Helper()
	var file bytes.Buffer
	w := NewAccountExportWriter(&file)
	for _, part := range parts {
		if err := w.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil || w.Size() != file.Len() {
		t.Fatalf("closed %d bytes as %d, %v", file.Len(), w.Size(), err)
	}
	return file.Bytes()
}

func TestAccountExportResponse(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	archived := at.Add(time.Hour)
	id := func(n int64) string { return monoflake.ID(n).String() }
	raw := exportFileOf(t, &entity.AccountExport{
		Version:    1,
		ExportedAt: at,
		Profile:    entity.AccountExportProfile{ID: 5, Email: "ada@example.com", Name: "Ada"},
		Settings:   entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: "24h"}, entity.SettingsEmail: {entity.SettingNews: "on"}},
		Presets:    []entity.AccountExportPreset{{WorkspaceID: 0, Name: "review", Body: "b", CreatedAt: at}},
		Workspaces: []entity.AccountExportWorkspace{{ID: 7, Name: "Site", Description: "d", Icon: "i", WorkingDirectory: "/w", SelfLearningLoopNote: "n", ForkOfID: 3, CreatedAt: at, ArchivedAt: &archived}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: 7, Name: "memory.md", Content: "# m", UpdatedAt: at}},
		PanoDocs: []entity.AccountExportPanoDoc{{ID: 4, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: "blue", TTLDays: 30,
			Files: []entity.AccountExportFile{{ID: "f", Name: "c.pdf", Type: "application/pdf", Size: 3, Linked: true}}}},
		Tasks: []entity.AccountExportTask{{
			ID: 10, WorkspaceID: 7, Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent",
			CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at,
			Files:    []entity.AccountExportFile{{ID: "t", Name: "a.png", Type: "image/png", URL: "https://files.example/t"}},
			Messages: []entity.AccountExportMessage{{Sender: "agent", Text: "done", CreatedAt: at, Files: []entity.AccountExportFile{{ID: "m"}}}},
		}},
		TaskBlockers:     []entity.AccountExportTaskBlocker{{TaskID: 10, BlockerID: 9}},
		PanoDocTasks:     []entity.AccountExportPanoDocTask{{DocID: 4, TaskID: 10, Unticked: true}},
		MergedWorkspaces: []entity.AccountExportMergedWorkspace{{ID: 8, WorkspaceID: 7, Name: "Site", MergedAt: at, Description: "d", OtherDescription: "o", Taken: `{"tasks":["a"]}`}},
		Sections:         map[string]entity.AccountExportSection{"teams": {Version: 2, Data: json.RawMessage(`{"teams":[]}`)}},
	})
	assertCamelCase(t, raw)
	checkResponse(t, raw, view.AccountExport{
		AccountExportHead: view.AccountExportHead{
			Kind: "account", Version: 1,
			ExportedAt: at,
			Profile:    view.AccountExportProfile{ID: id(5), Email: "ada@example.com", Name: "Ada"},
			Settings:   view.AccountSettings{Display: view.DisplaySettings{TimeFormat: "24h"}, Email: view.EmailSettings{News: "on"}},
		},
		Presets:          []view.AccountExportPreset{{WorkspaceID: "", Name: "review", Body: "b", CreatedAt: at}},
		Workspaces:       []view.AccountExportWorkspace{{ID: id(7), Name: "Site", Description: "d", Icon: "i", WorkingDirectory: "/w", SelfLearningLoopNote: "n", ForkOfID: id(3), CreatedAt: at, ArchivedAt: &archived}},
		Memories:         []view.AccountExportMemory{{WorkspaceID: id(7), Name: "memory.md", Content: "# m", UpdatedAt: at}},
		TaskBlockers:     []view.AccountExportTaskBlocker{{TaskID: id(10), BlockerID: id(9)}},
		PanoDocTasks:     []view.AccountExportPanoDocTask{{DocID: id(4), TaskID: id(10), Unticked: true}},
		MergedWorkspaces: []view.AccountExportMergedWorkspace{{ID: id(8), WorkspaceID: id(7), Name: "Site", MergedAt: at, Description: "d", OtherDescription: "o", Taken: json.RawMessage(`{"tasks":["a"]}`)}},
		PanoDocs: []view.AccountExportListedDoc{{AccountExportPanoDoc: view.AccountExportPanoDoc{ID: id(4), Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: "blue", TTLDays: 30},
			Files: []view.AccountExportFile{{ID: "f", Name: "c.pdf", Type: "application/pdf", Size: 3, Linked: true}}}},
		Tasks: []view.AccountExportListedTask{{AccountExportTask: view.AccountExportTask{
			ID: id(10), WorkspaceID: id(7), ParentID: "", Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent",
			CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at},
			Attachments: []view.AccountExportFile{{ID: "t", Name: "a.png", Type: "image/png", URL: "https://files.example/t"}},
			Messages:    []view.AccountExportListedMessage{{AccountExportMessage: view.AccountExportMessage{Sender: "agent", Text: "done", CreatedAt: at}, Attachments: []view.AccountExportFile{{ID: "m"}}}},
		}},
		Events: []view.AccountExportEvent{}, Triggers: []view.AccountExportTrigger{}, Workflows: []view.AccountExportWorkflow{}, WorkflowSteps: []view.AccountExportWorkflowStep{},
		Skills: []view.AccountExportSkill{}, SkillFiles: []view.AccountExportSkillFile{}, SkillWorkspaces: []view.AccountExportSkillWorkspace{},
		Sections: map[string]view.AccountExportSection{"teams": {Version: 2, Data: json.RawMessage(`{"teams":[]}`)}},
	})
}

func TestAccountExportResponse_AnEmptyAccountIsEmptyLists(t *testing.T) {
	raw := exportFileOf(t, &entity.AccountExport{})
	for _, key := range []string{`"presets":[]`, `"workspaces":[]`, `"memories":[]`, `"panoDocs":[]`, `"tasks":[]`, `"events":[]`, `"triggers":[]`, `"workflows":[]`, `"workflowSteps":[]`, `"skills":[]`, `"skillFiles":[]`, `"skillWorkspaces":[]`, `"sections":{}`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("%s has no %s", raw, key)
		}
	}
}

// The parts put one after another are the file that all at once makes, and a
// file is an ordinary JSON of its view.
func TestAccountExportWriter_PartsAreTheWholeFile(t *testing.T) {
	head := entity.AccountExport{Version: 1, OrganizationName: "Engine <Works>"}
	tasks := []entity.AccountExportTask{{ID: 1, Title: "a & b"}, {ID: 2}, {ID: 3}}
	sections := map[string]entity.AccountExportSection{"projects": {Version: 2, Data: json.RawMessage(`{"a": 1}`)}, "teams": {Version: 1, Data: json.RawMessage(`[]`)}}
	whole := head
	whole.Presets, whole.Tasks, whole.Sections = []entity.AccountExportPreset{{Name: "p"}}, tasks, sections
	parts := exportFileOf(t, &head, &entity.AccountExport{Presets: whole.Presets}, &entity.AccountExport{}, &entity.AccountExport{Tasks: tasks[:2]}, &entity.AccountExport{Tasks: tasks[2:]},
		&entity.AccountExport{Sections: map[string]entity.AccountExportSection{"projects": sections["projects"]}}, &entity.AccountExport{Sections: map[string]entity.AccountExportSection{"teams": sections["teams"]}})
	if all := exportFileOf(t, &whole); !bytes.Equal(parts, all) {
		t.Errorf("in parts\n%s\nat once\n%s", parts, all)
	}
	var read view.AccountExport
	if err := json.Unmarshal(parts, &read); err != nil || len(read.Tasks) != 3 || read.Tasks[0].Title != "a & b" || len(read.Sections) != 2 || read.OrganizationName != "Engine <Works>" {
		t.Fatalf("read %+v, %v", read, err)
	}
	encoded, _ := json.Marshal(read)
	if string(encoded) != string(bytes.Replace(parts, []byte(`{"a": 1}`), []byte(`{"a":1}`), 1)) {
		t.Errorf("the file is\n%s\nand its view\n%s", parts, encoded)
	}
}

func TestAccountExportWriter_APartOutOfItsOrder(t *testing.T) {
	w := NewAccountExportWriter(io.Discard)
	if err := w.Write(&entity.AccountExport{Tasks: []entity.AccountExportTask{{ID: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(&entity.AccountExport{Presets: []entity.AccountExportPreset{{Name: "p"}}}); !errors.Is(err, ErrExportOrder) {
		t.Errorf("wrote it: %v", err)
	}
}

// failingAfter takes n writes and fails the next.
type failingAfter struct{ n int }

func (f *failingAfter) Write(p []byte) (int, error) {
	if f.n--; f.n < 0 {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func TestAccountExportWriter_AnyFailedWriteIsItsError(t *testing.T) {
	part := &entity.AccountExport{Presets: []entity.AccountExportPreset{{}, {}}, Sections: map[string]entity.AccountExportSection{"teams": {Data: json.RawMessage("1")}}}
	for n := 0; ; n++ {
		w := NewAccountExportWriter(&failingAfter{n})
		err := w.Write(part)
		if err == nil {
			err = w.Close()
		}
		if err == nil {
			if n < 20 {
				t.Errorf("a file took %d writes", n)
			}
			break
		}
		if !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("write %d failed, and it answered %v", n+1, err)
		}
	}
	w := NewAccountExportWriter(&failingAfter{1})
	if err := w.Write(&entity.AccountExport{}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); !errors.Is(err, io.ErrShortWrite) {
		t.Errorf("closing answered %v", err)
	}
}

// The files a record lists are read one by one, as many as an import reads of
// all together, and what is no file refuses nothing.
func TestImportReadsTheFilesOfARecord(t *testing.T) {
	maxListed = 7
	t.Cleanup(func() { maxListed = entity.AccountImportMaxListedFiles })
	files := `[{"id":"f","name":"a","type":"b","size":3,"url":"https://files.example/f"},{"id":"long","url":"https://` + strings.Repeat("a", 5000) + `"},7]`
	raw := `{"kind":"account","version":1,"panoDocs":[{"title":"Plan","files":` + files + `}],"tasks":[{"title":"Fix","attachments":` + files + `,"messages":[{"text":"done","attachments":` + files + `}]}]}`
	got := FromAccountImportFileToEntity(strings.NewReader(raw))
	if got == nil {
		t.Fatal("the file is taken for no export")
	}
	want := []entity.AccountExportFile{{ID: "f", Name: "a", Type: "b", Size: 3, URL: "https://files.example/f"}, {ID: "long"}, {}}
	if len(got.PanoDocs) != 1 || got.PanoDocs[0].Title != "Plan" || !slices.Equal(got.PanoDocs[0].Files, want) || len(got.Tasks) != 1 || !slices.Equal(got.Tasks[0].Files, want) ||
		len(got.Tasks[0].Messages) != 1 || got.Tasks[0].Messages[0].Text != "done" || !slices.Equal(got.Tasks[0].Messages[0].Files, want[:1]) || got.MoreFiles != 2 {
		t.Errorf("read %+v", got)
	}
	got = FromAccountImportFileToEntity(strings.NewReader(`{"kind":"account","version":1,"tasks":[{"title":"A","attachments":{"id":"f"}},{"title":"B","attachments":null},{"title":"C","attachments":[` + strings.Repeat("{},", 9) + `{}]},{"title":"D","attachments":[{}]}]}`))
	if got == nil || len(got.Tasks) != 4 || got.Tasks[0].Files != nil || got.Tasks[1].Files != nil || len(got.Tasks[2].Files) != 7 || got.Tasks[3].Files != nil || got.MoreFiles != 4 {
		t.Errorf("read %+v", got)
	}
}
