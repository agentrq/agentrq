// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func agentActivityDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seed(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

// A heartbeat writes only the sessions of the machine that sent it.
func TestRecordSessionActivity(t *testing.T) {
	db := agentActivityDB(t, &model.Session{})
	now := time.Now().UTC().Truncate(time.Second)
	seed(t, db,
		&model.Session{ID: 1, MachineID: 3, UserID: memUserID, WorkspaceID: 7, Status: "running", CreatedAt: now},
		&model.Session{ID: 2, MachineID: 4, UserID: memUserID, WorkspaceID: 8, Status: "running", CreatedAt: now},
	)
	repo := New(&mockDB{db: db})

	resets := now.Add(time.Hour)
	err := repo.RecordSessionActivity(context.Background(), 3, []model.SessionActivity{
		{SessionID: 1, LastOutputAt: now, UsageLimited: true, UsageResetsAt: &resets},
		{SessionID: 2, LastOutputAt: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	var mine, theirs model.Session
	db.First(&mine, 1)
	db.First(&theirs, 2)
	if mine.LastOutputAt == nil || !mine.LastOutputAt.Equal(now) || !mine.UsageLimited || mine.UsageResetsAt == nil || !mine.UsageResetsAt.Equal(resets) {
		t.Errorf("session 1 = %+v", mine)
	}
	if theirs.LastOutputAt != nil {
		t.Errorf("another machine's session was written: %+v", theirs)
	}

	// The limit lifting clears it.
	if err := repo.RecordSessionActivity(context.Background(), 3, []model.SessionActivity{{SessionID: 1, LastOutputAt: now}}); err != nil {
		t.Fatal(err)
	}
	var cleared model.Session
	db.First(&cleared, 1)
	if cleared.UsageLimited || cleared.UsageResetsAt != nil {
		t.Errorf("session 1 kept its limit: %+v", cleared)
	}
}

func TestRecordSessionActivity_Fails(t *testing.T) {
	repo := New(&mockDB{db: agentActivityDB(t)})
	if err := repo.RecordSessionActivity(context.Background(), 3, []model.SessionActivity{{SessionID: 1}}); err == nil {
		t.Error("no error with no sessions table")
	}
}

func TestListLiveSessionsByUser(t *testing.T) {
	db := agentActivityDB(t, &model.Session{})
	now := time.Now()
	seed(t, db,
		&model.Session{ID: 1, MachineID: 3, UserID: memUserID, WorkspaceID: 7, Status: "running", CreatedAt: now.Add(-time.Hour)},
		&model.Session{ID: 2, MachineID: 3, UserID: memUserID, WorkspaceID: 8, Status: "starting", CreatedAt: now},
		&model.Session{ID: 3, MachineID: 3, UserID: memUserID, WorkspaceID: 9, Status: "exited", CreatedAt: now},
		&model.Session{ID: 4, MachineID: 5, UserID: memOtherUserID, WorkspaceID: 10, Status: "running", CreatedAt: now},
	)
	got, err := New(&mockDB{db: db}).ListLiveSessionsByUser(context.Background(), memUserID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != 2 || got[1].ID != 1 {
		t.Errorf("sessions = %+v, want 2 then 1", got)
	}
}

func TestLatestOngoingAgentTasks(t *testing.T) {
	db := agentActivityDB(t, &model.Task{})
	now := time.Now()
	seed(t, db,
		&model.Task{ID: 1, WorkspaceID: 7, UserID: memUserID, Status: "ongoing", Assignee: "agent", UpdatedAt: now.Add(-time.Hour)},
		&model.Task{ID: 2, WorkspaceID: 7, UserID: memUserID, Status: "ongoing", Assignee: "agent", UpdatedAt: now},
		&model.Task{ID: 3, WorkspaceID: 8, UserID: memUserID, Status: "ongoing", Assignee: "human", UpdatedAt: now},
		&model.Task{ID: 4, WorkspaceID: 8, UserID: memUserID, Status: "completed", Assignee: "agent", UpdatedAt: now},
		&model.Task{ID: 5, WorkspaceID: 9, UserID: memOtherUserID, Status: "ongoing", Assignee: "agent", UpdatedAt: now},
	)
	got, err := New(&mockDB{db: db}).LatestOngoingAgentTasks(context.Background(), memUserID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[7] != 2 {
		t.Errorf("tasks = %v, want workspace 7's latest, task 2", got)
	}
}

func TestLatestOngoingAgentTasks_Fails(t *testing.T) {
	if _, err := New(&mockDB{db: agentActivityDB(t)}).LatestOngoingAgentTasks(context.Background(), memUserID); err == nil {
		t.Error("no error with no tasks table")
	}
}

// The model or effort last asked of a session's agent is kept, the other left
// as it was, and only on the person's own session.
func TestRecordSessionOptions(t *testing.T) {
	db := agentActivityDB(t, &model.Session{})
	now := time.Now().UTC().Truncate(time.Second)
	seed(t, db,
		&model.Session{ID: 1, MachineID: 3, UserID: memUserID, WorkspaceID: 7, Status: "running", Model: "opus", Effort: "high", CreatedAt: now},
		&model.Session{ID: 2, MachineID: 3, UserID: memUserID + 1, WorkspaceID: 8, Status: "running", Model: "opus", CreatedAt: now},
	)
	repo := New(&mockDB{db: db})
	ctx := context.Background()

	if err := repo.RecordSessionOptions(ctx, 1, memUserID, "sonnet", ""); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordSessionOptions(ctx, 1, memUserID, "", "max"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordSessionOptions(ctx, 2, memUserID, "haiku", "low"); err != nil {
		t.Fatal(err)
	}
	var mine, theirs model.Session
	db.First(&mine, 1)
	db.First(&theirs, 2)
	if mine.Model != "sonnet" || mine.Effort != "max" {
		t.Errorf("session 1 runs %q at %q, want sonnet at max", mine.Model, mine.Effort)
	}
	if theirs.Model != "opus" || theirs.Effort != "" {
		t.Errorf("another person's session was written: %q at %q", theirs.Model, theirs.Effort)
	}
}

// Whether a session's agent asks is kept on the reporting machine's own
// session, which is answered; another machine's is neither written nor found.
func TestRecordSessionAsking(t *testing.T) {
	db := agentActivityDB(t, &model.Session{})
	now := time.Now().UTC().Truncate(time.Second)
	seed(t, db,
		&model.Session{ID: 1, MachineID: 3, UserID: memUserID, WorkspaceID: 7, Status: "running", CreatedAt: now},
		&model.Session{ID: 2, MachineID: 4, UserID: memUserID, WorkspaceID: 8, Status: "running", CreatedAt: now},
	)
	repo := New(&mockDB{db: db})
	ctx := context.Background()

	s, changed, err := repo.RecordSessionAsking(ctx, 1, 3, true)
	if err != nil || !s.Asking || s.WorkspaceID != 7 || !changed {
		t.Fatalf("session = %+v, changed = %v, err = %v", s, changed, err)
	}
	// Said again, as agentrqd does on each connection: nothing changed.
	if s, changed, err = repo.RecordSessionAsking(ctx, 1, 3, true); err != nil || !s.Asking || changed {
		t.Errorf("session = %+v, changed = %v, err = %v, want still asking, unchanged", s, changed, err)
	}
	if s, changed, err = repo.RecordSessionAsking(ctx, 1, 3, false); err != nil || s.Asking || !changed {
		t.Errorf("session = %+v, changed = %v, err = %v, want no longer asking", s, changed, err)
	}
	if _, _, err := repo.RecordSessionAsking(ctx, 2, 3, true); err == nil {
		t.Error("another machine's session was found")
	}
	var theirs model.Session
	db.First(&theirs, 2)
	if theirs.Asking {
		t.Error("another machine's session was written")
	}
}

func TestRecordSessionAsking_Fails(t *testing.T) {
	repo := New(&mockDB{db: agentActivityDB(t)})
	if _, _, err := repo.RecordSessionAsking(context.Background(), 1, 3, true); err == nil {
		t.Error("a database with no sessions table answered")
	}
}

// The first quiet heartbeat is the one the clock runs from; any that hears
// something stops it.
func TestRecordSessionActivity_KeepsSinceWhenItIsQuiet(t *testing.T) {
	db := agentActivityDB(t, &model.Session{})
	first := time.Now().UTC().Truncate(time.Second)
	seed(t, db, &model.Session{ID: 1, MachineID: 3, UserID: memUserID, WorkspaceID: 7, Status: "running", CreatedAt: first})
	repo := New(&mockDB{db: db})
	beat := func(quiet bool, at time.Time) *time.Time {
		t.Helper()
		if err := repo.RecordSessionActivity(context.Background(), 3, []model.SessionActivity{{SessionID: 1, LastOutputAt: at, Quiet: quiet, At: at}}); err != nil {
			t.Fatal(err)
		}
		var s model.Session
		db.First(&s, 1)
		return s.QuietSince
	}
	for i, at := range []time.Time{first, first.Add(time.Minute)} {
		if got := beat(true, at); got == nil || !got.Equal(first) {
			t.Errorf("beat %d: since %v, want %v", i, got, first)
		}
	}
	if got := beat(false, first.Add(2*time.Minute)); got != nil {
		t.Errorf("still since %v", got)
	}

	// Anew, what was kept is dropped; and each beat says when it was heard.
	beat(true, first)
	woke := first.Add(8 * time.Hour)
	if err := repo.RecordSessionActivity(context.Background(), 3, []model.SessionActivity{{SessionID: 1, LastOutputAt: woke, Quiet: true, At: woke, Anew: true}}); err != nil {
		t.Fatal(err)
	}
	var s model.Session
	db.First(&s, 1)
	if s.QuietSince == nil || !s.QuietSince.Equal(woke) || s.HeardAt == nil || !s.HeardAt.Equal(woke) {
		t.Errorf("since %v, heard %v, want both %v", s.QuietSince, s.HeardAt, woke)
	}
}

// What a quiet agent is judged by: the ongoing tasks of the agent's, and which
// of them have a request still to answer. Neither reaches another account.
func TestOngoingAgentTasksAndWhichAwaitAPerson(t *testing.T) {
	db := agentActivityDB(t, &model.Task{}, &model.Message{})
	pending, done := datatypes.JSON(`{"status":"pending"}`), datatypes.JSON(`{"status":"allow"}`)
	// The first was updated last: it comes first, whatever its id.
	at := time.Now()
	updated := map[int64]time.Time{1: at, 2: at.Add(-time.Hour), 3: at.Add(-2 * time.Hour)}
	for i, c := range []struct {
		ws, user         int64
		status, assignee string
		metadata         datatypes.JSON
	}{
		{7, memUserID, "ongoing", "agent", pending},
		{7, memUserID, "ongoing", "agent", pending},
		{8, memUserID, "ongoing", "agent", done},
		{9, memUserID, "completed", "agent", pending},
		{10, memUserID, "ongoing", "human", pending},
		{11, memUserID + 1, "ongoing", "agent", pending},
		{12, memUserID, "ongoing", "agent", pending},
	} {
		id := int64(i + 1)
		seed(t, db,
			&model.Task{ID: id, UserID: c.user, WorkspaceID: c.ws, Status: c.status, Assignee: c.assignee, AgentID: id * 10, UpdatedAt: updated[id]},
			&model.Message{ID: id, TaskID: id, UserID: c.user, Metadata: c.metadata})
	}
	repo := New(&mockDB{db: db})
	tasks, err := repo.ListOngoingAgentTasks(context.Background(), memUserID, []int64{7, 8, 9, 10, 11})
	got := []int64{}
	for _, task := range tasks {
		got = append(got, task.ID, task.WorkspaceID, task.AgentID)
	}
	if err != nil || !slices.Equal(got, []int64{1, 7, 10, 2, 7, 20, 3, 8, 30}) {
		t.Errorf("tasks = %v, %v", got, err)
	}
	waiting, err := repo.TasksAwaitingAPerson(context.Background(), memUserID, []int64{1, 2, 3, 6})
	slices.Sort(waiting)
	if err != nil || !slices.Equal(waiting, []int64{1, 2}) {
		t.Errorf("awaiting = %v, %v; want 1 and 2", waiting, err)
	}
}
