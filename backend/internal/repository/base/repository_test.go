// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type mockDB struct {
	db *gorm.DB
}

func (m *mockDB) Conn(ctx context.Context) *gorm.DB {
	return m.db
}

func (m *mockDB) Close(ctx context.Context) {}

func TestRepository_GetNextTask(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.TaskBlocker{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(100)
	userID := int64(1)

	// Case 1: No tasks
	_, err = repo.GetNextTask(ctx, workspaceID, userID, []int64{0})
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	// Case 2: Tasks exist but none match filters
	db.Create(&model.Task{
		ID:          1,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "ongoing", // wrong status
		Assignee:    "agent",
	})
	db.Create(&model.Task{
		ID:          2,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "human", // wrong assignee
	})
	db.Create(&model.Task{
		ID:          3,
		WorkspaceID: 200, // wrong workspace
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "agent",
	})

	_, err = repo.GetNextTask(ctx, workspaceID, userID, []int64{0})
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound for non-matching tasks, got %v", err)
	}

	// Case 3: Proper match and sorting
	now := time.Now()
	db.Create(&model.Task{
		ID:          10,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "agent",
		SortOrder:   0, // fallback to CreatedAt
		CreatedAt:   now.Add(time.Hour),
	})
	db.Create(&model.Task{
		ID:          11,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "agent",
		SortOrder:   5, // explicit sort order (prioritized)
		CreatedAt:   now.Add(2 * time.Hour),
	})
	db.Create(&model.Task{
		ID:          12,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "agent",
		SortOrder:   10,
		CreatedAt:   now.Add(-time.Hour),
	})

	// Expected order:
	// 1. ID 11 (SortOrder 5)
	// 2. ID 12 (SortOrder 10)
	// 3. ID 10 (SortOrder 0 -> CreatedAt)

	task, err := repo.GetNextTask(ctx, workspaceID, userID, []int64{0})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if task.ID != 11 {
		t.Errorf("expected task 11, got %d", task.ID)
	}

	// Case 4: Tie-break by ID
	db.Create(&model.Task{
		ID:          13,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Status:      "notstarted",
		Assignee:    "agent",
		SortOrder:   5,
		CreatedAt:   now.Add(3 * time.Hour),
	})
	// Now 11 and 13 have same SortOrder 5. ID 11 should come first.
	task, _ = repo.GetNextTask(ctx, workspaceID, userID, []int64{0})
	if task.ID != 11 {
		t.Errorf("expected task 11 (tie-break by ID), got %d", task.ID)
	}
}

func TestRepository_UpdateMessageMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	taskID := int64(100)
	messageID := int64(500)

	db.Create(&model.Message{
		ID:     messageID,
		TaskID: taskID,
		Text:   "Initial text",
	})

	// Case 1: Success update with correct taskID
	err = repo.UpdateMessageMetadata(ctx, taskID, messageID, []byte(`{"updated":true}`))
	if err != nil {
		t.Errorf("expected nil error, got %v", err)
	}

	var m model.Message
	db.First(&m, messageID)
	if string(m.Metadata) != `{"updated":true}` {
		t.Errorf("expected metadata to be updated, got %s", string(m.Metadata))
	}

	// Case 2: Update with WRONG taskID (IDOR)
	err = repo.UpdateMessageMetadata(ctx, 999, messageID, []byte(`{"hacked":true}`))
	if err != nil {
		t.Errorf("expected nil error (GORM Update doesn't return error on no rows), got %v", err)
	}

	db.First(&m, messageID)
	if string(m.Metadata) == `{"hacked":true}` {
		t.Error("vulnerability detected: metadata was updated with wrong taskID")
	}
}

func TestRepository_UpdateToolCallsWorkspaceID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.ToolCall{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	taskID := int64(10)
	otherTaskID := int64(11)

	db.Create(&model.ToolCall{ID: 1, TaskID: taskID, WorkspaceID: 1, Status: "auto_allowed"})
	db.Create(&model.ToolCall{ID: 2, TaskID: taskID, WorkspaceID: 1, Status: "pending"})
	db.Create(&model.ToolCall{ID: 3, TaskID: otherTaskID, WorkspaceID: 1, Status: "pending"})

	if err := repo.UpdateToolCallsWorkspaceID(ctx, taskID, 2); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	var moved []model.ToolCall
	db.Where("task_id = ?", taskID).Find(&moved)
	for _, tc := range moved {
		if tc.WorkspaceID != 2 {
			t.Errorf("expected tool call %d to be re-scoped to workspace 2, got %d", tc.ID, tc.WorkspaceID)
		}
	}

	var untouched model.ToolCall
	db.First(&untouched, 3)
	if untouched.WorkspaceID != 1 {
		t.Errorf("expected tool call for other task to be left alone, got workspace %d", untouched.WorkspaceID)
	}
}

func TestRepository_UpdateSlackTaskThreadWorkspaceID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.SlackTaskThread{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	taskID := int64(10)
	otherTaskID := int64(11)

	db.Create(&model.SlackTaskThread{TaskID: taskID, WorkspaceID: 1, SlackChannelID: "C1", ThreadTS: "ts1"})
	db.Create(&model.SlackTaskThread{TaskID: otherTaskID, WorkspaceID: 1, SlackChannelID: "C2", ThreadTS: "ts2"})

	if err := repo.UpdateSlackTaskThreadWorkspaceID(ctx, taskID, 2); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	var moved model.SlackTaskThread
	db.First(&moved, "task_id = ?", taskID)
	if moved.WorkspaceID != 2 {
		t.Errorf("expected thread to be re-scoped to workspace 2, got %d", moved.WorkspaceID)
	}

	var untouched model.SlackTaskThread
	db.First(&untouched, "task_id = ?", otherTaskID)
	if untouched.WorkspaceID != 1 {
		t.Errorf("expected thread for other task to be left alone, got workspace %d", untouched.WorkspaceID)
	}

	// No thread exists for this task — should be a no-op, not an error.
	if err := repo.UpdateSlackTaskThreadWorkspaceID(ctx, int64(999), 2); err != nil {
		t.Errorf("expected nil error when no thread exists, got %v", err)
	}
}

func TestRepository_ListTasks_PreloadMessages(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(1)
	userID := int64(10)

	// Create 12 tasks to test batching and limits
	for i := int64(1); i <= 12; i++ {
		db.Create(&model.Task{
			ID:          i,
			WorkspaceID: workspaceID,
			UserID:      userID,
			Title:       "Task",
			Status:      "notstarted",
		})

		// Create a message for the task
		db.Create(&model.Message{
			ID:     100 + i,
			TaskID: i,
			Text:   "Initial msg for task",
		})
	}

	// Case 1: Fetch tasks with PreloadMessages=true
	req := TaskFilter{
		WorkspaceID:     workspaceID,
		PreloadMessages: true,
		Limit:           10,
	}

	tasks, err := repo.ListTasks(ctx, req, userID)
	if err != nil {
		t.Fatalf("ListTasks failed: %v", err)
	}

	if len(tasks) != 10 {
		t.Errorf("expected 10 tasks, got %d", len(tasks))
	}

	for _, task := range tasks {
		if len(task.Messages) != 1 {
			t.Errorf("expected 1 preloaded message for task %d, got %d", task.ID, len(task.Messages))
		}
	}
}

func TestRepository_ListTasks_FiltersByAssignee(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(1)
	userID := int64(10)

	db.Create(&model.Task{ID: 1, WorkspaceID: workspaceID, UserID: userID, Title: "Agent task", Status: "notstarted", Assignee: "agent"})
	db.Create(&model.Task{ID: 2, WorkspaceID: workspaceID, UserID: userID, Title: "Human task", Status: "notstarted", Assignee: "human"})

	req := TaskFilter{
		WorkspaceID: workspaceID,
		Status:      []string{"notstarted"},
		Assignee:    "agent",
	}

	tasks, err := repo.ListTasks(ctx, req, userID)
	if err != nil {
		t.Fatalf("ListTasks failed: %v", err)
	}

	if len(tasks) != 1 || tasks[0].ID != 1 {
		t.Fatalf("expected only the agent-assigned task, got %+v", tasks)
	}
}

// Search matches title or body, ignoring case, and LIKE's wildcards in it are
// plain text: the supervisor's filter was ignored until this existed.
func TestRepository_ListTasks_SearchesTitleAndBody(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(10)

	db.Create(&model.Task{ID: 1, WorkspaceID: 1, UserID: userID, Title: "Release the Gateway", Body: "tag main", Status: "notstarted"})
	db.Create(&model.Task{ID: 2, WorkspaceID: 2, UserID: userID, Title: "Fix login", Body: "the OAuth gateway drops the cookie", Status: "notstarted"})
	db.Create(&model.Task{ID: 3, WorkspaceID: 1, UserID: userID, Title: "Unrelated", Body: "nothing to see", Status: "notstarted"})
	db.Create(&model.Task{ID: 4, WorkspaceID: 1, UserID: userID + 1, Title: "gateway of another account", Status: "notstarted"})

	cases := []struct {
		name   string
		req    TaskFilter
		wantID []int64
	}{
		{"no match", TaskFilter{Search: "zzqx-no-such-text"}, nil},
		{"title only, any case", TaskFilter{Search: "rElEaSe"}, []int64{1}},
		{"body only", TaskFilter{Search: "oauth"}, []int64{2}},
		{"title or body", TaskFilter{Search: "GATEWAY"}, []int64{1, 2}},
		{"one workspace", TaskFilter{WorkspaceID: 2, Search: "gateway"}, []int64{2}},
		{"wildcards are literal", TaskFilter{Search: "%"}, nil},
		{"underscore is literal", TaskFilter{Search: "_"}, nil},
	}
	for _, tc := range cases {
		tasks, err := repo.ListTasks(ctx, tc.req, userID)
		if err != nil {
			t.Fatalf("%s: ListTasks failed: %v", tc.name, err)
		}
		got := map[int64]bool{}
		for _, task := range tasks {
			got[task.ID] = true
		}
		if len(got) != len(tc.wantID) {
			t.Errorf("%s: got %d tasks %v, want %v", tc.name, len(got), got, tc.wantID)
			continue
		}
		for _, id := range tc.wantID {
			if !got[id] {
				t.Errorf("%s: task %d missing from %v", tc.name, id, got)
			}
		}
	}
}

// The supervisor lists what one workspace delegated; older tasks, which have
// no delegating workspace, are never among them.
func TestRepository_ListTasks_FiltersByDelegatingWorkspace(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(10)

	db.Create(&model.Task{ID: 1, WorkspaceID: 1, UserID: userID, Title: "Delegated by 7", Status: "notstarted", CreatedByWorkspaceID: 7})
	db.Create(&model.Task{ID: 2, WorkspaceID: 2, UserID: userID, Title: "Delegated by 8", Status: "notstarted", CreatedByWorkspaceID: 8})
	db.Create(&model.Task{ID: 3, WorkspaceID: 1, UserID: userID, Title: "Made in the workspace", Status: "notstarted"})
	// A row from before the column existed holds NULL.
	db.Exec("UPDATE tasks SET created_by_workspace_id = NULL WHERE id = 3")

	tasks, err := repo.ListTasks(ctx, TaskFilter{CreatedByWorkspaceID: 7}, userID)
	if err != nil {
		t.Fatalf("ListTasks failed: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != 1 || tasks[0].CreatedByWorkspaceID != 7 {
		t.Fatalf("expected only task 1, delegated by 7, got %+v", tasks)
	}

	all, err := repo.ListTasks(ctx, TaskFilter{}, userID)
	if err != nil {
		t.Fatalf("ListTasks failed: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected the NULL row to read back with the rest, got %d tasks", len(all))
	}
}

func TestRepository_CountTasks_FiltersByStatusAndAssignee(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(1)
	userID := int64(10)

	db.Create(&model.Task{ID: 1, WorkspaceID: workspaceID, UserID: userID, Title: "Agent ongoing", Status: "ongoing", Assignee: "agent"})
	db.Create(&model.Task{ID: 2, WorkspaceID: workspaceID, UserID: userID, Title: "Human ongoing", Status: "ongoing", Assignee: "human"})
	db.Create(&model.Task{ID: 3, WorkspaceID: workspaceID, UserID: userID, Title: "Agent notstarted", Status: "notstarted", Assignee: "agent"})

	req := TaskFilter{
		WorkspaceID: workspaceID,
		Status:      []string{"ongoing"},
		Assignee:    "agent",
	}

	count, err := repo.CountTasks(ctx, req, userID)
	if err != nil {
		t.Fatalf("CountTasks failed: %v", err)
	}

	if count != 1 {
		t.Fatalf("expected a count of 1 for the agent's ongoing tasks, got %d", count)
	}
}

// A workspace's list and counts take its forks' tasks in when asked, and never
// another workspace's or another account's.
func TestTasksWithForks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.Workspace{
		{ID: 100, UserID: 1, Name: "ops"}, {ID: 101, UserID: 1, Name: "ops-a", ForkOfID: 100}, {ID: 102, UserID: 1, Name: "ops-b", ForkOfID: 100},
		{ID: 200, UserID: 1, Name: "docs"}, {ID: 201, UserID: 1, Name: "docs-a", ForkOfID: 200},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range []model.Task{
		{ID: 1, WorkspaceID: 100, UserID: 1, Status: "notstarted", SortOrder: 30}, {ID: 2, WorkspaceID: 101, UserID: 1, Status: "notstarted", SortOrder: 10},
		{ID: 3, WorkspaceID: 102, UserID: 1, Status: "notstarted", SortOrder: 20}, {ID: 4, WorkspaceID: 102, UserID: 1, Status: "blocked"},
		{ID: 5, WorkspaceID: 200, UserID: 1, Status: "notstarted", SortOrder: 1}, {ID: 6, WorkspaceID: 201, UserID: 1, Status: "notstarted", SortOrder: 2},
		{ID: 7, WorkspaceID: 101, UserID: 2, Status: "notstarted", SortOrder: 3},
	} {
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := New(&mockDB{db: db})
	for _, tc := range []struct {
		name   string
		filter TaskFilter
		want   []int64
	}{
		{"its own", TaskFilter{WorkspaceID: 100, Status: []string{"notstarted"}}, []int64{1}},
		{"with its forks, in one order", TaskFilter{WorkspaceID: 100, WithForks: true, Status: []string{"notstarted"}}, []int64{2, 3, 1}},
		{"with its forks, the next page", TaskFilter{WorkspaceID: 100, WithForks: true, Status: []string{"notstarted"}, Limit: 1, Offset: 1}, []int64{3}},
		{"a fork, which has none", TaskFilter{WorkspaceID: 102, WithForks: true, Status: []string{"notstarted"}}, []int64{3}},
	} {
		tasks, err := repo.ListTasks(t.Context(), tc.filter, 1)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []int64
		for _, task := range tasks {
			got = append(got, task.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: tasks %v, want %v", tc.name, got, tc.want)
		}
	}
	counts, err := repo.GetTaskCountsWithForks(t.Context(), 100, 1)
	if err != nil || counts["notstarted"] != 3 || counts["blocked"] != 1 || counts["ongoing"] != 1 || counts["completed"] != 0 {
		t.Errorf("counts with forks = %v, %v", counts, err)
	}
	if err := db.Migrator().DropTable(&model.Task{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTaskCountsWithForks(t.Context(), 100, 1); err == nil {
		t.Error("no error with the table gone")
	}
}

func TestRepository_GetWorkspaceTaskCountsByCategory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(100)
	userID := int64(1)

	// Create test tasks in various categories
	// Ongoing: 2 tasks
	db.Create(&model.Task{ID: 1, WorkspaceID: workspaceID, UserID: userID, Status: "ongoing"})
	db.Create(&model.Task{ID: 2, WorkspaceID: workspaceID, UserID: userID, Status: "blocked"})

	// Not started: 3 tasks
	db.Create(&model.Task{ID: 3, WorkspaceID: workspaceID, UserID: userID, Status: "notstarted", Assignee: "agent"})
	db.Create(&model.Task{ID: 4, WorkspaceID: workspaceID, UserID: userID, Status: "notstarted", Assignee: "agent"})
	db.Create(&model.Task{ID: 5, WorkspaceID: workspaceID, UserID: userID, Status: "notstarted", Assignee: "human"})

	// Scheduled: 1 task
	db.Create(&model.Task{ID: 6, WorkspaceID: workspaceID, UserID: userID, Status: "cron"})

	// Completed: 2 tasks
	db.Create(&model.Task{ID: 7, WorkspaceID: workspaceID, UserID: userID, Status: "completed"})
	db.Create(&model.Task{ID: 8, WorkspaceID: workspaceID, UserID: userID, Status: "rejected"})

	// Pending (Action Required): 1 task
	db.Create(&model.Task{ID: 9, WorkspaceID: workspaceID, UserID: userID, Status: "ongoing"})
	db.Create(&model.Message{
		ID:        901,
		TaskID:    9,
		CreatedAt: time.Now(),
		Metadata:  []byte(`{"type":"permission_request","status":"pending"}`),
	})

	counts, err := repo.GetWorkspaceTaskCountsByCategory(ctx, workspaceID, userID)
	if err != nil {
		t.Fatalf("GetWorkspaceTaskCountsByCategory failed: %v", err)
	}

	if counts["ongoing"] != 3 { // ID 1, 2, 9
		t.Errorf("expected 3 ongoing tasks, got %d", counts["ongoing"])
	}
	if counts["notstarted"] != 3 { // ID 3, 4, 5
		t.Errorf("expected 3 notstarted tasks, got %d", counts["notstarted"])
	}
	if counts["scheduled"] != 1 { // ID 6
		t.Errorf("expected 1 scheduled tasks, got %d", counts["scheduled"])
	}
	if counts["completed"] != 2 { // ID 7, 8
		t.Errorf("expected 2 completed tasks, got %d", counts["completed"])
	}
	if counts["pending"] != 1 { // ID 9
		t.Errorf("expected 1 pending tasks, got %d", counts["pending"])
	}
}

func TestRepository_GetDetailedWorkspaceStats_Heatmap(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Telemetry{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	workspaceID := int64(100)
	now := time.Now()

	// Two task-complete events an hour apart, two message events an hour apart.
	db.Create(&model.Telemetry{WorkspaceID: workspaceID, OccurredAt: now.Add(-2 * time.Hour).Unix(), Action: model.ActionIDTaskComplete})
	db.Create(&model.Telemetry{WorkspaceID: workspaceID, OccurredAt: now.Add(-1 * time.Hour).Unix(), Action: model.ActionIDTaskComplete})
	db.Create(&model.Telemetry{WorkspaceID: workspaceID, OccurredAt: now.Add(-1 * time.Hour).Unix(), Action: model.ActionIDMessageCreate})

	// Window <= 7 days: heatmap buckets by hour.
	shortStart := now.Add(-3 * time.Hour).Unix()
	shortEnd := now.Unix()
	res, err := repo.GetDetailedWorkspaceStats(ctx, workspaceID, shortStart, shortEnd)
	if err != nil {
		t.Fatalf("GetDetailedWorkspaceStats failed: %v", err)
	}
	if res.Heatmap.Granularity != "hour" {
		t.Errorf("expected hour granularity for a <=7d window, got %q", res.Heatmap.Granularity)
	}
	if res.Heatmap.RangeStart != shortStart || res.Heatmap.RangeEnd != shortEnd {
		t.Errorf("expected heatmap range [%d,%d], got [%d,%d]", shortStart, shortEnd, res.Heatmap.RangeStart, res.Heatmap.RangeEnd)
	}
	var totalTasks, totalMessages int64
	for _, s := range res.Heatmap.TasksCompleted {
		totalTasks += s.Count
	}
	for _, s := range res.Heatmap.Messages {
		totalMessages += s.Count
	}
	if totalTasks != 2 {
		t.Errorf("expected 2 completed-task heatmap entries, got %d", totalTasks)
	}
	if totalMessages != 1 {
		t.Errorf("expected 1 message heatmap entry, got %d", totalMessages)
	}

	// Older event, 10 days back, to exercise the day-granularity path.
	db.Create(&model.Telemetry{WorkspaceID: workspaceID, OccurredAt: now.AddDate(0, 0, -10).Unix(), Action: model.ActionIDTaskComplete})

	longStart := now.AddDate(0, 0, -30).Unix()
	longEnd := now.Unix()
	res, err = repo.GetDetailedWorkspaceStats(ctx, workspaceID, longStart, longEnd)
	if err != nil {
		t.Fatalf("GetDetailedWorkspaceStats failed: %v", err)
	}
	if res.Heatmap.Granularity != "day" {
		t.Errorf("expected day granularity for a >7d window, got %q", res.Heatmap.Granularity)
	}
	totalTasks = 0
	for _, s := range res.Heatmap.TasksCompleted {
		totalTasks += s.Count
	}
	if totalTasks != 3 {
		t.Errorf("expected 3 completed-task heatmap entries over 30d, got %d", totalTasks)
	}
}

func TestRepository_Event_CRUD(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	_ = db.AutoMigrate(&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(1)
	otherUserID := int64(2)

	// Create
	e, err := repo.CreateEvent(ctx, model.Event{
		ID:                100,
		UserID:            userID,
		Name:              "code_review_done",
		PayloadGuidelines: "Describe what was reviewed",
	})
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	if e.ID != 100 {
		t.Errorf("expected ID 100, got %d", e.ID)
	}

	// GetEvent — owner
	got, err := repo.GetEvent(ctx, 100, userID)
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if got.Name != "code_review_done" {
		t.Errorf("expected name code_review_done, got %s", got.Name)
	}

	// GetEvent — wrong user (IDOR guard)
	_, err = repo.GetEvent(ctx, 100, otherUserID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound for wrong user, got %v", err)
	}

	// GetEventByName
	got, err = repo.GetEventByName(ctx, "code_review_done", userID)
	if err != nil {
		t.Fatalf("GetEventByName: %v", err)
	}
	if got.ID != 100 {
		t.Errorf("expected ID 100, got %d", got.ID)
	}

	// GetEventByName — wrong user
	_, err = repo.GetEventByName(ctx, "code_review_done", otherUserID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound for wrong user in GetEventByName, got %v", err)
	}

	// ListEventsByUser
	_ = db.Create(&model.Event{ID: 101, UserID: userID, Name: "deploy_done"})
	_ = db.Create(&model.Event{ID: 200, UserID: otherUserID, Name: "other_event"})

	list, err := repo.ListEventsByUser(ctx, userID)
	if err != nil {
		t.Fatalf("ListEventsByUser: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("expected 2 events for user 1, got %d", len(list))
	}

	// DeleteEvent — wrong user (IDOR guard)
	err = repo.DeleteEvent(ctx, 100, otherUserID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound when deleting with wrong user, got %v", err)
	}

	// DeleteEvent — owner
	err = repo.DeleteEvent(ctx, 100, userID)
	if err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	_, err = repo.GetEvent(ctx, 100, userID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRepository_DeleteEvent_CascadesTriggers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	_ = db.AutoMigrate(&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(1)

	db.Create(&model.Event{ID: 100, UserID: userID, Name: "deploy_done"})
	db.Create(&model.Event{ID: 200, UserID: userID, Name: "tests_done"})
	// Trigger owned by the event being deleted.
	db.Create(&model.EventTrigger{ID: 1, EventID: 100, UserID: userID, WorkspaceID: 10, Title: "t1"})
	// Trigger of another event that chains to the event being deleted.
	db.Create(&model.EventTrigger{ID: 2, EventID: 200, UserID: userID, WorkspaceID: 10, Title: "t2", EmitEventID: 100})

	if err := repo.DeleteEvent(ctx, 100, userID); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}

	var count int64
	db.Model(&model.EventTrigger{}).Where("event_id = ?", 100).Count(&count)
	if count != 0 {
		t.Errorf("expected the deleted event's triggers to be removed, found %d", count)
	}

	var chained model.EventTrigger
	if err := db.First(&chained, 2).Error; err != nil {
		t.Fatalf("trigger of the surviving event should not be deleted: %v", err)
	}
	if chained.EmitEventID != 0 {
		t.Errorf("expected dangling emitEventId to be cleared, got %d", chained.EmitEventID)
	}
}

func TestRepository_EventTrigger_CRUD(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	_ = db.AutoMigrate(&model.Event{}, &model.EventTrigger{}, &model.Task{}, &model.Workflow{}, &model.WorkflowStep{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(1)
	otherUserID := int64(2)
	eventID := int64(500)
	workspaceID := int64(10)

	// Create trigger
	tr, err := repo.CreateEventTrigger(ctx, model.EventTrigger{
		ID:          1000,
		EventID:     eventID,
		WorkspaceID: workspaceID,
		UserID:      userID,
		Title:       "Review completed: {{EVENT_PAYLOAD}}",
		Body:        "Details: {{EVENT_FAQ}}",
		Assignee:    "agent",
	})
	if err != nil {
		t.Fatalf("CreateEventTrigger: %v", err)
	}
	if tr.ID != 1000 {
		t.Errorf("expected ID 1000, got %d", tr.ID)
	}

	// GetEventTrigger — owner
	got, err := repo.GetEventTrigger(ctx, 1000, userID)
	if err != nil {
		t.Fatalf("GetEventTrigger: %v", err)
	}
	if got.EventID != eventID {
		t.Errorf("expected eventID %d, got %d", eventID, got.EventID)
	}

	// GetEventTrigger — wrong user (IDOR)
	_, err = repo.GetEventTrigger(ctx, 1000, otherUserID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound for wrong user, got %v", err)
	}

	// ListEventTriggersByEvent — user-scoped
	_ = db.Create(&model.EventTrigger{ID: 1001, EventID: eventID, UserID: userID, WorkspaceID: 20})
	_ = db.Create(&model.EventTrigger{ID: 1002, EventID: eventID, UserID: otherUserID, WorkspaceID: 30})

	list, err := repo.ListEventTriggersByEvent(ctx, eventID, userID)
	if err != nil {
		t.Fatalf("ListEventTriggersByEvent: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("expected 2 triggers for user 1 on event, got %d", len(list))
	}

	// ListAllowAllCommandsEventIDs — user-scoped, only the ids asked for
	_ = db.Create(&model.EventTrigger{ID: 1003, EventID: eventID, UserID: userID, AllowAllCommands: true})
	_ = db.Create(&model.EventTrigger{ID: 1004, EventID: eventID, UserID: userID, AllowAllCommands: true})
	_ = db.Create(&model.EventTrigger{ID: 1005, EventID: 501, UserID: otherUserID, AllowAllCommands: true})
	_ = db.Create(&model.EventTrigger{ID: 1006, EventID: 502, UserID: userID, AllowAllCommands: true})
	_ = db.Create(&model.EventTrigger{ID: 1007, EventID: 503, UserID: userID})
	allowAll, err := repo.ListAllowAllCommandsEventIDs(ctx, userID, []int64{eventID, 501, 503})
	if err != nil || len(allowAll) != 1 || allowAll[0] != eventID {
		t.Errorf("ListAllowAllCommandsEventIDs = %v, %v", allowAll, err)
	}
	if none, err := repo.ListAllowAllCommandsEventIDs(ctx, userID, nil); err != nil || none == nil || len(none) != 0 {
		t.Errorf("ListAllowAllCommandsEventIDs of none = %v, %v", none, err)
	}
	_ = db.Delete(&model.EventTrigger{}, []int64{1003, 1004, 1005, 1006, 1007})

	// SystemListEventTriggersByEventID — cross-user
	all, err := repo.SystemListEventTriggersByEventID(ctx, eventID)
	if err != nil {
		t.Fatalf("SystemListEventTriggersByEventID: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("expected 3 triggers system-wide, got %d", len(all))
	}

	// DeleteEventTrigger — wrong user (IDOR)
	err = repo.DeleteEventTrigger(ctx, 1000, otherUserID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound for wrong user delete, got %v", err)
	}

	// DeleteEventTrigger — owner
	err = repo.DeleteEventTrigger(ctx, 1000, userID)
	if err != nil {
		t.Fatalf("DeleteEventTrigger: %v", err)
	}
	_, err = repo.GetEventTrigger(ctx, 1000, userID)
	if err != ErrNotFound {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRepository_ListTasksByTriggerID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	_ = db.AutoMigrate(&model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	userID := int64(1)
	otherUserID := int64(2)
	triggerID := int64(500)

	db.Create(&model.Task{ID: 1, UserID: userID, TriggerID: triggerID, WorkspaceID: 10, Status: "completed"})
	db.Create(&model.Task{ID: 2, UserID: userID, TriggerID: triggerID, WorkspaceID: 10, Status: "notstarted"})
	db.Create(&model.Task{ID: 3, UserID: otherUserID, TriggerID: triggerID, WorkspaceID: 20, Status: "completed"})
	db.Create(&model.Task{ID: 4, UserID: userID, TriggerID: 999, WorkspaceID: 10, Status: "completed"})

	tasks, err := repo.ListTasksByTriggerID(ctx, triggerID, userID)
	if err != nil {
		t.Fatalf("ListTasksByTriggerID: %v", err)
	}
	if len(tasks) != 2 {
		t.Errorf("expected 2 tasks for user 1 with triggerID %d, got %d", triggerID, len(tasks))
	}
	for _, task := range tasks {
		if task.TriggerID != triggerID {
			t.Errorf("unexpected triggerID %d", task.TriggerID)
		}
		if task.UserID != userID {
			t.Errorf("unexpected userID %d (IDOR leak)", task.UserID)
		}
	}
}

// A task's tool calls are what the trajectory's tool lane is drawn from. They
// page backwards from the latest, scoped to the task, and each page reads
// oldest-first, the way the trajectory does.
func TestRepository_ListToolCalls(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	_ = db.AutoMigrate(&model.ToolCall{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	taskID := int64(42)
	base := time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)

	for i := int64(5); i >= 1; i-- {
		db.Create(&model.ToolCall{ID: i, TaskID: taskID, WorkspaceID: 10, ToolName: "Read", CreatedAt: base.Add(time.Duration(i) * time.Minute)})
	}
	db.Create(&model.ToolCall{ID: 6, TaskID: 99, WorkspaceID: 10, ToolName: "Bash", CreatedAt: base})

	ids := func(tcs []model.ToolCall) []int64 {
		res := make([]int64, len(tcs))
		for i, tc := range tcs {
			res[i] = tc.ID
		}
		return res
	}
	for _, tc := range []struct {
		name   string
		before int64
		limit  int
		want   []int64
	}{
		{"the latest", 0, 2, []int64{4, 5}},
		{"the page before", 4, 2, []int64{2, 3}},
		{"the last, short page", 2, 2, []int64{1}},
		{"nothing before the first", 1, 2, []int64{}},
		{"all, when the limit allows", 0, 10, []int64{1, 2, 3, 4, 5}},
	} {
		calls, err := repo.ListToolCalls(ctx, taskID, tc.before, tc.limit)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := ids(calls); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	empty, err := repo.ListToolCalls(ctx, 1234, 0, 10)
	if err != nil {
		t.Fatalf("ListToolCalls on a task with none: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("expected no tool calls, got %d", len(empty))
	}

	sqlDB, _ := db.DB()
	_ = sqlDB.Close()
	if _, err := repo.ListToolCalls(ctx, taskID, 0, 10); err == nil {
		t.Error("ListToolCalls on a closed database returned no error")
	}
}

// TestRepository_GetDetailedUserStats covers the account-wide aggregation: what
// it sums, whose rows it refuses to sum, and how the per-workspace breakdown is
// shaped.
func TestRepository_GetDetailedUserStats(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	_ = db.AutoMigrate(&model.Telemetry{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.TaskStateTransition{}, &model.TaskLatency{})
	repo := New(&mockDB{db: db})

	ctx := context.Background()
	now := time.Now()
	const (
		userID    = int64(7)
		otherUser = int64(8)
		wsBusy    = int64(101)
		wsQuiet   = int64(102)
		wsNoisy   = int64(103)
		wsGone    = int64(104)
	)

	db.Create(&model.Workspace{ID: wsBusy, UserID: userID, Name: "busy"})
	db.Create(&model.Workspace{ID: wsQuiet, UserID: userID, Name: "quiet"})
	db.Create(&model.Workspace{ID: wsNoisy, UserID: userID, Name: "noisy"})
	// wsGone deliberately has no workspaces row: a workspace deleted after its
	// telemetry was recorded.

	at := func(hoursAgo int) int64 { return now.Add(-time.Duration(hoursAgo) * time.Hour).Unix() }
	add := func(user, ws int64, action uint8, hoursAgo int) {
		db.Create(&model.Telemetry{UserID: user, WorkspaceID: ws, OccurredAt: at(hoursAgo), Action: action})
	}

	// The busy workspace: three completions and one message.
	add(userID, wsBusy, model.ActionIDTaskComplete, 3)
	add(userID, wsBusy, model.ActionIDTaskComplete, 2)
	add(userID, wsBusy, model.ActionIDTaskComplete, 1)
	add(userID, wsBusy, model.ActionIDMessageCreate, 1)
	// The quiet workspace: one message only.
	add(userID, wsQuiet, model.ActionIDMessageCreate, 2)
	// The noisy workspace: activity, but none of it a completion or a message,
	// so it must not reach the breakdown.
	add(userID, wsNoisy, model.ActionIDWorkspaceUpdate, 2)
	add(userID, wsNoisy, model.ActionIDMCPPermissionAuto, 2)
	// A deleted workspace still holding one completion.
	add(userID, wsGone, model.ActionIDTaskComplete, 2)
	// Account-level row belonging to no workspace at all.
	add(userID, 0, model.ActionIDUserCreate, 2)
	// Another user's activity, which must not be counted anywhere.
	add(otherUser, wsBusy, model.ActionIDTaskComplete, 2)
	add(otherUser, wsBusy, model.ActionIDMessageCreate, 2)
	// In range for nobody: older than the window.
	add(userID, wsBusy, model.ActionIDTaskComplete, 100)

	start, end := at(6), at(0)
	res, err := repo.GetDetailedUserStats(ctx, userID, start, end)
	if err != nil {
		t.Fatalf("GetDetailedUserStats failed: %v", err)
	}

	// Summary sums the user's rows across every workspace, and only theirs.
	if res.Summary.TasksCompleted != 4 {
		t.Errorf("expected 4 completions across workspaces, got %d", res.Summary.TasksCompleted)
	}
	if res.Summary.Messages != 2 {
		t.Errorf("expected 2 messages across workspaces, got %d", res.Summary.Messages)
	}
	if res.Summary.AutoApprovals != 1 {
		t.Errorf("expected 1 auto approval, got %d", res.Summary.AutoApprovals)
	}

	// The window is honoured: the 100-hours-ago completion is excluded above,
	// and widening the window brings it in.
	wide, err := repo.GetDetailedUserStats(ctx, userID, at(200), end)
	if err != nil {
		t.Fatalf("GetDetailedUserStats (wide) failed: %v", err)
	}
	if wide.Summary.TasksCompleted != 5 {
		t.Errorf("expected 5 completions over the wider window, got %d", wide.Summary.TasksCompleted)
	}

	// Breakdown: busiest first, all-zero workspaces dropped, the workspace-less
	// row excluded, and the deleted workspace present but unnamed.
	if len(res.Workspaces) != 3 {
		t.Fatalf("expected 3 workspaces in the breakdown, got %d: %+v", len(res.Workspaces), res.Workspaces)
	}
	if got := res.Workspaces[0]; got.WorkspaceID != wsBusy || got.Name != "busy" || got.TasksCompleted != 3 || got.Messages != 1 {
		t.Errorf("expected busy workspace first with 3 tasks and 1 message, got %+v", got)
	}
	if got := res.Workspaces[1]; got.WorkspaceID != wsGone || got.Name != "" || got.TasksCompleted != 1 {
		t.Errorf("expected the deleted workspace second with an empty name and 1 task, got %+v", got)
	}
	if got := res.Workspaces[2]; got.WorkspaceID != wsQuiet || got.Name != "quiet" || got.TasksCompleted != 0 || got.Messages != 1 {
		t.Errorf("expected quiet workspace last with 0 tasks and 1 message, got %+v", got)
	}
	for _, w := range res.Workspaces {
		if w.WorkspaceID == wsNoisy {
			t.Errorf("a workspace with no completions and no messages must not be listed: %+v", w)
		}
		if w.WorkspaceID == 0 {
			t.Errorf("account-level rows have no workspace and must not be listed: %+v", w)
		}
	}

	// The breakdown adds up to the summary for the metrics it reports, which is
	// the property that makes the two panels believable side by side.
	var tasks, messages int64
	for _, w := range res.Workspaces {
		tasks += w.TasksCompleted
		messages += w.Messages
	}
	if tasks != res.Summary.TasksCompleted {
		t.Errorf("breakdown tasks %d do not add up to summary %d", tasks, res.Summary.TasksCompleted)
	}
	if messages != res.Summary.Messages {
		t.Errorf("breakdown messages %d do not add up to summary %d", messages, res.Summary.Messages)
	}

	// Timeseries and heatmap come from the shared aggregation, so a spot check
	// that they are scoped to the user is enough.
	var series int64
	for _, d := range res.Timeseries.TasksCompleted {
		series += d.Count
	}
	if series != 4 {
		t.Errorf("expected the timeseries to total 4 completions, got %d", series)
	}
	if res.Heatmap.Granularity != "hour" {
		t.Errorf("expected hour granularity for a 6-hour window, got %q", res.Heatmap.Granularity)
	}

	// A user with nothing recorded gets empty results, not an error, and an
	// empty breakdown rather than a nil one so it serialises as [].
	empty, err := repo.GetDetailedUserStats(ctx, int64(999), start, end)
	if err != nil {
		t.Fatalf("GetDetailedUserStats for an unknown user failed: %v", err)
	}
	if empty.Summary.TasksCompleted != 0 || empty.Workspaces == nil || len(empty.Workspaces) != 0 {
		t.Errorf("expected zeroed stats and an empty (non-nil) breakdown, got %+v", empty)
	}
}

// A failure in the shared aggregation must surface rather than being reported
// as an account with no activity, which is what an ignored error would look
// like on the dashboard.
func TestRepository_GetDetailedUserStats_AggregationError(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}
	// Deliberately not migrated: there is no telemetries table to query.
	repo := New(&mockDB{db: db})

	if _, err := repo.GetDetailedUserStats(context.Background(), 1, 0, 1); err == nil {
		t.Error("expected an error when the telemetry table is missing, got nil")
	}
}
