// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_storage "github.com/agentrq/agentrq/backend/internal/service/mocks/storage"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/internal/service/taskinstruction"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

func TestWorkspaceServer_Metadata(t *testing.T) {
	ps := &WorkspaceServer{
		name:        "old name",
		icon:        "old icon",
		description: "old desc",
	}

	// UpdateMetadata
	ps.UpdateMetadata("new name", "new desc", "new icon")
	if ps.name != "new name" || ps.icon != "new icon" || ps.description != "new desc" {
		t.Errorf("Metadata not updated correctly: name=%s, description=%s, icon=%s", ps.name, ps.description, ps.icon)
	}

	// UpdateArchivedAt
	now := time.Now()
	ps.UpdateArchivedAt(&now)
	if ps.archivedAt == nil || !ps.archivedAt.Equal(now) {
		t.Error("ArchivedAt not updated correctly")
	}

	ps.UpdateArchivedAt(nil)
	if ps.archivedAt != nil {
		t.Error("ArchivedAt should be nil")
	}

	// UpdateAutoAllowedTools
	ps.UpdateAutoAllowedTools([]string{"tool1", "tool2"})
	ps.autoAllowedToolsMu.RLock()
	tools := ps.autoAllowedTools
	ps.autoAllowedToolsMu.RUnlock()
	if len(tools) != 2 || tools[0] != "tool1" || tools[1] != "tool2" {
		t.Errorf("AutoAllowedTools not updated correctly: %v", tools)
	}
}

func TestWorkspaceServer_AgentConnected(t *testing.T) {
	ps := &WorkspaceServer{}
	if ps.IsAgentConnected() {
		t.Error("expected initially not connected")
	}
	ps.agentConnections.Store(1)
	if !ps.IsAgentConnected() {
		t.Error("expected connected")
	}
	ps.agentConnections.Store(0)
	if ps.IsAgentConnected() {
		t.Error("expected disconnected")
	}
}

func TestWorkspaceServer_HandleGetWorkspace(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		name:        "My Workspace",
		description: "My Description",
		pubsub:      mockPS,
		listTasks: func(ctx context.Context, _ ListTasksFilter) ([]entity.Task, error) {
			return []entity.Task{
				{Status: "ongoing"},
				{Status: "completed"},
			}, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	res, _, err := ps.handleGetWorkspace(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "Workspace: My Workspace") || !contains(text, "Ongoing: 1") || !contains(text, "Completed: 1") {
		t.Errorf("unexpected content: %s", text)
	}

	// The mission it answers is the one read for its agent now: a team's.
	ps.SetWorkspaceMission(func(context.Context) string { return "The team's mission." })
	res, _, _ = ps.handleGetWorkspace(context.Background(), nil, nil)
	if text := res.Content[0].(*mcp.TextContent).Text; !contains(text, "Description: The team's mission.\n") {
		t.Errorf("with a mission func, workspace get answered %s", text)
	}
	// None in use leaves the server's own description.
	ps.SetWorkspaceMission(func(context.Context) string { return "" })
	res, _, _ = ps.handleGetWorkspace(context.Background(), nil, nil)
	if text := res.Content[0].(*mcp.TextContent).Text; !contains(text, "Description: My Description\n") {
		t.Errorf("with no team mission, workspace get answered %s", text)
	}

	// Error case: listTasks fails
	ps.listTasks = func(ctx context.Context, _ ListTasksFilter) ([]entity.Task, error) {
		return nil, fmt.Errorf("database unavailable")
	}
	res, _, _ = ps.handleGetWorkspace(context.Background(), nil, nil)
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "database unavailable") {
		t.Errorf("expected error, got: %v", res)
	}
}

func TestWorkspaceServer_HandleGetAttachment(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockStor := mock_storage.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		storage:     mockStor,
		getTask: func(ctx context.Context, taskID int64) (entity.Task, error) {
			if taskID == 42 {
				return entity.Task{
					ID:          42,
					Attachments: storedAttachments(`[{"id":"att-1","filename":"test.txt"}]`),
				}, nil
			}
			return entity.Task{}, fmt.Errorf("task not found")
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	// Filed under the workspace and the task.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-1")).Return([]byte("content"), nil)

	params := GetAttachmentParams{AttachmentID: "att-1", TaskID: monoflake.ID(42).String()}
	res, _, err := ps.handleGetAttachment(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}

	// An attachment with no link comes back as content, with its name.
	text := res.Content[0].(*mcp.TextContent).Text
	if text != `{"filename":"test.txt","mimeType":"","data":"`+base64.StdEncoding.EncodeToString([]byte("content"))+`"}` {
		t.Errorf("got %s", text)
	}

	// A file gone from both places it could be is an error.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-1")).Return(nil, errors.New("attachment not found"))
	mockStor.EXPECT().LoadRaw("att-1").Return(nil, errors.New("attachment not found"))
	res, _, _ = ps.handleGetAttachment(context.Background(), nil, params)
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "retention") {
		t.Errorf("missing file: %+v", res)
	}
}

func TestWorkspaceServer_HandleCreateTask(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		idgen:       mockIdgen,
		bus:         eventbus.New(),
		createTask: func(ctx context.Context, task entity.Task) (entity.Task, error) {
			task.ID = 123
			return task, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(123))

	params := CreateTaskParams{
		Title: "New Task",
		Body:  "Task Body",
	}
	res, _, err := ps.handleCreateTask(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "task created with id=") || !contains(text, monoflake.ID(123).String()) {
		t.Errorf("unexpected content: %s", text)
	}
}

// An assignee that is neither agent nor human is refused before anything is
// stored, with the fields create takes and its example, so one retry gets it
// right. The supervisor once filed a report for the human that landed on
// itself, the default; the refusal names that default.
func TestWorkspaceServer_HandleCreateTask_RefusesAnUnknownAssignee(t *testing.T) {
	ps := &WorkspaceServer{
		createTask: func(context.Context, entity.Task) (entity.Task, error) {
			t.Fatal("an unknown assignee reached the store")
			return entity.Task{}, nil
		},
	}
	res, _, err := ps.handleCreateTask(context.Background(), nil, CreateTaskParams{Title: "Tool error", Body: "reply failed", Assignee: "me"})
	if err != nil || !res.IsError {
		t.Fatalf("want a refusal, got %+v, %v", res, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{`assignee is agent, the default, or human, not "me"`, "create takes {title, body, assignee?", `"assignee": "human"`} {
		if !contains(text, want) {
			t.Errorf("refusal %q lacks %q", text, want)
		}
	}
}

func TestWorkspaceServer_TaskActionUsage_NoSuchAction(t *testing.T) {
	if u := (&WorkspaceServer{}).taskActionUsage("nope"); u != "" {
		t.Errorf("usage of an action the task tool lacks = %q, want none", u)
	}
}

// The create callback's CRUD event is what the central forwarder turns into
// task.created. Publishing one here as well put the task on the stream twice
// more, and the browser toasted each one.
func TestWorkspaceServer_HandleCreateTask_LeavesTaskCreatedToTheForwarder(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPS := mock_pubsub.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockIdgen.EXPECT().NextID().Return(int64(123))

	const workspaceID int64 = 100
	bus := eventbus.New()
	sub := bus.Subscribe(workspaceID, "")
	t.Cleanup(func() { bus.Unsubscribe(workspaceID, "", sub) })

	ps := &WorkspaceServer{
		workspaceID: workspaceID,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		idgen:       mockIdgen,
		bus:         bus,
		createTask: func(ctx context.Context, task entity.Task) (entity.Task, error) {
			task.ID = 123
			return task, nil
		},
	}

	res, _, err := ps.handleCreateTask(context.Background(), nil, CreateTaskParams{Title: "Rotate the API keys", Body: "Before Friday."})
	if err != nil || res.IsError {
		t.Fatalf("handleCreateTask: err=%v res=%v", err, res)
	}
	noMoreEvents(t, sub)
}

func TestWorkspaceServer_HandleUpdateTaskStatus(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		bus:         eventbus.New(),
		updateStatus: func(ctx context.Context, taskID int64, status string) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: status}, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	taskIDStr := monoflake.ID(42).String()
	params := UpdateTaskStatusParams{
		TaskID: taskIDStr,
		Status: "completed",
	}
	res, _, err := ps.handleUpdateTaskStatus(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "updated to status=completed") {
		t.Errorf("unexpected content: %s", text)
	}
}

func TestWorkspaceServer_HandleReply(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	var got []entity.Attachment
	var gotMetadata any
	mockPS := mock_pubsub.NewMockService(ctrl)
	ids := mock_idgen.NewMockService(ctrl)
	store, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		idgen:       ids,
		storage:     store,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			got, gotMetadata = attachments, metadata
			return 1, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	ids.EXPECT().NextID().Return(int64(900))
	ids.EXPECT().NextID().Return(int64(901))

	params := ReplyParams{
		TaskID: monoflake.ID(42).String(),
		Text:   "hello",
		Attachments: []AttachmentParam{
			{ID: "a", Filename: "f.txt", MimeType: "text/plain", Data: "aGk="},
			{ID: "b", Filename: "n.md", MimeType: "text/markdown", TextContent: "# hi"},
		},
	}
	res, _, err := ps.handleReply(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}
	// The server saves the files, under ids of its own, before posting.
	want := []entity.Attachment{
		{ID: monoflake.ID(900).String(), Filename: "f.txt", MimeType: "text/plain"},
		{ID: monoflake.ID(901).String(), Filename: "n.md", MimeType: "text/markdown"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reply got attachments %#v", got)
	}
	if gotMetadata != nil {
		t.Errorf("a reply without ui has metadata %#v", gotMetadata)
	}
	// Plain text is stored as if it had come in base64.
	if b, err := storage.LoadAttachment(store, 100, 42, monoflake.ID(901).String()); err != nil || string(b) != "# hi" {
		t.Errorf("stored text = %q, %v", b, err)
	}
}

func TestWorkspaceServer_HandleGetTask_IncludeConversation(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		getTask: func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{
				ID: 42,
				Messages: storedMessages([]model.Message{
					{ID: 1001, Sender: "human", Text: "hi"},
					{ID: 1002, Sender: "agent", Text: "hello"},
				}),
			}, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	params := GetTaskParams{
		TaskID:              monoflake.ID(42).String(),
		IncludeConversation: true,
		Limit:               1,
		Cursor:              0,
	}
	res, _, err := ps.handleGetTask(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, `"total":2`) || !contains(text, `"text":"hi"`) {
		t.Errorf("unexpected content: %s", text)
	}
}

func TestWorkspaceServer_HandleGetTask_FiltersPermissionRequests(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		getTask: func(ctx context.Context, taskID int64) (entity.Task, error) {
			return entity.Task{
				ID: 42,
				Messages: storedMessages([]model.Message{
					{ID: 1001, Sender: "human", Text: "please run the tests"},
					{ID: 1002, Sender: "agent", Text: "Permission requested for bash: run tests", Metadata: []byte(`{"type":"permission_request","request_id":"req-1","tool_name":"bash","status":"allow"}`)},
					{ID: 1003, Sender: "agent", Text: "tests passed"},
				}),
			}, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	params := GetTaskParams{
		TaskID:              monoflake.ID(42).String(),
		IncludeConversation: true,
		Limit:               10,
		Cursor:              0,
	}
	res, _, err := ps.handleGetTask(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}

	text := res.Content[0].(*mcp.TextContent).Text
	// Should only see 2 messages (the permission_request one is filtered)
	if !contains(text, `"total":2`) {
		t.Errorf("expected total=2 (permission_request filtered), got: %s", text)
	}
	if contains(text, "permission_request") || contains(text, "Permission requested") {
		t.Errorf("expected permission_request messages to be filtered out, got: %s", text)
	}
	if !contains(text, "please run the tests") || !contains(text, "tests passed") {
		t.Errorf("expected regular messages to remain, got: %s", text)
	}
}

func TestWorkspaceServer_HandleCreateTask_Errors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	now := time.Now()
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		archivedAt:  &now,
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	// Case 1: Archived workspace
	res, _, _ := ps.handleCreateTask(context.Background(), nil, CreateTaskParams{Title: "T", Body: "B"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "archived") {
		t.Errorf("expected archived error, got: %v", res)
	}

	// Case 2: Missing title
	ps.archivedAt = nil
	res, _, _ = ps.handleCreateTask(context.Background(), nil, CreateTaskParams{Body: "B"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "title is required") {
		t.Errorf("expected missing title error, got: %v", res)
	}
}

func TestWorkspaceServer_HandleUpdateTaskStatus_Errors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	now := time.Now()
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		archivedAt:  &now,
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	// Case 1: Archived workspace
	res, _, _ := ps.handleUpdateTaskStatus(context.Background(), nil, UpdateTaskStatusParams{TaskID: monoflake.ID(42).String(), Status: "ongoing"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "archived") {
		t.Errorf("expected archived error, got: %v", res)
	}

	// Case 2: Missing taskId
	ps.archivedAt = nil
	res, _, _ = ps.handleUpdateTaskStatus(context.Background(), nil, UpdateTaskStatusParams{Status: "ongoing"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "taskId is required") {
		t.Errorf("expected missing taskId error, got: %v", res)
	}
}

func TestWorkspaceServer_HandleGetAttachment_Errors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	res, _, _ := ps.handleGetAttachment(context.Background(), nil, GetAttachmentParams{})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "attachmentId is required") {
		t.Errorf("expected missing attachmentId error, got: %v", res)
	}

	res, _, _ = ps.handleGetAttachment(context.Background(), nil, GetAttachmentParams{AttachmentID: "att-1"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "taskId is required") {
		t.Errorf("expected missing taskId error, got: %v", res)
	}
}

func TestWorkspaceServer_HandleReply_Errors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	now := time.Now()
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		archivedAt:  &now,
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	// Case 1: Archived
	res, _, _ := ps.handleReply(context.Background(), nil, ReplyParams{TaskID: "1", Text: "hi"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "archived") {
		t.Errorf("expected archived error, got: %v", res)
	}

	// Case 2: Missing content
	ps.archivedAt = nil
	res, _, _ = ps.handleReply(context.Background(), nil, ReplyParams{TaskID: "1"})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "required") {
		t.Errorf("expected missing content error, got: %v", res)
	}
}

func TestWorkspaceServer_HandleCreateTask_WithCronSchedule(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)

	var capturedTask entity.Task
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		idgen:       mockIdgen,
		bus:         eventbus.New(),
		createTask: func(ctx context.Context, task entity.Task) (entity.Task, error) {
			capturedTask = task
			task.ID = 456
			return task, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(456))

	params := CreateTaskParams{
		Title:        "Daily Report",
		Body:         "Generate daily report",
		CronSchedule: "0 9 * * *",
	}
	res, _, err := ps.handleCreateTask(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}

	if capturedTask.Status != "cron" {
		t.Errorf("expected status=cron, got: %s", capturedTask.Status)
	}
	if capturedTask.CronSchedule != "0 9 * * *" {
		t.Errorf("expected cron_schedule='0 9 * * *', got: %s", capturedTask.CronSchedule)
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "task created with id=") {
		t.Errorf("unexpected content: %s", text)
	}
}

func TestWorkspaceServer_HandleCreateTask_InvalidCron(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		idgen:       mockIdgen,
		bus:         eventbus.New(),
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	cases := []struct {
		name     string
		schedule string
		errFrag  string
	}{
		{
			name:     "every minute wildcard",
			schedule: "* * * * *",
			errFrag:  "granularity too fine",
		},
		{
			name:     "every 5 minutes step",
			schedule: "*/5 * * * *",
			errFrag:  "granularity too fine",
		},
		{
			name:     "comma list minutes",
			schedule: "0,30 * * * *",
			errFrag:  "granularity too fine",
		},
		{
			name:     "minute range",
			schedule: "0-30 * * * *",
			errFrag:  "granularity too fine",
		},
		{
			name:     "invalid syntax",
			schedule: "not-a-cron",
			errFrag:  "cron schedule must have exactly 5 fields",
		},
		{
			name:     "minute out of range",
			schedule: "60 * * * *",
			errFrag:  "minute field must be a valid integer",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := CreateTaskParams{
				Title:        "Test",
				Body:         "Body",
				CronSchedule: tc.schedule,
			}
			res, _, err := ps.handleCreateTask(context.Background(), nil, params)
			if err != nil {
				t.Fatalf("unexpected Go error: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected error result for schedule %q", tc.schedule)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			if !contains(text, tc.errFrag) {
				t.Errorf("expected error containing %q, got: %s", tc.errFrag, text)
			}
		})
	}
}

func TestWorkspaceServer_UsesSharedCronGranularityValidation(t *testing.T) {
	validCases := []string{
		"0 * * * *",    // every hour at :00
		"30 * * * *",   // every hour at :30
		"0 9 * * *",    // daily at 9am
		"0 9 * * 1",    // weekly Monday at 9am
		"0 9 1 * *",    // monthly on the 1st at 9am
		"59 23 * * *",  // daily at 23:59
		"0 */2 * * *",  // every 2 hours at :00
		"30 9 * * 1-5", // weekdays at 9:30
		// One-time tasks (fixed dom+month): minute-precision is allowed
		"30 14 25 4 *",  // one-time: April 25 at 14:30
		"5 9 1 1 *",     // one-time: Jan 1 at 09:05
		"59 23 31 12 *", // one-time: Dec 31 at 23:59
		"1 0 15 6 *",    // one-time: June 15 at 00:01
	}

	for _, s := range validCases {
		if err := schedule.ValidateCronGranularity(s); err != nil {
			t.Errorf("expected valid for %q, got error: %v", s, err)
		}
	}

	invalidCases := []struct {
		schedule string
		errFrag  string
	}{
		{"* * * * *", "granularity too fine"},
		{"*/5 * * * *", "granularity too fine"},
		{"*/1 * * * *", "granularity too fine"},
		{"0,30 * * * *", "granularity too fine"},
		{"0-5 * * * *", "granularity too fine"},
		{"60 * * * *", "must be a valid integer"},
		{"-1 * * * *", "granularity too fine"}, // "-" in minute field caught as range-like
		{"abc * * * *", "must be a valid integer"},
		{"not a cron at all", "must be a valid integer"}, // 5 tokens; "not" fails Atoi
	}

	for _, tc := range invalidCases {
		if err := schedule.ValidateCronGranularity(tc.schedule); err == nil {
			t.Errorf("expected error for %q, got nil", tc.schedule)
		} else if !contains(err.Error(), tc.errFrag) {
			t.Errorf("expected error containing %q for %q, got: %v", tc.errFrag, tc.schedule, err)
		}
	}
}

func TestWorkspaceServer_HandleGetTask_NextTask(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	// Case 1: Success
	ps.getNextTask = func(ctx context.Context) (entity.Task, error) {
		return entity.Task{
			ID:    42,
			Title: "Test Task",
			Body:  "Test Body",
		}, nil
	}

	res, _, err := ps.handleGetTask(context.Background(), nil, GetTaskParams{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "Next assigned task:") || !contains(text, "ID: "+monoflake.ID(42).String()) || contains(text, "Title:") {
		t.Errorf("unexpected content: %s", text)
	}
	if !contains(text, taskinstruction.Start(monoflake.ID(42).String())+"\nDetails: Test Body") {
		t.Errorf("expected the steps to start the task before its body: %s", text)
	}

	// Case 1b: Success with attachments
	ps.getNextTask = func(ctx context.Context) (entity.Task, error) {
		return entity.Task{
			ID:          43,
			Title:       "Task with Attachments",
			Body:        "Body",
			Attachments: storedAttachments(`[{"id":"att-1","filename":"file.txt"},{"id":"att-2","filename":"s3.png","url":"https://cdn/attachments/att-2"}]`),
		}, nil
	}
	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{})
	text = res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "id=att-1 name=file.txt type=\n") || !contains(text, "id=att-2 name=s3.png type= url=https://cdn/attachments/att-2") {
		t.Errorf("expected attachments, with a link only where there is one, got: %s", text)
	}

	// Case 2: Not Found
	ps.getNextTask = func(ctx context.Context) (entity.Task, error) {
		return entity.Task{}, entity.ErrNotFound
	}
	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{})
	if res.IsError {
		t.Fatal("expected no error result for NotFound")
	}
	text = res.Content[0].(*mcp.TextContent).Text
	if text != "no pending tasks exist" {
		t.Errorf("expected 'no pending tasks exist', got: %s", text)
	}

	// Case 3: Error
	ps.getNextTask = func(ctx context.Context) (entity.Task, error) {
		return entity.Task{}, fmt.Errorf("database unavailable")
	}
	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "database unavailable") {
		t.Errorf("expected error result, got: %v", res)
	}
}

func TestWorkspaceServer_HandleGetTask_ByID(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		userID:      monoflake.ID(15264777).String(),
		pubsub:      mockPS,
		getTask: func(ctx context.Context, taskID int64) (entity.Task, error) {
			if taskID != 42 {
				return entity.Task{}, fmt.Errorf("unexpected task id %d", taskID)
			}
			return entity.Task{
				ID:     42,
				Title:  "Specific Task",
				Body:   "Specific Body",
				Status: "ongoing",
				Messages: storedMessages([]model.Message{
					{ID: 1001, Sender: "human", Text: "hi",
						Attachments: []byte(`[{"id":"att-1","filename":"a.png","mimeType":"image/png","url":"https://cdn/attachments/att-1"}]`)},
				}),
			}, nil
		},
	}

	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	// Case 1: fetch by id, no conversation
	res, _, err := ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: monoflake.ID(42).String()})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatal("expected no error")
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, "Task details:") || contains(text, "Title:") || !contains(text, "Status: ongoing") {
		t.Errorf("unexpected content: %s", text)
	}
	if contains(text, "Conversation:") {
		t.Errorf("did not expect conversation without includeConversation: %s", text)
	}
	if contains(text, "Before anything else:") {
		t.Errorf("a task fetched by its ID is not handed over, so it carries no steps to start it: %s", text)
	}

	// Case 2: fetch by id, with conversation
	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: monoflake.ID(42).String(), IncludeConversation: true})
	text = res.Content[0].(*mcp.TextContent).Text
	if !contains(text, `"url":"https://cdn/attachments/att-1"`) {
		t.Errorf("expected the attachment's link in the conversation: %s", text)
	}
	if !contains(text, "Conversation:") || !contains(text, `"text":"hi"`) || !contains(text, `"total":1`) {
		t.Errorf("expected conversation in content: %s", text)
	}

	// Case 3: lookup failure surfaces as an error result
	res, _, _ = ps.handleGetTask(context.Background(), nil, GetTaskParams{TaskID: monoflake.ID(99).String()})
	if !res.IsError || !contains(res.Content[0].(*mcp.TextContent).Text, "failed to get task") {
		t.Errorf("expected get task error, got: %v", res)
	}
}

func contains(s, substr string) bool {
	return strings.Contains(s, substr)
}

// TestWorkspaceServer_PersistToolCall_AutoAllowed locks in that auto-allowed
// tool calls (both workspace-level pattern matches and task-level
// AllowAllCommands/"YOLO") are actually written to tool call history via
// persistToolCall, which notificationMiddleware and HandleCustomNotification
// call with status="auto_allowed" for those two cases (see server.go).
func TestWorkspaceServer_PersistToolCall_AutoAllowed(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockIdgen.EXPECT().NextID().Return(int64(555))

	var recorded entity.ToolCall
	ps := &WorkspaceServer{
		workspaceID: 100,
		idgen:       mockIdgen,
		recordToolCall: func(ctx context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
			recorded = tc
			tc.ID = 999
			return tc, nil
		},
	}

	params := agentlink.PermissionRequest{
		RequestID:    "req-1",
		ToolName:     "Bash",
		Description:  "run tests",
		InputPreview: `{"command":"go test ./..."}`,
	}

	gotID := ps.persistToolCall(context.Background(), 42, params, "auto_allowed")

	if gotID != 999 {
		t.Errorf("expected returned ID 999, got %d", gotID)
	}
	if recorded.ID != 555 {
		t.Errorf("expected generated ID 555, got %d", recorded.ID)
	}
	if recorded.TaskID != 42 {
		t.Errorf("expected task ID 42, got %d", recorded.TaskID)
	}
	if recorded.WorkspaceID != 100 {
		t.Errorf("expected workspace ID 100, got %d", recorded.WorkspaceID)
	}
	if recorded.ToolName != "Bash" {
		t.Errorf("expected tool name Bash, got %s", recorded.ToolName)
	}
	if recorded.Status != "auto_allowed" {
		t.Errorf("expected status auto_allowed, got %s", recorded.Status)
	}
}

func TestWorkspaceServer_PersistToolCall_NoRecordFunc(t *testing.T) {
	ps := &WorkspaceServer{}
	gotID := ps.persistToolCall(context.Background(), 42, agentlink.PermissionRequest{ToolName: "Bash"}, "auto_allowed")
	if gotID != 0 {
		t.Errorf("expected 0 when recordToolCall is nil, got %d", gotID)
	}
}

func TestWorkspaceServer_PersistToolCall_RecordError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockIdgen.EXPECT().NextID().Return(int64(1))

	ps := &WorkspaceServer{
		idgen: mockIdgen,
		recordToolCall: func(ctx context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
			return entity.ToolCall{}, fmt.Errorf("database unavailable")
		},
	}

	gotID := ps.persistToolCall(context.Background(), 42, agentlink.PermissionRequest{ToolName: "Bash"}, "auto_allowed")
	if gotID != 0 {
		t.Errorf("expected 0 on record error, got %d", gotID)
	}
}

func TestValidateElicitRequestedSchema(t *testing.T) {
	tests := []struct {
		name    string
		schema  map[string]any
		wantErr bool
	}{
		{
			name: "valid flat schema",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string"},
					"age":  map[string]any{"type": "integer"},
				},
			},
			wantErr: false,
		},
		{
			name:    "missing type",
			schema:  map[string]any{"properties": map[string]any{"name": map[string]any{"type": "string"}}},
			wantErr: true,
		},
		{
			name:    "wrong type",
			schema:  map[string]any{"type": "array", "properties": map[string]any{"name": map[string]any{"type": "string"}}},
			wantErr: true,
		},
		{
			name:    "missing properties",
			schema:  map[string]any{"type": "object"},
			wantErr: true,
		},
		{
			name:    "empty properties",
			schema:  map[string]any{"type": "object", "properties": map[string]any{}},
			wantErr: true,
		},
		{
			name: "property not an object",
			schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"name": "not-an-object"},
			},
			wantErr: true,
		},
		{
			name: "nested object property rejected",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"address": map[string]any{"type": "object"},
				},
			},
			wantErr: true,
		},
		{
			name: "missing property type",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{},
				},
			},
			wantErr: true,
		},
		{
			name: "array of primitives (multi-select) is valid",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tags": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "array without items rejected",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tags": map[string]any{"type": "array"},
				},
			},
			wantErr: true,
		},
		{
			name: "array of non-primitive items rejected",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tags": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "object"},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "oneOf enum with const options is valid",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"priority": map[string]any{
						"oneOf": []any{
							map[string]any{"const": "low", "title": "Low"},
							map[string]any{"const": "high", "title": "High"},
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "anyOf enum with const options is valid",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"priority": map[string]any{
						"anyOf": []any{
							map[string]any{"const": "low"},
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "oneOf not an array rejected",
			schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"priority": map[string]any{"oneOf": "not-an-array"}},
			},
			wantErr: true,
		},
		{
			name: "oneOf empty array rejected",
			schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"priority": map[string]any{"oneOf": []any{}}},
			},
			wantErr: true,
		},
		{
			name: "oneOf option not an object rejected",
			schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"priority": map[string]any{"oneOf": []any{"low"}}},
			},
			wantErr: true,
		},
		{
			name: "oneOf option missing const rejected",
			schema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"priority": map[string]any{"oneOf": []any{map[string]any{"title": "Low"}}}},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateElicitRequestedSchema(tt.schema)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateElicitRequestedSchema() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestWorkspaceServer_HandleElicit_MissingRequiredFields(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	mockPS := mock_pubsub.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	ps := &WorkspaceServer{pubsub: mockPS}

	tests := []struct {
		name   string
		params ElicitParams
	}{
		{"missing taskId", ElicitParams{Message: "q?", Mode: "url", URL: "https://example.com"}},
		{"missing message", ElicitParams{TaskID: monoflake.ID(1).String(), Mode: "url", URL: "https://example.com"}},
		{"missing mode", ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?"}},
		{"form without schema", ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?", Mode: "form"}},
		{"form with invalid schema", ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?", Mode: "form", RequestedSchema: map[string]any{"type": "array"}}},
		{"url without url", ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?", Mode: "url"}},
		{"invalid taskId format", ElicitParams{TaskID: "0", Message: "q?", Mode: "url", URL: "https://example.com"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, _, err := ps.handleElicit(context.Background(), nil, tt.params)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !res.IsError {
				t.Fatal("expected IsError=true")
			}
		})
	}
}

func TestWorkspaceServer_HandleElicit_FormAccept(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(123))

	var gotMetadata, gotUpdatedMetadata any
	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			gotMetadata = metadata
			return 999, nil
		},
		updateMessageMetadata: func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
			gotUpdatedMetadata = metadata
			return nil
		},
	}

	params := ElicitParams{
		TaskID:  monoflake.ID(1).String(),
		Message: "What's your name?",
		Mode:    "form",
		RequestedSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"name": map[string]any{"type": "string"}},
		},
		TimeoutSeconds: 60,
	}

	requestID := monoflake.ID(123).String()
	go func() {
		time.Sleep(20 * time.Millisecond)
		if err := ps.RespondToElicitation(requestID, "accept", map[string]any{"name": "Alice"}); err != nil {
			t.Errorf("RespondToElicitation failed: %v", err)
		}
	}()

	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, `"action":"accept"`) || !contains(text, `"Alice"`) {
		t.Errorf("unexpected content: %s", text)
	}

	meta, ok := gotMetadata.(map[string]any)
	if !ok {
		t.Fatalf("expected map metadata, got %T", gotMetadata)
	}
	if meta["type"] != "elicitation_request" || meta["mode"] != "form" || meta["status"] != "pending" {
		t.Errorf("unexpected metadata: %+v", meta)
	}
	expiresAt, err := time.Parse(time.RFC3339, fmt.Sprint(meta["expiresAt"]))
	if err != nil || expiresAt.Before(time.Now().Add(50*time.Second)) || expiresAt.After(time.Now().Add(61*time.Second)) {
		t.Errorf("expected expiresAt about 60s from now, got %v", meta["expiresAt"])
	}

	// The resolved message's metadata must carry the submitted answer too, not
	// just the resolved status — otherwise the answer is lost once resolved.
	updatedMeta, ok := gotUpdatedMetadata.(map[string]any)
	if !ok {
		t.Fatalf("expected map metadata update, got %T", gotUpdatedMetadata)
	}
	if updatedMeta["status"] != "accept" {
		t.Errorf("expected status=accept in metadata update, got %+v", updatedMeta)
	}
	content, ok := updatedMeta["content"].(map[string]any)
	if !ok || content["name"] != "Alice" {
		t.Errorf("expected content={name: Alice} in metadata update, got %+v", updatedMeta)
	}

	// The channel should have been cleaned up after the handler returned.
	ps.elicitationsMu.Lock()
	_, stillPending := ps.elicitations[requestID]
	ps.elicitationsMu.Unlock()
	if stillPending {
		t.Error("expected elicitation entry to be removed after completion")
	}
}

func TestWorkspaceServer_HandleElicit_URLDecline(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(456))

	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 111, nil
		},
		updateMessageMetadata: func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
			return nil
		},
	}

	requestID := monoflake.ID(456).String()
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = ps.RespondToElicitation(requestID, "decline", nil)
	}()

	params := ElicitParams{
		TaskID:         monoflake.ID(1).String(),
		Message:        "Please open this link",
		Mode:           "url",
		URL:            "https://example.com/authorize",
		TimeoutSeconds: 60,
	}
	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !contains(text, `"action":"decline"`) {
		t.Errorf("unexpected content: %s", text)
	}
}

func TestWorkspaceServer_HandleElicit_ReplyError(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(789))

	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 0, fmt.Errorf("delivery failed")
		},
	}

	params := ElicitParams{
		TaskID:  monoflake.ID(1).String(),
		Message: "q?",
		Mode:    "url",
		URL:     "https://example.com",
	}
	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected IsError=true")
	}
	if !contains(res.Content[0].(*mcp.TextContent).Text, "failed to send elicitation request") {
		t.Errorf("unexpected content: %s", res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestWorkspaceServer_HandleElicit_Timeout(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(321))

	var closed any
	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 222, nil
		},
		updateMessageMetadata: func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
			closed = metadata
			return nil
		},
	}

	params := ElicitParams{
		TaskID:         monoflake.ID(1).String(),
		Message:        "q?",
		Mode:           "url",
		URL:            "https://example.com",
		TimeoutSeconds: 1,
	}
	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Timeout resolves as a normal "cancel" action, not a protocol error —
	// matching ACP's model where cancel is a legitimate response, not a failure.
	if res.IsError {
		t.Fatalf("expected no error on timeout, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	if !contains(res.Content[0].(*mcp.TextContent).Text, `"action":"cancel"`) {
		t.Errorf("unexpected content: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	if m, _ := closed.(map[string]any); m["status"] != "cancel" {
		t.Errorf("expected the question closed as cancel, got %+v", closed)
	}
}

func TestWorkspaceServer_HandleElicit_ContextCancelled(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(654))

	var closedMsgID int64
	var closed any
	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 333, nil
		},
		updateMessageMetadata: func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
			// The agent's own context is gone; the close must not use it.
			if ctx.Err() != nil {
				t.Error("question closed with a cancelled context")
			}
			closedMsgID, closed = messageID, metadata
			return nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	params := ElicitParams{
		TaskID:         monoflake.ID(1).String(),
		Message:        "q?",
		Mode:           "url",
		URL:            "https://example.com",
		TimeoutSeconds: 60,
	}
	res, _, err := ps.handleElicit(ctx, nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected IsError=true on context cancellation")
	}
	if !contains(res.Content[0].(*mcp.TextContent).Text, "cancelled") {
		t.Errorf("unexpected content: %s", res.Content[0].(*mcp.TextContent).Text)
	}
	// Nobody waits for the answer any more, so the question must not stay
	// pending: it could never be answered, and the task would need input forever.
	if m, _ := closed.(map[string]any); closedMsgID != 333 || m["status"] != "cancel" {
		t.Errorf("expected message 333 closed as cancel, got %d %+v", closedMsgID, closed)
	}
}

func TestWorkspaceServer_HandleElicit_ContextCancelledWithoutMetadataUpdater(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockIdgen.EXPECT().NextID().Return(int64(655))
	ps := &WorkspaceServer{
		idgen: mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 334, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, _, _ := ps.handleElicit(ctx, nil, ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?", Mode: "url", URL: "https://example.com"})
	if !res.IsError {
		t.Fatal("expected IsError=true on context cancellation")
	}
}

func TestWorkspaceServer_RespondToElicitation_NotFound(t *testing.T) {
	ps := &WorkspaceServer{elicitations: map[string]chan elicitationResponse{}}
	err := ps.RespondToElicitation("does-not-exist", "accept", nil)
	if err == nil {
		t.Fatal("expected error for unknown request ID")
	}
	if !contains(err.Error(), "expired") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestWorkspaceServer_RespondToElicitation_AlreadyAnswered(t *testing.T) {
	ch := make(chan elicitationResponse, 1)
	ch <- elicitationResponse{Action: "accept"}
	ps := &WorkspaceServer{elicitations: map[string]chan elicitationResponse{"req-1": ch}}

	// The buffer is already full; a second send must not block or error.
	if err := ps.RespondToElicitation("req-1", "decline", nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWorkspaceServer_HandleElicit_ZeroMessageID(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(987))

	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 0, nil // e.g. reply persisted without a usable message ID
		},
	}

	requestID := monoflake.ID(987).String()
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = ps.RespondToElicitation(requestID, "accept", map[string]any{"ok": true})
	}()

	params := ElicitParams{
		TaskID:         monoflake.ID(1).String(),
		Message:        "q?",
		Mode:           "url",
		URL:            "https://example.com",
		TimeoutSeconds: 60,
	}
	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestWorkspaceServer_HandleElicit_TimeoutClampedToMax(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockPS := mock_pubsub.NewMockService(ctrl)
	mockIdgen := mock_idgen.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockIdgen.EXPECT().NextID().Return(int64(111))

	ps := &WorkspaceServer{
		pubsub: mockPS,
		idgen:  mockIdgen,
		reply: func(ctx context.Context, chatID string, text string, attachments []entity.Attachment, metadata any) (int64, error) {
			return 555, nil
		},
		updateMessageMetadata: func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
			return nil
		},
	}

	requestID := monoflake.ID(111).String()
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = ps.RespondToElicitation(requestID, "accept", nil)
	}()

	// Requesting far more than the 1-hour cap must not make the handler
	// actually wait that long — it should still resolve as soon as the
	// human answers.
	params := ElicitParams{
		TaskID:         monoflake.ID(1).String(),
		Message:        "q?",
		Mode:           "url",
		URL:            "https://example.com",
		TimeoutSeconds: 999999,
	}
	res, _, err := ps.handleElicit(context.Background(), nil, params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected no error, got: %s", res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestWorkspaceServer_HandleGetAttachment_Formats(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPS := mock_pubsub.NewMockService(ctrl)
	mockPS.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	mockStor := mock_storage.NewMockService(ctrl)
	ps := &WorkspaceServer{
		workspaceID: 100,
		pubsub:      mockPS,
		storage:     mockStor,
		getTask: func(context.Context, int64) (entity.Task, error) {
			return entity.Task{
				ID:          42,
				Attachments: storedAttachments(`[{"id":"att-1","filename":"a.png","url":"https://cdn/attachments/att-1"}]`),
				Messages: storedMessages([]model.Message{
					{ID: 1},
					{ID: 2, Attachments: []byte(`not json`)},
					{ID: 3, Attachments: []byte(`[{"id":"att-2","filename":"local.txt"}]`)},
				}),
			}, nil
		},
	}
	call := func(id, format string) *mcp.CallToolResult {
		res, _, err := ps.handleGetAttachment(context.Background(), nil, GetAttachmentParams{AttachmentID: id, TaskID: monoflake.ID(42).String(), Format: format})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	text := func(res *mcp.CallToolResult) string { return res.Content[0].(*mcp.TextContent).Text }

	// The link, by default, without reading the file.
	for _, format := range []string{"", "url"} {
		if res := call("att-1", format); res.IsError || text(res) != `{"filename":"a.png","mimeType":"","url":"https://cdn/attachments/att-1"}` {
			t.Errorf("format %q: %+v", format, res)
		}
	}

	// The content when asked for, even though there is a link.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-1")).Return([]byte("png"), nil)
	if res := call("att-1", "base64"); text(res) != `{"filename":"a.png","mimeType":"","data":"cG5n"}` {
		t.Errorf("base64: %+v", res)
	}

	// A message's attachment saved before links has none, so it comes back as content.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-2")).Return([]byte("txt"), nil)
	if res := call("att-2", ""); text(res) != `{"filename":"local.txt","mimeType":"","data":"dHh0"}` {
		t.Errorf("no link: %+v", res)
	}

	// Text, as it is, when asked for.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-2")).Return([]byte("# notes\n<b>ü</b>"), nil)
	if res := call("att-2", "textContent"); text(res) != `{"filename":"local.txt","mimeType":"","textContent":"# notes\n\u003cb\u003eü\u003c/b\u003e"}` {
		t.Errorf("textContent: %+v", res)
	}

	// Bytes that are not UTF-8 are refused rather than mangled.
	mockStor.EXPECT().LoadRaw(storage.AttachmentKey(100, 42, "att-1")).Return([]byte{0x89, 'P', 'N', 'G', 0xff}, nil)
	if res := call("att-1", "textContent"); !res.IsError || text(res) != `attachment is not text; use format "base64"` {
		t.Errorf("binary as textContent: %+v", res)
	}

	if res := call("att-1", "zip"); !res.IsError || !contains(text(res), `"url", "base64" or "textContent"`) {
		t.Errorf("bad format: %+v", res)
	}
	if res := call("att-3", ""); !res.IsError || text(res) != "attachment not found in task" {
		t.Errorf("missing: %+v", res)
	}
}
