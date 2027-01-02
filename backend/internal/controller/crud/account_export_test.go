// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	s3mocks "github.com/agentrq/agentrq/backend/internal/service/mocks/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// noExportCap turns the daily cap off for a test about what is read.
func noExportCap(t *testing.T) {
	t.Helper()
	before := AccountMaxExportsPerDay
	AccountMaxExportsPerDay = 0
	t.Cleanup(func() { AccountMaxExportsPerDay = before })
}

func exportCap(t *testing.T, n int) {
	t.Helper()
	before := AccountMaxExportsPerDay
	AccountMaxExportsPerDay = n
	t.Cleanup(func() { AccountMaxExportsPerDay = before })
}

func exportRequest() entity.ExportAccountDataRequest {
	return entity.ExportAccountDataRequest{UserID: testUserIDStr, Email: "ada@example.com", Name: "Ada"}
}

// joined puts part's records after whole's.
func joined(whole, part *entity.AccountExport) {
	whole.Presets = append(whole.Presets, part.Presets...)
	whole.Workspaces = append(whole.Workspaces, part.Workspaces...)
	whole.Memories = append(whole.Memories, part.Memories...)
	whole.PanoDocs = append(whole.PanoDocs, part.PanoDocs...)
	whole.Events = append(whole.Events, part.Events...)
	whole.Triggers = append(whole.Triggers, part.Triggers...)
	whole.Workflows = append(whole.Workflows, part.Workflows...)
	whole.WorkflowSteps = append(whole.WorkflowSteps, part.WorkflowSteps...)
	whole.SkillFiles = append(whole.SkillFiles, part.SkillFiles...)
	whole.Skills = append(whole.Skills, part.Skills...)
	whole.SkillWorkspaces = append(whole.SkillWorkspaces, part.SkillWorkspaces...)
	whole.TaskBlockers = append(whole.TaskBlockers, part.TaskBlockers...)
	whole.PanoDocTasks = append(whole.PanoDocTasks, part.PanoDocTasks...)
	whole.MergedWorkspaces = append(whole.MergedWorkspaces, part.MergedWorkspaces...)
	whole.Tasks = append(whole.Tasks, part.Tasks...)
	for name, s := range part.Sections {
		if whole.Sections == nil {
			whole.Sections = map[string]entity.AccountExportSection{}
		}
		whole.Sections[name] = s
	}
}

// exportWhole is an export with its parts put together again.
func exportWhole(c AccountExportController, req entity.ExportAccountDataRequest) (*entity.AccountExport, error) {
	var whole *entity.AccountExport
	rs, err := c.ExportAccountData(context.Background(), req, func(part *entity.AccountExport) error {
		if whole == nil {
			whole = part
			return nil
		}
		joined(whole, part)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !rs.ExportedAt.Equal(whole.ExportedAt) {
		return nil, errors.New("the export and its file are of different times")
	}
	return whole, nil
}

// expectExportReads sets every read but the tasks to answer with nothing.
func expectExportReads(e *machineTelemetryEnv) {
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return([]model.AccountSetting{}, nil)
	e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return([]model.Preset{}, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return([]model.Workspace{}, nil)
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return([]model.Memory{}, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return([]model.PanoDoc{}, nil)
	expectEventReads(e, 6, nil)
	expectLinkReads(e)
}

// expectLinkReads finds no links.
func expectLinkReads(e *machineTelemetryEnv) {
	e.repo.EXPECT().ExportTaskBlockers(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
	e.repo.EXPECT().ExportPanoDocTasks(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
	e.repo.EXPECT().ListMergedWorkspaces(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
}

// expectEventReads takes the first n of an export's reads of events and
// what follows from them, and of skills, the last failing with err.
func expectEventReads(e *machineTelemetryEnv, n int, err error) {
	at := func(i int) error {
		if i == n {
			return err
		}
		return nil
	}
	e.repo.EXPECT().ListEventsByUser(gomock.Any(), testUserID).Return([]model.Event{{ID: 21, Name: "deployed", PayloadGuidelines: "g"}}, at(1))
	if n > 1 {
		e.repo.EXPECT().ExportEventTriggers(gomock.Any(), testUserID).Return([]model.EventTrigger{
			{ID: 22, EventID: 21, EmitEventID: 23, WorkspaceID: 7, Title: "T", Body: "B", Assignee: "agent", CreatedBy: "human", AllowAllCommands: true, Status: "paused"},
			{ID: 26, EventID: 21, TargetKind: "project", TargetID: 5, Title: "P"},
		}, at(2))
	}
	if n > 2 {
		e.repo.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return([]model.Workflow{
			{ID: 24, Name: "release", Description: "d", StartEventID: 21, Layout: []byte(`{"a":1}`)}, {ID: 27, Name: "torn", Layout: []byte(`{`)},
		}, at(3))
	}
	if n > 3 {
		e.repo.EXPECT().ExportWorkflowSteps(gomock.Any(), testUserID).Return([]model.WorkflowStep{{ID: 25, WorkflowID: 24, EventID: 21, WorkspaceID: 7, Title: "S", Assignee: "agent"}}, at(4))
	}
	if n > 4 {
		e.repo.EXPECT().SearchSkills(gomock.Any(), testUserID, "", base.SkillFilter{}, 0, 0).Return(nil, int64(0), at(5))
	}
	if n > 5 {
		e.repo.EXPECT().ListSkillWorkspaces(gomock.Any(), []int64{}).Return(nil, at(6))
	}
}

// expectReadsBeforeEvents are an export's of an account with nothing.
func expectReadsBeforeEvents(e *machineTelemetryEnv) {
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return(nil, nil)
}

func TestExportAccountData_GathersEverythingTheAccountOwns(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	expectLinkReads(e)
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	archived := at.Add(time.Hour)
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return([]model.AccountSetting{displayRow(`{"timeFormat":"24h"}`)}, nil)
	e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return([]model.Preset{{WorkspaceID: 0, Name: "review", Body: "Review it", CreatedAt: at}}, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return([]model.Workspace{{ID: 7, Name: "Site", Description: "d", Icon: "i", WorkingDirectory: "/w", SelfLearningLoopNote: "n", ForkOfID: 3, CreatedAt: at, ArchivedAt: &archived, InputSendDelaySeconds: 10, AllowAllCommands: true,
		NotificationSettings: []byte(`{"TaskCreated":true,"Channels":["pigeon","email"]}`)}}, nil)
	expectEventReads(e, 6, nil)
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return([]model.Memory{{WorkspaceID: 7, Name: "memory.md", Content: "# m", UpdatedAt: at}}, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return([]model.PanoDoc{{ID: 4, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: uint8(entity.PanoColorGreen), TTLDays: 30}}, nil)
	e.repo.EXPECT().ExportPanoFiles(gomock.Any(), []int64{4}).Return(nil, nil)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{
		{ID: 10, WorkspaceID: 7, ParentID: 2, Title: "Fix", Body: "b", Status: "completed", CreatedBy: "human", Assignee: "agent", CronSchedule: "", CreatedAt: at, UpdatedAt: at,
			CompletionTriggerType: 2, EventID: 21, WorkflowID: 24, WorkflowDepth: 3, TriggerID: 23},
		{ID: 11, WorkspaceID: 7, Title: "Quiet"},
	}, nil)
	e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{10, 11}).Return([]model.Message{
		{TaskID: 10, Sender: "agent", Text: "done", CreatedAt: at},
	}, nil)

	rs, err := exportWhole(e.controller, exportRequest())
	if err != nil {
		t.Fatalf("ExportAccountData returned %v", err)
	}
	if rs.Version != entity.AccountExportVersion || rs.ExportedAt.IsZero() {
		t.Errorf("version %d at %v, want version %d with a time", rs.Version, rs.ExportedAt, entity.AccountExportVersion)
	}
	if rs.Profile != (entity.AccountExportProfile{ID: testUserID, Email: "ada@example.com", Name: "Ada"}) {
		t.Errorf("profile %+v", rs.Profile)
	}
	if rs.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] != "24h" {
		t.Errorf("settings %v, want timeFormat 24h", rs.Settings)
	}
	if len(rs.Presets) != 1 || rs.Presets[0] != (entity.AccountExportPreset{Name: "review", Body: "Review it", CreatedAt: at}) {
		t.Errorf("presets %+v", rs.Presets)
	}
	if len(rs.Workspaces) != 1 || rs.Workspaces[0].ID != 7 || rs.Workspaces[0].ForkOfID != 3 || rs.Workspaces[0].ArchivedAt != &archived || rs.Workspaces[0].SelfLearningLoopNote != "n" {
		t.Errorf("workspaces %+v", rs.Workspaces)
	}
	if w := rs.Workspaces[0]; *w.ClearContextDefault || *w.InputSendDelaySeconds != 10 || *w.Notifications != (entity.AccountExportNotifications{TaskCreated: true, Email: true}) {
		t.Errorf("workspace settings %+v", w)
	}
	work := entity.AccountExportWork{EventID: 21, EmitEventID: 23, WorkspaceID: 7, Title: "T", Body: "B", Assignee: "agent", CreatedBy: "human", AllowAllCommands: true, Paused: true}
	if want := []entity.AccountExportTrigger{{ID: 22, AccountExportWork: work}, {ID: 26, AccountExportWork: entity.AccountExportWork{EventID: 21, Title: "P"}, TargetKind: "project", TargetID: 5}}; !reflect.DeepEqual(rs.Triggers, want) {
		t.Errorf("triggers %+v", rs.Triggers)
	}
	if want := []entity.AccountExportEvent{{ID: 21, Name: "deployed", PayloadGuidelines: "g"}}; !reflect.DeepEqual(rs.Events, want) {
		t.Errorf("events %+v", rs.Events)
	}
	// A layout that is no JSON would spoil the whole file.
	if want := []entity.AccountExportWorkflow{{ID: 24, Name: "release", Description: "d", StartEventID: 21, Layout: []byte(`{"a":1}`)}, {ID: 27, Name: "torn"}}; !reflect.DeepEqual(rs.Workflows, want) {
		t.Errorf("workflows %+v", rs.Workflows)
	}
	if want := []entity.AccountExportWorkflowStep{{ID: 25, WorkflowID: 24, AccountExportWork: entity.AccountExportWork{EventID: 21, WorkspaceID: 7, Title: "S", Assignee: "agent"}}}; !reflect.DeepEqual(rs.WorkflowSteps, want) {
		t.Errorf("steps %+v", rs.WorkflowSteps)
	}
	if len(rs.Memories) != 1 || rs.Memories[0] != (entity.AccountExportMemory{WorkspaceID: 7, Name: "memory.md", Content: "# m", UpdatedAt: at}) {
		t.Errorf("memories %+v", rs.Memories)
	}
	if len(rs.PanoDocs) != 1 || !reflect.DeepEqual(rs.PanoDocs[0], entity.AccountExportPanoDoc{ID: 4, Title: "Plan", Markdown: "# p", CreatedAt: at, UpdatedAt: at, Color: "green", TTLDays: 30}) {
		t.Errorf("pano docs %+v", rs.PanoDocs)
	}
	if len(rs.Tasks) != 2 {
		t.Fatalf("tasks %+v, want two", rs.Tasks)
	}
	first := rs.Tasks[0]
	if first.CompletionTriggerType != 2 || first.EventID != 21 || first.WorkflowID != 24 || first.WorkflowDepth != 3 || first.FromEventID != 23 {
		t.Errorf("the first task's links are %+v", first)
	}
	if first.ID != 10 || first.ParentID != 2 || first.Status != "completed" || first.Assignee != "agent" || len(first.Messages) != 1 || !reflect.DeepEqual(first.Messages[0], entity.AccountExportMessage{Sender: "agent", Text: "done", CreatedAt: at}) {
		t.Errorf("the first task is %+v", first)
	}
	if rs.Tasks[1].Messages == nil || len(rs.Tasks[1].Messages) != 0 {
		t.Errorf("a task with no messages has %v, want an empty list", rs.Tasks[1].Messages)
	}
	if ev := e.only(t); ev.Action != entity.ActionAccountExport || ev.UserID != testUserID || ev.ResourceType != entity.ResourceUser || ev.ResourceID != testUserID || ev.WorkspaceID != 0 || ev.Actor != entity.ActorHuman {
		t.Errorf("published %+v, want an account_export of the account by the human, with no workspace", ev)
	}
}

func TestExportAccountData_ReadsEveryPageOfTasks(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	expectExportReads(e)
	full := make([]model.Task, exportTaskPage)
	for i := range full {
		full[i] = model.Task{ID: int64(i + 1)}
	}
	gomock.InOrder(
		e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return(full, nil),
		e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(exportTaskPage), exportTaskPage).Return([]model.Task{}, nil),
	)
	e.repo.EXPECT().ExportMessages(gomock.Any(), gomock.Len(exportTaskPage)).Return([]model.Message{}, nil)

	rs, err := exportWhole(e.controller, exportRequest())
	if err != nil || len(rs.Tasks) != exportTaskPage {
		t.Fatalf("ExportAccountData returned %d tasks, %v; want %d", len(rs.Tasks), err, exportTaskPage)
	}
}

func TestExportAccountData_RefusesNoAccount(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	if _, err := exportWhole(e.controller, entity.ExportAccountDataRequest{}); err == nil {
		t.Fatal("ExportAccountData with no account succeeded")
	}
}

func TestExportAccountData_StopsAtTheFirstFailedRead(t *testing.T) {
	failed := errors.New("database unavailable")
	for _, tc := range []struct {
		name   string
		expect func(e *machineTelemetryEnv)
	}{
		{"settings", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, failed)
		}},
		{"news", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.controller.(*controller).news = &newsAsked{wantsErr: failed}
		}},
		{"presets", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, failed)
		}},
		{"workspaces", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, failed)
		}},
		{"memories", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
			e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, failed)
		}},
		{"pano docs", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
			e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, nil)
			e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return(nil, failed)
		}},
		{"pano files", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
			e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, nil)
			e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return([]model.PanoDoc{{ID: 4}}, nil)
			e.repo.EXPECT().ExportPanoFiles(gomock.Any(), []int64{4}).Return(nil, failed)
		}},
		{"events", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 1, failed) }},
		{"triggers", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 2, failed) }},
		{"workflows", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 3, failed) }},
		{"workflow steps", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 4, failed) }},
		{"skills", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 5, failed) }},
		{"where skills are on", func(e *machineTelemetryEnv) { expectReadsBeforeEvents(e); expectEventReads(e, 6, failed) }},
		{"tasks", func(e *machineTelemetryEnv) {
			expectExportReads(e)
			e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return(nil, failed)
		}},
		{"messages", func(e *machineTelemetryEnv) {
			expectExportReads(e)
			e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{{ID: 1}}, nil)
			e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{1}).Return(nil, failed)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noExportCap(t)
			e := newMachineTelemetryEnv(t)
			tc.expect(e)
			if _, err := exportWhole(e.controller, exportRequest()); !errors.Is(err, failed) {
				t.Fatalf("ExportAccountData returned %v, want the failed read's error", err)
			}
		})
	}
}

func TestExportAccountData_CountsEachDownloadAgainstTheCap(t *testing.T) {
	exportCap(t, 2)
	e := newMachineTelemetryEnv(t)
	e.idgen.EXPECT().NextID().Return(int64(77))
	var kept model.AccountExport
	e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, x model.AccountExport) error {
		kept = x
		return nil
	})
	var since time.Time
	e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).DoAndReturn(func(_ context.Context, _ base.FileOf, s time.Time) ([]time.Time, error) {
		since = s
		return []time.Time{kept.CreatedAt.Add(-time.Hour), kept.CreatedAt}, nil
	})
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{}, nil)

	if _, err := exportWhole(e.controller, exportRequest()); err != nil {
		t.Fatalf("the second download of the day returned %v", err)
	}
	if kept.ID != 77 || kept.UserID != testUserID || kept.CreatedAt.IsZero() {
		t.Errorf("kept %+v", kept)
	}
	if want := kept.CreatedAt.Add(-24 * time.Hour); !since.Equal(want) {
		t.Errorf("counted since %v, want 24 hours before the download, %v", since, want)
	}
}

func TestExportAccountData_RefusesADownloadPastTheCap(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limit   int
		earlier []time.Duration // before this download, oldest first
		retry   time.Duration   // after this download
		message string
	}{
		{"twice a day, the third", 2, []time.Duration{20 * time.Hour, time.Hour}, 4 * time.Hour, "Your data can be exported 2 times a day"},
		{"once a day, the second", 1, []time.Duration{3 * time.Hour}, 21 * time.Hour, "Your data can be exported once a day"},
		{"two at once past the cap: the slot the newer earlier one frees", 1, []time.Duration{3 * time.Hour, 2 * time.Hour}, 22 * time.Hour, "Your data can be exported once a day"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exportCap(t, tc.limit)
			e := newMachineTelemetryEnv(t)
			e.idgen.EXPECT().NextID().Return(int64(77))
			var now time.Time
			e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, x model.AccountExport) error {
				now = x.CreatedAt
				return nil
			})
			e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).DoAndReturn(func(context.Context, base.FileOf, time.Time) ([]time.Time, error) {
				times := []time.Time{}
				for _, d := range tc.earlier {
					times = append(times, now.Add(-d))
				}
				return append(times, now), nil
			})
			e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(77)).Return(nil)

			_, err := exportWhole(e.controller, exportRequest())
			var throttled *entity.AccountExportThrottled
			if !errors.As(err, &throttled) {
				t.Fatalf("returned %v, want AccountExportThrottled", err)
			}
			if throttled.Limit != tc.limit || !throttled.RetryAt.Equal(now.Add(tc.retry)) || err.Error() != tc.message {
				t.Errorf("refused with %+v %q, want limit %d, retry %v after, %q", throttled, err, tc.limit, tc.retry, tc.message)
			}
			if len(*e.events) != 0 {
				t.Errorf("a refused download published %+v", *e.events)
			}
		})
	}
}

func TestExportAccountData_ACountThatFailsIsNoDownload(t *testing.T) {
	failed := errors.New("database unavailable")
	for _, tc := range []struct {
		name   string
		expect func(e *machineTelemetryEnv)
	}{
		{"keeping it", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(failed)
		}},
		{"counting", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(nil)
			e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).Return(nil, failed)
			e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(77)).Return(nil)
		}},
		{"forgetting a refused one", func(e *machineTelemetryEnv) {
			e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(nil)
			e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).Return([]time.Time{{}, {}, {}}, nil)
			e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(77)).Return(failed)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exportCap(t, 2)
			e := newMachineTelemetryEnv(t)
			e.idgen.EXPECT().NextID().Return(int64(77))
			tc.expect(e)
			if _, err := exportWhole(e.controller, exportRequest()); !errors.Is(err, failed) {
				t.Fatalf("returned %v, want the failed write's error", err)
			}
		})
	}
}

// Who is told is the person who asked, and what is counted and named is the
// account they took.
func TestExportAccountData_TellsThePersonOfAnotherAccountsExport(t *testing.T) {
	noExportCap(t)
	const person = int64(77)
	e := newMachineTelemetryEnv(t)
	expectLinkReads(e)
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), person).Return(nil, nil)
	e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return(nil, nil)
	expectEventReads(e, 6, nil)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return(nil, nil)
	req := exportRequest()
	req.PersonID = monoflake.ID(person).String()
	if _, err := exportWhole(e.controller, req); err != nil {
		t.Fatal(err)
	}
	if ev := e.only(t); ev.UserID != testUserID || ev.ResourceID != person {
		t.Errorf("published %+v, want the account %d and the person %d", ev, testUserID, person)
	}
}

// Memories and Pano docs are read a page at a time, each after the last of the
// one before it.
func TestExportAccountData_ReadsEveryPageOfMemoriesAndDocs(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	expectLinkReads(e)
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
	memories, docs := make([]model.Memory, exportMemoryPage), make([]model.PanoDoc, exportDocPage)
	memories[exportMemoryPage-1] = model.Memory{WorkspaceID: 7, Name: "z.md"}
	docs[exportDocPage-1].ID = 9
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(memories, nil)
	e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(7), "z.md", exportMemoryPage).Return([]model.Memory{{WorkspaceID: 8}}, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return(docs, nil)
	e.repo.EXPECT().ExportPanoFiles(gomock.Any(), gomock.Len(len(docs))).Return(nil, nil)
	e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(9), exportDocPage).Return(nil, nil)
	expectEventReads(e, 6, nil)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return(nil, nil)
	rs, err := exportWhole(e.controller, exportRequest())
	if err != nil || len(rs.Memories) != exportMemoryPage+1 || len(rs.PanoDocs) != exportDocPage {
		t.Fatalf("exported %+v, %v", rs, err)
	}
}

// One export or import at a time: who waits too long is told to come
// again, and it is not one of their exports of the day.
func TestExportAccountData_WaitsForItsTurn(t *testing.T) {
	exportCap(t, 2)
	before := exportWait
	exportWait = time.Millisecond
	t.Cleanup(func() { exportWait = before })
	e := newMachineTelemetryEnv(t)
	e.idgen.EXPECT().NextID().Return(int64(77))
	e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(nil)
	e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).Return([]time.Time{{}}, nil)
	e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(77)).Return(nil)
	turns := e.controller.(*controller).bigWork
	leave, _ := turns.Take(context.Background(), 0)
	if _, err := exportWhole(e.controller, exportRequest()); !errors.Is(err, entity.ErrAccountExportBusy) {
		t.Fatalf("returned %v, want ErrAccountExportBusy", err)
	}
	leave()
	noExportCap(t)
	e.idgen.EXPECT().NextID().Return(int64(78))
	e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(nil)
	e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(78)).Return(nil)
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return(nil, nil)
	if _, err := exportWhole(e.controller, exportRequest()); err != nil {
		t.Fatal(err)
	}
	if leave, free := turns.Take(context.Background(), time.Millisecond); !free {
		t.Error("the export kept its turn")
	} else {
		leave()
	}
}

// A file that cannot be written ends the export at that part, whichever.
func TestExportAccountData_StopsWhenItCannotWrite(t *testing.T) {
	noExportCap(t)
	full := errors.New("full")
	for at := 1; ; at++ {
		e := newMachineTelemetryEnv(t)
		expectLinkReads(e)
		e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return([]model.Memory{{}}, nil).AnyTimes()
		e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return([]model.PanoDoc{{}}, nil).AnyTimes()
		e.repo.EXPECT().ExportPanoFiles(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ListEventsByUser(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ExportEventTriggers(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ExportWorkflowSteps(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().SearchSkills(gomock.Any(), testUserID, "", base.SkillFilter{}, 0, 0).Return(nil, int64(0), nil).AnyTimes()
		e.repo.EXPECT().ListSkillWorkspaces(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
		e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{{ID: 1}}, nil).AnyTimes()
		e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{1}).Return(nil, nil).AnyTimes()
		s := (&sectionRec{}).section("teams", 1)
		e.controller.(*controller).addOns.AccountData = []AccountDataSection{s}
		parts := 0
		_, err := e.controller.ExportAccountData(context.Background(), exportRequest(), func(*entity.AccountExport) error {
			if parts++; parts == at {
				return full
			}
			return nil
		})
		if parts < at {
			if err != nil || at < 10 {
				t.Fatalf("an export of %d parts: %v", parts, err)
			}
			return
		}
		if !errors.Is(err, full) || len(*e.events) != 0 {
			t.Fatalf("part %d could not be written, and the export returned %v and published %v", at, err, *e.events)
		}
	}
}

// One that fails is no export of the day, unless who asked has gone: who leaves
// each one early would never be past the cap.
func TestExportAccountData_AFailedOneIsNotCounted(t *testing.T) {
	failed := errors.New("away")
	for name, leaves := range map[string]bool{"failed": false, "left": true} {
		t.Run(name, func(t *testing.T) {
			exportCap(t, 2)
			e := newMachineTelemetryEnv(t)
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			e.idgen.EXPECT().NextID().Return(int64(77))
			e.repo.EXPECT().RecordAccountExport(gomock.Any(), gomock.Any()).Return(nil)
			e.repo.EXPECT().ListAccountExportsSince(gomock.Any(), base.FileOf{UserID: testUserID, Kind: "account"}, gomock.Any()).Return([]time.Time{{}}, nil)
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).DoAndReturn(func(context.Context, int64) ([]model.AccountSetting, error) {
				if leaves {
					leave()
				}
				return nil, failed
			})
			if !leaves {
				e.repo.EXPECT().ForgetAccountExport(gomock.Any(), int64(77)).Return(nil)
			}
			_, err := e.controller.ExportAccountData(ctx, exportRequest(), func(*entity.AccountExport) error { return nil })
			if !errors.Is(err, failed) {
				t.Errorf("returned %v", err)
			}
		})
	}
}

// linkedBucket is a bucket whose files anybody can read under a publicUrl.
func linkedBucket(t *testing.T, public string) storage.Service {
	t.Helper()
	client := s3mocks.NewMockService(gomock.NewController(t))
	client.EXPECT().PublicURL(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, namespace, key string) string {
		if public == "" {
			return ""
		}
		return public + "/" + namespace + "/" + key
	}).AnyTimes()
	return storage.NewS3Public(client, "files", "https://app.example/storage/artifacts")
}

// Each attachment of a task and a message, and each file of a doc, is listed,
// at the bucket's address when that is public, else at the server's own. One
// from before links has none.
func TestExportAccountData_ListsAttachments(t *testing.T) {
	const key = "w-00000000007/0000000000A/00000000001"
	atts := []byte(`[{"id":"00000000001","filename":"a.png","mimeType":"image/png","url":"https://files.example/files/` + key + `","size":7},{"id":"00000000002","filename":"old.txt","mimeType":"text/plain"}]`)
	for name, tc := range map[string]struct{ public, image, doc string }{
		"with a publicUrl": {"https://files.example", "https://files.example/files/" + key, "https://files.example/files/p/9"},
		"with none":        {"", "https://app.example/storage/artifacts/" + key, "https://app.example/storage/artifacts/p/9"},
	} {
		t.Run(name, func(t *testing.T) {
			noExportCap(t)
			e := newMachineTelemetryEnv(t)
			expectLinkReads(e)
			c := e.controller.(*controller)
			c.storage, c.panoStorage = linkedBucket(t, tc.public), linkedBucket(t, tc.public)
			e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ExportPresets(gomock.Any(), testUserID).Return(nil, nil)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, true).Return(nil, nil)
			e.repo.EXPECT().ExportMemories(gomock.Any(), testUserID, int64(0), "", exportMemoryPage).Return(nil, nil)
			e.repo.EXPECT().ExportPanoDocs(gomock.Any(), testUserID, gomock.Any(), int64(0), exportDocPage).Return([]model.PanoDoc{{ID: 4}, {ID: 5}}, nil)
			e.repo.EXPECT().ExportPanoFiles(gomock.Any(), []int64{4, 5}).Return([]model.PanoFile{{ID: 9, DocID: 5, Linked: true, Filename: "c.pdf", MimeType: "application/pdf", SizeBytes: 3, StorageID: "p/9"}}, nil)
			expectEventReads(e, 6, nil)
			e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{{ID: 10, Attachments: atts}, {ID: 11, Attachments: []byte("no json")}}, nil)
			e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{10, 11}).Return([]model.Message{{TaskID: 11, Attachments: atts}}, nil)
			var whole entity.AccountExport
			rs, err := c.ExportAccountData(context.Background(), exportRequest(), func(part *entity.AccountExport) error {
				joined(&whole, part)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			want := []entity.AccountExportFile{{ID: "00000000001", Name: "a.png", Type: "image/png", Size: 7, URL: tc.image}, {ID: "00000000002", Name: "old.txt", Type: "text/plain"}}
			if !reflect.DeepEqual(whole.Tasks[0].Files, want) || whole.Tasks[1].Files != nil || !reflect.DeepEqual(whole.Tasks[1].Messages[0].Files, want) {
				t.Errorf("listed %+v", whole.Tasks)
			}
			doc := []entity.AccountExportFile{{ID: "00000000009", Name: "c.pdf", Type: "application/pdf", Size: 3, URL: tc.doc, Linked: true}}
			if whole.PanoDocs[0].Files != nil || !reflect.DeepEqual(whole.PanoDocs[1].Files, doc) {
				t.Errorf("listed %+v", whole.PanoDocs)
			}
			if len(rs.Notes) != 1 || rs.Notes[0].Text != noteLinks {
				t.Errorf("noted %+v", rs.Notes)
			}
		})
	}
}

// What was merged is part of the file, so one that cannot be read fails it.
func TestExportAccountData_MergesThatCannotBeRead(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	e.repo.EXPECT().ListMergedWorkspaces(gomock.Any(), testUserID).Return(nil, errDBDown)
	x := &accountExport{c: e.controller.(*controller), uid: testUserID}
	if err := x.merged(context.Background()); !errors.Is(err, errDBDown) {
		t.Errorf("err = %v", err)
	}
}
