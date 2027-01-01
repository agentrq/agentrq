// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
)

func TestCreateWorkspace_WithOptions(t *testing.T) {
	e := newTestController(t)

	e.idgen.EXPECT().NextID().Return(int64(100))
	e.image.EXPECT().ResizeBase64("base64icon", 32, 32).Return("resized icon", nil)
	e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).Return(model.Workspace{ID: 100}, nil)

	resp, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
		UserID: testUserIDStr,
		Workspace: entity.Workspace{
			Name:                 "W",
			Icon:                 "base64icon",
			NotificationSettings: &entity.NotificationSettings{TaskCreated: true},
			SelfLearningLoopNote: "always think before acting",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Workspace.ID != 100 {
		t.Errorf("expected ID 100")
	}
}

func TestCreateWorkspace_ClearContextDefaultsToTrue(t *testing.T) {
	e := newTestController(t)

	e.idgen.EXPECT().NextID().Return(int64(100))
	var captured model.Workspace
	e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, p model.Workspace) (model.Workspace, error) {
			captured = p
			return p, nil
		},
	)

	_, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{Name: "W"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !captured.ClearContextDefault {
		t.Errorf("expected ClearContextDefault to default to true on workspace creation")
	}
}

// A workspace created without a folder gets ~/.agentrq/<id>; one given a
// folder keeps it.
func TestCreateWorkspace_DefaultWorkingDirectory(t *testing.T) {
	for _, tc := range []struct{ given, want string }{
		{"", "~/.agentrq/" + monoflake.ID(100).String()},
		{"  ", "~/.agentrq/" + monoflake.ID(100).String()},
		{"/srv/app", "/srv/app"},
	} {
		e := newTestController(t)
		e.idgen.EXPECT().NextID().Return(int64(100))
		var captured model.Workspace
		e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, p model.Workspace) (model.Workspace, error) {
				captured = p
				return p, nil
			},
		)
		if _, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
			UserID:    testUserIDStr,
			Workspace: entity.Workspace{Name: "W", WorkingDirectory: tc.given},
		}); err != nil {
			t.Fatalf("given %q: %v", tc.given, err)
		}
		if captured.WorkingDirectory != tc.want {
			t.Errorf("given %q: working directory = %q, want %q", tc.given, captured.WorkingDirectory, tc.want)
		}
	}
}

// A new workspace holds a message for 5s before sending it, unless the
// request names a delay of its own.
func TestCreateWorkspace_InputSendDelaySeconds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		requested int
		want      int
	}{
		{"unset defaults to 5s", 0, 5},
		{"explicit value is kept", 10, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)

			e.idgen.EXPECT().NextID().Return(int64(100))
			var captured model.Workspace
			e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, p model.Workspace) (model.Workspace, error) {
					captured = p
					return p, nil
				},
			)

			_, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
				UserID:    testUserIDStr,
				Workspace: entity.Workspace{Name: "W", InputSendDelaySeconds: tc.requested},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if captured.InputSendDelaySeconds != tc.want {
				t.Errorf("InputSendDelaySeconds = %d, want %d", captured.InputSendDelaySeconds, tc.want)
			}
		})
	}
}

// A workspace created without a note gets the default one, so a new
// workspace's agents keep a self-learning loop unless somebody opts out.
func TestCreateWorkspace_EmptyNoteGetsTheDefault(t *testing.T) {
	e := newTestController(t)

	e.idgen.EXPECT().NextID().Return(int64(100))
	var captured model.Workspace
	e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, p model.Workspace) (model.Workspace, error) {
			captured = p
			return p, nil
		},
	)

	_, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{Name: "W", SelfLearningLoopNote: "  \n"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.SelfLearningLoopNote != defaultWorkspaceSelfLearningLoopNote {
		t.Errorf("expected the default note, got %q", captured.SelfLearningLoopNote)
	}
}

// A note given at creation is kept as it is.
func TestCreateWorkspace_GivenNoteIsKept(t *testing.T) {
	e := newTestController(t)

	e.idgen.EXPECT().NextID().Return(int64(100))
	var captured model.Workspace
	e.repo.EXPECT().CreateWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, p model.Workspace) (model.Workspace, error) {
			captured = p
			return p, nil
		},
	)

	_, err := e.controller.CreateWorkspace(context.Background(), entity.CreateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{Name: "W", SelfLearningLoopNote: "Be concise."},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.SelfLearningLoopNote != "Be concise." {
		t.Errorf("expected the given note, got %q", captured.SelfLearningLoopNote)
	}
}

func TestDeleteWorkspace_Complex(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().CountForks(gomock.Any(), int64(1), testUserID).Return(int64(0), nil)
	e.repo.EXPECT().DeleteWorkspace(gomock.Any(), int64(1), testUserID).Return([]model.TaskAttachment{{TaskID: 2, ID: "att-1"}, {TaskID: 3, ID: "att-2"}}, nil)
	expectNobodyNames(e.repo, 2, 3)
	e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), gomock.Any()).Return(nil, nil)
	// Each attachment is filed under its own task.
	e.storage.EXPECT().Delete("w-00000000001/00000000002/att-1").Return(nil)
	// Nothing is deleted by a bare id the store cannot say is the account's.
	e.storage.EXPECT().Delete("w-00000000001/00000000003/att-2").Return(errors.New("not found"))
	// Skills belong to the account, so no skill file goes with the workspace.

	err := e.controller.DeleteWorkspace(context.Background(), entity.DeleteWorkspaceRequest{ID: 1, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGetWorkspace_Success(t *testing.T) {
	e := newTestController(t)

	ws := model.Workspace{ID: 1, UserID: testUserID, Name: "Found"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, nil)

	resp, err := e.controller.GetWorkspace(context.Background(), entity.GetWorkspaceRequest{ID: 1, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Workspace.Name != "Found" {
		t.Errorf("expected Name Found, got %s", resp.Workspace.Name)
	}
}

// The workspace's own page also reads the texts an add-on gives the
// workspace, or the parent of a fork, such as those of the team workspaces
// it is shared into; a failed read of them leaves them out, and with no
// add-on giving them none are read.
func TestGetWorkspace_TeamTexts(t *testing.T) {
	e := newTestController(t)
	var read []int64
	texts, readErr := []addon.WorkspaceText{{
		GroupID: 3, GroupName: "core", SourceID: 5, SourceName: "api", Mission: "m", SelfLearningLoopNote: "n", MissionInUse: true,
	}}, error(nil)
	e.controller.(*controller).addOns.WorkspaceTexts = func(_ context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
		read = append(read, workspaceID)
		return texts, readErr
	}
	ws := model.Workspace{ID: 1, UserID: testUserID, Name: "Fork", ForkOfID: 7}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil).Times(3)
	e.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, nil).Times(3)
	resp, err := e.controller.GetWorkspace(context.Background(), entity.GetWorkspaceRequest{ID: 1, UserID: testUserIDStr, TeamTexts: true})
	want := []entity.WorkspaceTeamText{{TeamID: 3, TeamName: "core", TeamWorkspaceID: 5, Name: "api", Mission: "m", SelfLearningLoopNote: "n", MissionInUse: true}}
	if err != nil || !reflect.DeepEqual(resp.Workspace.TeamTexts, want) || !reflect.DeepEqual(read, []int64{7}) {
		t.Errorf("the team texts read %+v (%v), of %v", resp, err, read)
	}
	texts, readErr = nil, errors.New("database unavailable")
	if resp, err := e.controller.GetWorkspace(context.Background(), entity.GetWorkspaceRequest{ID: 1, UserID: testUserIDStr, TeamTexts: true}); err != nil || resp.Workspace.Name != "Fork" || resp.Workspace.TeamTexts != nil {
		t.Errorf("a failed team texts read answered %+v (%v), want the workspace without them", resp, err)
	}
	e.controller.(*controller).addOns.WorkspaceTexts = nil
	if resp, err := e.controller.GetWorkspace(context.Background(), entity.GetWorkspaceRequest{ID: 1, UserID: testUserIDStr, TeamTexts: true}); err != nil || resp.Workspace.TeamTexts != nil || len(read) != 2 {
		t.Errorf("with no add-on giving them: %+v (%v), %d reads", resp, err, len(read))
	}
}

func TestListWorkspaces_Success(t *testing.T) {
	e := newTestController(t)

	ms := []model.Workspace{
		{ID: 1, UserID: testUserID, Name: "W1"},
		{ID: 2, UserID: testUserID, Name: "W2"},
	}
	e.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(false, nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return(ms, nil)
	e.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, nil)

	resp, err := e.controller.ListWorkspaces(context.Background(), entity.ListWorkspacesRequest{UserID: testUserIDStr, IncludeArchived: false})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Workspaces) != 2 {
		t.Errorf("expected 2 workspaces, got %d", len(resp.Workspaces))
	}
}

func TestListWorkspaces_SaysWhetherAnyIsArchived(t *testing.T) {
	archivedAt := time.Now()
	archived := model.Workspace{ID: 2, UserID: testUserID, Name: "old", ArchivedAt: &archivedAt}
	for name, tc := range map[string]struct {
		include, want bool
		listed        []model.Workspace
	}{
		"left out, some": {want: true},
		"left out, none": {want: false},
		"included, some": {include: true, listed: []model.Workspace{{ID: 1}, archived}, want: true},
		"included, none": {include: true, listed: []model.Workspace{{ID: 1}}, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, tc.include).Return(tc.listed, nil)
			if !tc.include {
				e.repo.EXPECT().HasArchivedWorkspaces(gomock.Any(), testUserID).Return(tc.want, nil)
			}
			e.repo.EXPECT().ListLiveSessionsByUser(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
			rs, err := e.controller.ListWorkspaces(context.Background(), entity.ListWorkspacesRequest{UserID: testUserIDStr, IncludeArchived: tc.include})
			if err != nil || rs.HasArchived != tc.want {
				t.Errorf("HasArchived = %v, %v; want %v", rs, err, tc.want)
			}
		})
	}
}

func TestArchiveWorkspace_Success(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.repo.EXPECT().CountForks(gomock.Any(), int64(1), testUserID).Return(int64(0), nil)
	// ArchiveWorkspace, not UpdateWorkspace: it also deletes the workspace's
	// triggers and workflow steps.
	e.repo.EXPECT().ArchiveWorkspace(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, w model.Workspace) (model.Workspace, error) {
		if w.ArchivedAt == nil {
			return model.Workspace{}, fmt.Errorf("expected ArchivedAt to be set")
		}
		return w, nil
	})

	err := e.controller.ArchiveWorkspace(context.Background(), entity.ArchiveWorkspaceRequest{ID: 1, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// An approval from before the archive is told by when the workspace was taken
// out of it: one that was not archived keeps the time it has.
func TestUnarchiveWorkspace_Success(t *testing.T) {
	now := time.Now()
	for name, archived := range map[string]*time.Time{"archived": &now, "not archived": nil} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			ws := activeWorkspace()
			ws.ArchivedAt = archived
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
			// One that was not archived is written nothing: an archive made
			// since it was read stays.
			if archived != nil {
				e.repo.EXPECT().UpdateWorkspace(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w model.Workspace, columns ...string) (model.Workspace, error) {
					if w.ArchivedAt != nil || w.UnarchivedAt == nil || w.UnarchivedAt.Before(now) || !slices.Equal(columns, []string{"ArchivedAt", "UnarchivedAt"}) {
						t.Errorf("still archived at %v, taken out at %v, writes %v", w.ArchivedAt, w.UnarchivedAt, columns)
					}
					return w, nil
				})
			}
			if err := e.controller.UnarchiveWorkspace(context.Background(), entity.UnarchiveWorkspaceRequest{ID: 1, UserID: testUserIDStr}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestUpdateWorkspace_Full(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.repo.EXPECT().UpdateWorkspaceNotifications(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, w model.Workspace, merge func(datatypes.JSON) datatypes.JSON, _ ...string) (model.Workspace, error) {
		// A switch turned since the read stays turned.
		if got := string(merge(datatypes.JSON(`{"AgentNeedsInput":true}`))); !strings.Contains(got, `"AgentNeedsInput":true`) || !strings.Contains(got, `"TaskCreated":true`) {
			t.Errorf("merged as %s", got)
		}
		w.Description = "desc"
		w.Icon = "icon"
		w.SelfLearningLoopNote = "Be mindful."
		return w, nil
	})
	e.repo.EXPECT().ListForks(gomock.Any(), int64(1), testUserID).Return(nil, nil)

	resp, err := e.controller.UpdateWorkspace(context.Background(), entity.UpdateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{ID: 1, Name: "updated", Description: "desc", AutoAllowedTools: []string{"*"}, NotificationSettings: &entity.NotificationSettings{TaskCreated: true}, AllowAllCommands: true, SelfLearningLoopNote: "Be mindful.", InputSendDelaySeconds: 10},
		// The switch it does not name is left to what is stored at the write.
		Keep: entity.KeptSettings{Notifications: entity.KeptNotifications{AgentNeedsInput: true}},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Workspace.Description != "desc" {
		t.Errorf("expected description updated")
	}
	if !resp.Workspace.AllowAllCommands {
		t.Errorf("expected AllowAllCommands to be true")
	}
	if resp.Workspace.SelfLearningLoopNote != "Be mindful." {
		t.Errorf("expected SelfLearningLoopNote to be updated")
	}
	if resp.Workspace.InputSendDelaySeconds != 10 {
		t.Errorf("expected InputSendDelaySeconds to be 10, got %d", resp.Workspace.InputSendDelaySeconds)
	}
}

func TestUpdateWorkspace_InvalidInputSendDelaySeconds_Fails(t *testing.T) {
	e := newTestController(t)

	_, err := e.controller.UpdateWorkspace(context.Background(), entity.UpdateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{ID: 1, Name: "updated", InputSendDelaySeconds: 7},
	})

	if err == nil {
		t.Fatalf("expected an error for invalid InputSendDelaySeconds")
	}
}

func TestAllowWorkspaceTool_Success(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	stored := ws
	stored.AutoAllowedTools = datatypes.JSON(`["Read","git *"]`)
	e.repo.EXPECT().AllowWorkspaceTool(gomock.Any(), int64(1), testUserID, "git *").Return(stored, nil)

	got, err := e.controller.AllowWorkspaceTool(context.Background(), entity.AllowWorkspaceToolRequest{
		WorkspaceID: 1,
		UserID:      testUserIDStr,
		Rule:        "git *",
	})
	if err != nil || !reflect.DeepEqual(got, []string{"Read", "git *"}) {
		t.Fatalf("allowed %v, %v, want the list as stored", got, err)
	}
}

func TestGetDetailedWorkspaceStats_Success(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: 1, UserID: testUserID}, nil)
	e.repo.EXPECT().GetDetailedWorkspaceStats(gomock.Any(), int64(1), gomock.Any(), gomock.Any()).Return(model.DetailedStats{
		Summary: model.StatsSummary{TasksCompleted: 10},
	}, nil)

	resp, err := e.controller.GetDetailedWorkspaceStats(context.Background(), entity.GetWorkspaceStatsRequest{ID: 1, UserID: testUserIDStr, Range: "7d"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Summary.TasksCompleted != 10 {
		t.Errorf("expected 10 tasks completed")
	}
}

// A fork has no statistics of its own: asked for, they are its parent's.
func TestStatsOfAForkAreItsParents(t *testing.T) {
	e := newTestController(t)
	ctx := context.Background()
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID, ForkOfID: 1}, nil).Times(2)
	e.repo.EXPECT().GetDetailedWorkspaceStats(gomock.Any(), int64(1), gomock.Any(), gomock.Any()).
		Return(model.DetailedStats{Summary: model.StatsSummary{Messages: 4}}, nil)
	stats, err := e.controller.GetDetailedWorkspaceStats(ctx, entity.GetWorkspaceStatsRequest{ID: 2, UserID: testUserIDStr, Range: "7d"})
	if err != nil || stats.Summary.Messages != 4 {
		t.Errorf("the statistics are %+v, %v, want the parent's", stats, err)
	}

	e.repo.EXPECT().LatestTelemetryAggregation(gomock.Any(), tasklatency.ClaimHourly).Return("2026-09-27T09", true, nil)
	e.repo.EXPECT().ListTaskLatencyRollups(gomock.Any(), tasklatency.Hour, int64(1), testUserID, gomock.Any(), gomock.Any()).
		Return([]model.TaskLatencyRollup{rollupRow(latencyHour(9), model.LatencyMetricWorked, 600)}, nil)
	e.repo.EXPECT().ListTaskLatencies(gomock.Any(), int64(1), testUserID, gomock.Any(), gomock.Any()).Return(nil, nil)
	latency, err := e.controller.GetTaskLatencyStats(ctx, latencyDayRequest(2, "max"))
	if err != nil || seconds(latency.Summary.Worked) != 600 {
		t.Errorf("the latency is %+v, %v, want the parent's", latency, err)
	}
}

func TestUpdateWorkspace_Archived_Fails(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	now := time.Now()
	ws.ArchivedAt = &now

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)

	_, err := e.controller.UpdateWorkspace(context.Background(), entity.UpdateWorkspaceRequest{
		UserID:    testUserIDStr,
		Workspace: entity.Workspace{ID: 1, Name: "new"},
	})

	if err == nil || err.Error() != "cannot update archived workspace" {
		t.Fatalf("expected archived error, got %v", err)
	}
}

func TestNormalizeWorkingDirectory_OptionalAndBlank(t *testing.T) {
	// The field is optional, and whitespace someone left behind is not a value.
	for _, in := range []string{"", "   ", "\t\n "} {
		got, err := normalizeWorkingDirectory(in)
		if err != nil {
			t.Errorf("normalizeWorkingDirectory(%q) errored: %v", in, err)
		}
		if got != "" {
			t.Errorf("normalizeWorkingDirectory(%q) = %q, want empty", in, got)
		}
	}
}

func TestNormalizeWorkingDirectory_TrimsSurroundingSpace(t *testing.T) {
	// Paths pasted from a terminal or a file manager routinely arrive padded.
	got, err := normalizeWorkingDirectory("  /Users/mt/Code/agentrq  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "/Users/mt/Code/agentrq"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNormalizeWorkingDirectory_NoLongerThanAPath(t *testing.T) {
	longest := "/" + strings.Repeat("a", workingDirectoryMaxBytes-1)
	if _, err := normalizeWorkingDirectory(longest); err != nil {
		t.Error(err)
	}
	if _, err := normalizeWorkingDirectory(longest + "a"); err == nil {
		t.Error("a longer path is taken")
	}
}

func TestNormalizeWorkingDirectory_AcceptsAbsoluteShapes(t *testing.T) {
	// The agent may run on a different platform from this server, so all three
	// shapes have to be accepted here rather than only the local one.
	for _, in := range []string{
		"/",
		"/Users/mt/Code/agentrq",
		"~",
		"~/Code/agentrq",
		`C:\Users\mt\Code`,
		"C:/Users/mt/Code",
		`\\server\share\code`,
	} {
		got, err := normalizeWorkingDirectory(in)
		if err != nil {
			t.Errorf("normalizeWorkingDirectory(%q) errored: %v", in, err)
		}
		if got != in {
			t.Errorf("normalizeWorkingDirectory(%q) = %q, want it unchanged", in, got)
		}
	}
}

func TestNormalizeWorkingDirectory_RejectsRelativePaths(t *testing.T) {
	// A relative path means whatever directory the agent's shell started in,
	// which looks like it works and then quietly does something else.
	for _, in := range []string{"Code/agentrq", "./agentrq", "../agentrq", "agentrq", "~agentrq", "C:", "C:x"} {
		if _, err := normalizeWorkingDirectory(in); err == nil {
			t.Errorf("normalizeWorkingDirectory(%q) was accepted, want rejected", in)
		}
	}
}

func TestNormalizeWorkingDirectory_RejectsControlCharacters(t *testing.T) {
	// A newline is an injection anywhere this value is echoed into a line-based
	// format, and no filesystem accepts one in a path.
	for _, in := range []string{"/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b", "/tmp/a\x7fb", "/tmp/a\tb"} {
		if _, err := normalizeWorkingDirectory(in); err == nil {
			t.Errorf("normalizeWorkingDirectory(%q) was accepted, want rejected", in)
		}
	}
}

func TestNormalizeWorkingDirectory_AllowsNonASCIINames(t *testing.T) {
	// Rejecting control characters must not also reject perfectly ordinary
	// directory names in other scripts.
	in := "/Users/mt/Documents/プロジェクト"
	got, err := normalizeWorkingDirectory(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != in {
		t.Errorf("got %q, want %q", got, in)
	}
}

func TestIsDriveLetter(t *testing.T) {
	for _, b := range []byte{'a', 'z', 'A', 'Z'} {
		if !isDriveLetter(b) {
			t.Errorf("isDriveLetter(%q) = false, want true", b)
		}
	}
	for _, b := range []byte{'0', '/', ':', '-'} {
		if isDriveLetter(b) {
			t.Errorf("isDriveLetter(%q) = true, want false", b)
		}
	}
}

// An object is looked up as the person's own.
func TestHasObject(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().HasObject(gomock.Any(), addon.ObjectMachine, int64(9), testUserID, gomock.Any()).Return(true, nil)
	if ok, err := e.controller.HasObject(t.Context(), addon.ObjectMachine, 9, testUserIDStr); !ok || err != nil {
		t.Errorf("answered %v, %v", ok, err)
	}
}
