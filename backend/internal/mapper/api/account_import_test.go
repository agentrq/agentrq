// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// What the server exports, it reads back as it was, ids and all.
func TestAccountImportFileReadsAnExport(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	archived := at.Add(time.Hour)
	work := entity.AccountExportWork{EventID: 21, EmitEventID: 23, WorkspaceID: 7, Title: "T", Body: "B", Assignee: "agent", CreatedBy: "human", AllowAllCommands: true, Paused: true}
	export := entity.AccountExport{
		Version:    1,
		ExportedAt: at,
		Settings:   entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: "24h"}},
		Presets:    []entity.AccountExportPreset{{WorkspaceID: 0, Name: "review", Body: "b", CreatedAt: at}},
		Workspaces: []entity.AccountExportWorkspace{{ID: 7, Name: "Site", Description: "d", Icon: "i", WorkingDirectory: "/w", SelfLearningLoopNote: "n", ForkOfID: 3, CreatedAt: at, ArchivedAt: &archived,
			Notifications: &entity.AccountExportNotifications{TaskCreated: true, Email: true}, ClearContextDefault: new(bool), InputSendDelaySeconds: new(int), AllowAllCommands: true, AllowedTools: true}},
		HasLinks:     true,
		TaskBlockers: []entity.AccountExportTaskBlocker{{TaskID: 10, BlockerID: 9}},
		PanoDocTasks: []entity.AccountExportPanoDocTask{{DocID: 4, TaskID: 10, Unticked: true}, {DocID: 4, TaskID: 9}},
		Memories:     []entity.AccountExportMemory{{WorkspaceID: 7, Name: "memory.md", Content: "# m", UpdatedAt: at}},
		PanoDocs:     []entity.AccountExportPanoDoc{{ID: 4, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: "blue", TTLDays: 30}},
		Tasks: []entity.AccountExportTask{{
			ID: 10, WorkspaceID: 7, ParentID: 9, Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent",
			CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at,
			CompletionTriggerType: 2, EventID: 21, WorkflowID: 24, WorkflowDepth: 1, FromEventID: 23,
			Messages: []entity.AccountExportMessage{{Sender: "agent", Text: "done", CreatedAt: at}},
		}},
		HasEvents:     true,
		Events:        []entity.AccountExportEvent{{ID: 21, Name: "deployed", PayloadGuidelines: "g"}},
		Triggers:      []entity.AccountExportTrigger{{ID: 22, AccountExportWork: work, TargetKind: "project", TargetID: 5}},
		Workflows:     []entity.AccountExportWorkflow{{ID: 24, Name: "release", Description: "d", StartEventID: 21, Layout: json.RawMessage(`{"event:1":{"x":1,"y":2}}`)}, {ID: 27, Name: "plain"}},
		WorkflowSteps: []entity.AccountExportWorkflowStep{{ID: 25, WorkflowID: 24, AccountExportWork: work}},
		HasSkills:     true, Skills: []entity.AccountExportSkill{{ID: 31, Name: "ship", Disabled: true, CreatedAt: at, UpdatedAt: at}},
		SkillFiles: []entity.AccountExportSkillFile{{SkillID: 31, Path: "SKILL.md", Content: "# s"}}, SkillWorkspaces: []entity.AccountExportSkillWorkspace{{SkillID: 31, WorkspaceID: 7}},
		Sections: map[string]entity.AccountExportSection{"teams": {Version: 2, Data: json.RawMessage(`{"teams":[]}`)}},
	}
	got := FromAccountImportFileToEntity(bytes.NewReader(exportFileOf(t, &export)))
	export.Kind = addon.AccountFileKind
	// The profile is the exporting account's, and never read back.
	if got == nil || !reflect.DeepEqual(*got, export) {
		t.Errorf("read back\n%+v\nwant\n%+v", got, export)
	}
}

func TestAccountImportFileWithNoSettings(t *testing.T) {
	got := FromAccountImportFileToEntity(strings.NewReader(`{"version":1}`))
	if got == nil || len(got.Settings) != 0 || got.Version != 1 || got.HasEvents {
		t.Errorf("FromAccountImportFileToEntity = %+v", got)
	}
}

func TestAccountImportFileIsNilForWhatIsNotJSONOfAnExport(t *testing.T) {
	for _, file := range []string{
		"", "[]", `{"version":"1"}`, "\x1f\x8b gzip", `{"version":1`, `{"version":1} {}`, `{"version":1,`, `{"version":1,}`, `{1:2}`,
		`{"settings":[]}`, `{"workspaces":{}}`, `{"workspaces":[1]}`, `{"presets":[1]}`, `{"memories":[1]}`, `{"panoDocs":[1]}`, `{"tasks":[1]}`, `{"events":[1]}`, `{"triggers":[1]}`, `{"workflows":[1]}`, `{"workflowSteps":[1]}`, `{"skills":[1]}`, `{"skillFiles":[1]}`, `{"skillWorkspaces":[1]}`, `{"tasks":[{"id":1}]}`,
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

func TestAccountImportStatusWords(t *testing.T) {
	for s, want := range map[entity.AccountImportStatus]string{
		entity.AccountImportChecked: "checked", entity.AccountImportQueued: "queued", entity.AccountImportRunning: "running", entity.AccountImportDone: "done", entity.AccountImportFailed: "failed",
	} {
		b := string(FromAccountImportJobEntityToHTTPResponse(&entity.AccountImportJob{Status: s}))
		counted := s == entity.AccountImportChecked || s == entity.AccountImportDone
		if !strings.Contains(b, `"status":"`+want+`"`) || strings.Contains(b, `"counts":null`) == counted {
			t.Errorf("%s: %s", want, b)
		}
	}
}

func TestARefusedImportSaysWhenToTryAgain(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	if b, code := FromErrorToHTTPResponse(&entity.AccountImportError{Status: 429, Message: "often", RetryAt: at}); code != 429 || string(b) != `{"error":{"message":"often","code":429,"retryAt":"2026-12-29T10:00:00Z"}}` {
		t.Errorf("answered %d %s", code, b)
	}
	if b, code := FromErrorToHTTPResponse(&entity.AccountImportError{Status: 409, Message: "busy"}); code != 409 || string(b) != `{"error":{"message":"busy","code":409}}` {
		t.Errorf("answered %d %s", code, b)
	}
}

func TestAccountImportFileIsBounded(t *testing.T) {
	const records, messages = entity.AccountImportMaxRecords, entity.AccountImportMaxMessages
	for name, f := range map[string]struct {
		file              io.Reader
		records, messages int
	}{
		"the most messages": {repeated(`{"tasks":[{"messages":[`, `{},`, `{}]}]}`, messages-1), 1, messages},
		"the most presets":  {repeated(`{"presets":[`, `{},`, `{}]}`, records-1), records, 0},
		// Read no further than one too many.
		"messages": {repeated(`{"tasks":[{"messages":[`, `{},`, `{}]}]}`, messages+5), 1, messages + 1},
		"presets":  {repeated(`{"presets":[`, `{},`, `{}]}`, records+5), records + 1, 0},
	} {
		if got := FromAccountImportFileToEntity(f.file); got == nil || got.Records() != f.records || got.Messages() != f.messages {
			t.Errorf("%s: read %v, want %d records and %d messages", name, got != nil, f.records, f.messages)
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

// A text left out of the answer is null, and an empty one is not.
func TestAccountImportResponse_AgentTexts(t *testing.T) {
	j := entity.AccountImportJob{AccountImportResult: entity.AccountImportResult{Imported: entity.AccountImported{AgentTexts: []entity.AccountImportText{
		{Kind: entity.AccountImportTextWorkspace, Title: "Site"}, {Kind: entity.AccountImportTextMemory, Title: "Site: m", Apart: true}}}}}
	if got := string(FromAccountImportJobEntityToHTTPResponse(&j)); !strings.Contains(got, `"agentTexts":[{"kind":"workspace","title":"Site","text":""},{"kind":"memory","title":"Site: m","text":null}]`) {
		t.Errorf("answered %s", got)
	}
}

func TestAccountImportTextRequest(t *testing.T) {
	app := fiber.New()
	app.Post("/", func(c fiber.Ctx) error {
		at, ok := FromHTTPRequestToAccountImportTextAt(c)
		return c.Send(FromAccountImportTextToHTTPResponse(fmt.Sprint(at, ok)))
	})
	for query, want := range map[string]string{"": "0 false", "?text=2": "2 true", "?text=two": "-1 true"} {
		res, err := app.Test(httptest.NewRequest("POST", "/"+query, nil))
		if err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(res.Body); string(body) != `{"text":"`+want+`"}` {
			t.Errorf("%q asks for %s, want %s", query, body, want)
		}
	}
}

// Links past the most an import reads are counted, and refuse nothing.
func TestAccountImportFile_ReadsSoManyLinks(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"version":1,"exportedAt":"2026-11-28T10:00:00Z","taskBlockers":[`)
	for i := range entity.AccountImportMaxLinks + 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{}`)
	}
	b.WriteString(`],"panoDocTasks":[{"docId":"4"}],"tasks":[{"id":"5"}]}`)
	out := FromAccountImportFileToEntity(strings.NewReader(b.String()))
	if out == nil || len(out.TaskBlockers) != entity.AccountImportMaxLinks || len(out.PanoDocTasks) != 0 || out.LinksDropped != 3 || len(out.Tasks) != 1 || out.Records() != 1 {
		t.Fatal("not read as it should be")
	}
}
