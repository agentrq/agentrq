// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The workspaces of the merge tests: of the account that moves, and of the one
// it goes to, each with a fork of one name and one of its own.
const (
	mgHere, mgHereFork, mgHereOnly    = int64(100), int64(101), int64(102)
	mgThere, mgThereFork, mgThereOnly = int64(200), int64(201), int64(202)
	mgHereSup, mgThereSup             = int64(110), int64(210)
	mgApartHere, mgApartThere         = int64(120), int64(220)
)

// mgSays names a memory and a skill that both workspaces have, and what only
// looks like them; mgSaysNow is that of the one taken in.
const (
	mgSays    = "/fix by memory://notes, skill://fix/a.md (/fix), not /app/fix, /fix/b or /fixed. /fix."
	mgSaysNow = "/fix-2 by memory://notes-merged.md, skill://fix-2/a.md (/fix-2), not /app/fix, /fix/b or /fixed. /fix-2."
)

// seedMerge has two accounts with a workspace "site", forked, a supervisor and
// a shared one each, and in every one of them what a workspace has.
func seedMerge(t *testing.T, db *gorm.DB) Repository {
	t.Helper()
	migrateAll(t, db)
	r := keptByAddOn(t, db)
	id := int64(100000)
	next := func() int64 { id++; return id }
	mustCreate(t, db, &model.User{ID: amFrom, Email: "a", Name: "a"}, &model.User{ID: amTo, Email: "b", Name: "b"},
		&model.Event{ID: 1, UserID: amFrom, Name: "done"}, &model.Event{ID: 2, UserID: amTo, Name: "done"},
		&model.Workflow{ID: 1, UserID: amFrom, Name: "w", StartEventID: 1}, &model.Workflow{ID: 2, UserID: amTo, Name: "w", StartEventID: 2},
		&model.Skill{ID: 1, UserID: amFrom, Name: "ship"}, &model.Skill{ID: 2, UserID: amTo, Name: "deploy"},
		&model.Machine{ID: 1, UserID: amFrom, Name: "m1", TokenHash: "h1"}, &model.Machine{ID: 2, UserID: amTo, Name: "m2", TokenHash: "h2"},
		&model.PanoDoc{ID: 1, UserID: amTo, Markdown: "- [ ] x [@site](/workspaces/" + b62(mgThere) + "/tasks/" + b62(mgThere*10) + ")", CreatedByWorkspaceID: mgThere, UpdatedByWorkspaceID: mgThere})
	for _, w := range []model.Workspace{
		{ID: mgHere, UserID: amFrom, Name: "site", Description: "of a", AllowAllCommands: true, SelfLearningLoopNote: "note a", WorkingDirectory: "/a"},
		{ID: mgHereFork, UserID: amFrom, Name: "fork", ForkOfID: mgHere, AllowAllCommands: true},
		{ID: mgHereOnly, UserID: amFrom, Name: "only a", ForkOfID: mgHere, AllowAllCommands: true},
		{ID: mgThere, UserID: amTo, Name: "site", Description: "of b", SelfLearningLoopNote: "note b", WorkingDirectory: "/b"},
		{ID: mgThereFork, UserID: amTo, Name: "fork", ForkOfID: mgThere},
		{ID: mgThereOnly, UserID: amTo, Name: "only b", ForkOfID: mgThere},
		{ID: mgHereSup, UserID: amFrom, Name: model.SupervisorWorkspaceName},
		{ID: mgThereSup, UserID: amTo, Name: model.SupervisorWorkspaceName},
		{ID: mgApartHere, UserID: amFrom, Name: "shared"},
		{ID: mgApartThere, UserID: amTo, Name: "shared"},
	} {
		own, event, skill, machine := int64(0), int64(1), int64(1), int64(1)
		if w.UserID == amTo {
			event, skill, machine = 2, 2, 2
		}
		content := w.ContentID()
		w.CreatedAt, w.UpdatedAt = dbT0, dbT0
		mustCreate(t, db, &w)
		own = w.ID * 10 // its task, and its schedule after it
		mustCreate(t, db,
			&model.Task{ID: own, UserID: w.UserID, WorkspaceID: w.ID, Title: "t", Status: "ongoing", Assignee: "agent", CreatedByWorkspaceID: w.ID, CreatedAt: dbT0, UpdatedAt: dbT0,
				Attachments: datatypes.JSON(`[{"id":"f","url":"/storage/artifacts/w-` + b62(content) + `/` + b62(own) + `/f"}]`)},
			&model.Task{ID: own + 1, UserID: w.UserID, WorkspaceID: w.ID, Title: "every day", Body: "go", Status: "cron", CronSchedule: "0 9 * * *", Assignee: "agent"},
			&model.Task{ID: own + 2, UserID: w.UserID, WorkspaceID: w.ID, Title: "of " + b62(w.ID), Body: mgSays, Status: "cron", CronSchedule: "0 9 * * *", Assignee: "agent"},
			&model.Task{ID: own + 3, UserID: w.UserID, WorkspaceID: w.ID, Title: "every day", Status: "notstarted", Assignee: "agent", ParentID: own + 1, CreatedAt: dbT0},
			&model.Message{ID: next(), TaskID: own, UserID: w.UserID, ByWorkspaceID: w.ID, Text: "hi"},
			&model.ToolCall{ID: next(), TaskID: own, WorkspaceID: w.ID},
			&model.TaskStateTransition{ID: next(), TaskID: own, WorkspaceID: w.ID, UserID: w.UserID, ByWorkspaceID: w.ID, ToState: model.TaskStateOngoing},
			&model.TaskLatency{TaskID: own, WorkspaceID: w.ID, UserID: w.UserID},
			&model.TaskAgentSession{ID: own},
			&model.EventTrigger{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, EventID: event, Title: "T", Body: mgSays},
			&model.WorkflowStep{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, WorkflowID: event, EventID: event, Title: "S", Body: mgSays},
			&model.PanoDocTask{ID: next(), DocID: 1, TaskID: own, WorkspaceID: w.ID, UserID: w.UserID},
			&model.Session{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, MachineID: machine, Status: "exited"},
			&model.PushSubscription{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Endpoint: "browser"},
			&model.Telemetry{UserID: w.UserID, WorkspaceID: content, Action: 1, OccurredAt: 5},
			&model.SlackTaskThread{TaskID: own, WorkspaceID: w.ID, SlackChannelID: "C" + b62(content)},
		)
		if w.ForkOfID != 0 {
			continue
		}
		mustCreate(t, db,
			&model.Memory{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Name: "memory.md", Content: "- [n](memory://notes.md) of " + b62(w.ID), Version: 3},
			&model.Memory{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Name: "notes.md", Content: "see memory://memory.md, " + b62(w.ID), Version: 1},
			&model.Memory{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Name: "m" + strings.ToLower(b62(w.ID)) + ".md", Content: "memory://notes", Version: 1},
			&model.Preset{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Name: "review", Body: b62(w.ID)},
			&model.WorkspaceSkill{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, SkillID: skill},
			&model.Skill{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Name: "fix"},
			&model.ForkFolder{UserID: w.UserID, WorkspaceID: w.ID, MachineID: machine},
			&model.SiteShare{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Origin: "https://" + b62(w.ID)},
			&model.SlackWorkspaceLink{WorkspaceID: w.ID, SlackChannelID: "C" + b62(w.ID), AccessToken: "t" + b62(w.ID)},
			&model.WorkspaceGitSync{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, Repo: b62(w.ID)},
			&model.HourlyTelemetry{PeriodStart: 1, UserID: w.UserID, WorkspaceID: w.ID, Action: 1, Count: 3},
			&model.HourlyTaskLatency{PeriodStart: 1, UserID: w.UserID, WorkspaceID: w.ID, Metric: 1, Count: 2, Sum: 4, Min: 1, Max: 3},
		)
	}
	return r
}

// keepShared is an add-on that leaves the two shared workspaces apart.
func keepShared(_ *gorm.DB, merges []model.WorkspaceMerge) ([]int64, error) {
	return []int64{mgApartHere}, nil
}

// mergeRequest is amRequest with the list as the person sees it now.
func mergeRequest(t *testing.T, r Repository) model.AccountMoveRequest {
	t.Helper()
	m := amRequest
	m.Apart = keepShared
	id := int64(900000)
	m.NextID = func() int64 { id++; return id }
	var err error
	if m.Merges, err = r.AccountMerges(context.Background(), amFrom, amTo, m.Apart); err != nil {
		t.Fatal(err)
	}
	return m
}

func runMerge(t *testing.T, r Repository) model.MovedAccount {
	t.Helper()
	ctx := context.Background()
	m := mergeRequest(t, r)
	if err := r.HoldAccountMove(ctx, m, time.Now().Add(time.Minute), allowed); err != nil {
		t.Fatalf("hold: %v", err)
	}
	out, err := r.MoveAccount(ctx, m, time.Now().Add(-time.Minute), allowed, nobodyUsed)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if done, err := r.FollowAccountMove(ctx, amFrom); err != nil || !done {
		t.Fatalf("follow: %v, done %v", err, done)
	}
	return out
}

// rowsKept counts the rows of every table that a merge takes none from.
func rowsKept(db *gorm.DB) map[string]int64 {
	out := map[string]int64{}
	for _, m := range []any{&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.EventTrigger{}, &model.WorkflowStep{}, &model.Preset{}, &model.Skill{},
		&model.WorkspaceSkill{}, &model.SiteShare{}, &model.Telemetry{}, &model.PanoDocTask{}, &model.Session{}, &model.ForkFolder{}} {
		out[modelName(m)] = countRows(db, m, "1 = 1")
	}
	return out
}

// The merge from start to end: one workspace of each name with what was in both.
func TestMergeWorkspaces(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r := seedMerge(t, db)
		before := rowsKept(db)

		got := mergeRequest(t, r).Merges
		want := []model.WorkspaceMerge{
			{WorkspaceID: mgHere, OtherID: mgThere, Name: "site", AllowsAll: true},
			{WorkspaceID: mgHereFork, OtherID: mgThereFork, Name: "fork", ForkOfID: mgHere, AllowsAll: true},
			{WorkspaceID: mgHereSup, OtherID: mgThereSup, Name: model.SupervisorWorkspaceName},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("the list is %+v, want %+v", got, want)
		}
		out := runMerge(t, r)
		if !slices.Equal(out.Merged, want) || len(out.SlackLinks) != 2 || !slices.Equal(out.Forks, []int64{mgThereFork, mgThereOnly}) || out.DeletedWorkspaceID != 0 || out.RenamedWorkspaceID != 0 {
			t.Errorf("answered %+v", out)
		}
		checkMerged(t, db, r, before)
	})
}

// checkMerged is how the accounts of seedMerge look once they are merged.
func checkMerged(t *testing.T, db *gorm.DB, r Repository, before map[string]int64) {
	t.Helper()
	ctx := context.Background()
	var left []int64
	db.Model(&model.Workspace{}).Where("user_id = ?", amTo).Order("id").Pluck("id", &left)
	if !slices.Equal(left, []int64{mgHere, mgHereFork, mgHereOnly, mgHereSup, mgApartHere, mgThereOnly, mgApartThere}) {
		t.Errorf("the workspaces are %v", left)
	}
	for name, n := range rowsKept(db) {
		if n != before[name] {
			t.Errorf("%s has %d rows, and had %d", name, n, before[name])
		}
	}
	for _, m := range workspaceIDTables {
		if n := countRows(db, freshModel(m), "workspace_id IN ?", []int64{mgThere, mgThereFork, mgThereSup}); n != 0 {
			t.Errorf("%d rows of %s still name a workspace that is gone", n, modelName(m))
		}
	}
	for name, n := range map[string]int64{
		"messages by a workspace that is gone":    countRows(db, &model.Message{}, "by_workspace_id IN ?", []int64{mgThere, mgThereFork, mgThereSup}),
		"changes by a workspace that is gone":     countRows(db, &model.TaskStateTransition{}, "by_workspace_id IN ?", []int64{mgThere, mgThereFork, mgThereSup}),
		"tasks delegated by one that is gone":     countRows(db, &model.Task{}, "created_by_workspace_id IN ?", []int64{mgThere, mgThereFork, mgThereSup}),
		"docs written by one that is gone":        countRows(db, &model.PanoDoc{}, "created_by_workspace_id = ? OR updated_by_workspace_id = ?", mgThere, mgThere),
		"docs that link to one that is gone":      countRows(db, &model.PanoDoc{}, "markdown LIKE ?", "%"+b62(mgThere)+"/tasks%"),
		"merges still following":                  countRows(db, &model.MergedWorkspace{}, "following = ?", true),
		"sessions of a taken task's agent":        countRows(db, &model.TaskAgentSession{}, "id IN ?", []int64{mgThere * 10, mgThereFork * 10}),
		"taken tasks an agent seems to be on":     countRows(db, &model.Task{}, "id IN ? AND status <> ?", []int64{mgThere * 10, mgThereFork * 10}, "notstarted"),
		"Slack threads in the channel that ended": countRows(db, &model.SlackTaskThread{}, "slack_channel_id = ? AND task_id = ?", "C"+b62(mgThere), mgThere*10),
	} {
		if n != 0 {
			t.Errorf("%s: %d", name, n)
		}
	}

	// A schedule both had is one; those that differ are two.
	var schedules []string
	db.Model(&model.Task{}).Where("workspace_id = ? AND status = ?", mgHere, "cron").Order("id").Pluck("title", &schedules)
	if !slices.Equal(schedules, []string{"every day", "of " + b62(mgHere), "of " + b62(mgThere)}) {
		t.Errorf("the schedules are %v", schedules)
	}
	if n := countRows(db, &model.Task{}, "workspace_id = ? AND title = ? AND status = ?", mgHere, "every day", "notstarted"); n != 1 {
		t.Errorf("%d runs of the schedule both had wait, want 1", n)
	}

	// The settings are those of the one that moved, for the forks too.
	var site, fork model.Workspace
	db.Take(&site, mgHere)
	db.Take(&fork, mgThereOnly)
	if site.Description != "of a" || !site.AllowAllCommands || fork.ForkOfID != mgHere || !fork.AllowAllCommands || fork.SelfLearningLoopNote != "note a" {
		t.Errorf("the workspace is %+v, and the other's fork %+v", site, fork)
	}

	// Its folder is on the other's machine.
	if fork.MadeFromDirectory != "/b" {
		t.Errorf("the other's fork is made from %q", fork.MadeFromDirectory)
	}
	// What is still to do names the memory and the skill it named, in the forks
	// too: in the one merged with its like, and in the one that is only w's now.
	for what, m := range map[string]any{"task": &model.Task{}, "trigger": &model.EventTrigger{}, "step": &model.WorkflowStep{}} {
		for id, want := range map[int64][2]int64{mgHere: {1, 1}, mgHereFork: {1, 1}, mgHereOnly: {1, 0}, mgThereOnly: {0, 1}} {
			old, now := countRows(db, m, "workspace_id = ? AND body = ?", id, mgSays), countRows(db, m, "workspace_id = ? AND body = ?", id, mgSaysNow)
			if old != want[0] || now != want[1] {
				t.Errorf("%d rows of a %s in %d have the old names and %d the new, want %v", old, what, id, now, want)
			}
		}
	}

	memories := map[string]string{}
	var all []model.Memory
	db.Where("workspace_id = ?", mgHere).Find(&all)
	for _, m := range all {
		memories[m.Name] = m.Content
	}
	index := memories["memory.md"]
	for _, say := range []string{"memory://notes.md) of " + b62(mgHere), "memory://notes-merged.md) of " + b62(mgThere), "memory://settings-merged.md"} {
		if !strings.Contains(index, say) {
			t.Errorf("the index says %q, without %q", index, say)
		}
	}
	if len(memories) != 6 || memories["notes.md"] != "see memory://memory.md, "+b62(mgHere) || memories["notes-merged.md"] != "see memory://memory.md, "+b62(mgThere) ||
		memories["m"+strings.ToLower(b62(mgThere))+".md"] != "memory://notes-merged.md" {
		t.Errorf("the memories are %v", memories)
	}
	for _, say := range []string{"of b", "note b", "/b", "- fix is fix-2 here"} {
		if !strings.Contains(memories["settings-merged.md"], say) {
			t.Errorf("the other's settings are kept as %q, without %q", memories["settings-merged.md"], say)
		}
	}

	// Statistics add up.
	var hour model.HourlyTelemetry
	var latency model.HourlyTaskLatency
	db.Where("workspace_id = ?", mgHere).Take(&hour)
	db.Where("workspace_id = ?", mgHere).Take(&latency)
	if hour.Count != 6 || latency.Count != 4 || latency.Sum != 8 {
		t.Errorf("the hour counts %d, its latencies %+v", hour.Count, latency)
	}

	// What was where, and where the old id leads.
	if into, err := r.MergedInto(ctx, mgThere, amTo); err != nil || into != mgHere {
		t.Errorf("the other's id leads to %d: %v", into, err)
	}
	if _, err := r.MergedInto(ctx, mgThere, amFrom); !errors.Is(err, ErrNotFound) {
		t.Errorf("for somebody else: %v", err)
	}
	records, err := r.ListMergedWorkspaces(ctx, amTo)
	if err != nil || len(records) != 3 {
		t.Fatalf("%d records: %v", len(records), err)
	}
	// An add-on that wrote under the other's id meanwhile finds where it went.
	resets, err := r.ListWorkspaceIDResets(ctx, records[0].MergedAt)
	if err != nil || len(resets) != 3 || resets[0].OldID != mgThere || resets[0].NewID != mgHere || resets[0].UserID != amTo {
		t.Errorf("the id resets are %+v: %v", resets, err)
	}
	if resets, err := r.ListWorkspaceIDResets(ctx, time.Now().Add(time.Hour)); err != nil || len(resets) != 0 {
		t.Errorf("later there are %+v: %v", resets, err)
	}
	var taken model.MergedContents
	if err := json.Unmarshal([]byte(records[0].Taken), &taken); err != nil || records[0].OtherDescription != "of b" || records[0].Description != "of a" ||
		len(taken.Tasks) != 4 || !slices.Equal(taken.Skills, []model.MergedName{{From: "fix", To: "fix-2"}}) || !slices.Equal(taken.EndedSchedules, []string{b62(mgThere*10 + 1)}) ||
		!slices.Contains(taken.Memories, model.MergedName{From: "notes.md", To: "notes-merged.md"}) {
		t.Errorf("the record is %+v, %+v: %v", records[0], taken, err)
	}
}

// b62 is an id as the API writes it.
func b62(id int64) string { return monoflake.ID(id).String() }

// Whichever statement fails, every row is as it was, and the same move done
// again from its start ends as one that never failed. What follows a merge goes
// on from wherever a server stopped.
func TestMergeWorkspaces_IsAllOrNothing(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r := seedMerge(t, db)
		ctx := context.Background()
		if err := db.Model(&model.Workspace{}).Where("id = ?", mgHereSup).UpdateColumn("archived_at", dbT0).Error; err != nil {
			t.Fatal(err)
		}
		before, m := rowsKept(db), mergeRequest(t, r)
		failEach(t, db, func() error { _, err := r.AccountMerges(ctx, amFrom, amTo, m.Apart); return err }, func(int) {})
		failEach(t, db, func() error { return r.HoldAccountMove(ctx, m, time.Now().Add(time.Hour), allowed) }, func(int) {})
		rows := everyRow(t, db)
		failEach(t, db, func() error {
			_, err := r.MoveAccount(ctx, m, time.Now().Add(-time.Minute), allowed, nobodyUsed)
			return err
		}, func(n int) {
			after := everyRow(t, db)
			for table, want := range rows {
				if !slices.Equal(after[table], want) {
					t.Fatalf("statement %d of the move failed, and %s is\n%v, want\n%v", n, table, after[table], want)
				}
			}
		})
		// Undone each time, so every one of its statements has its turn to fail.
		undone := errors.New("undone")
		failEach(t, db, func() error {
			err := db.Transaction(func(tx *gorm.DB) error {
				// A savepoint that fails says nothing, and none is made outside a test.
				tx = tx.Session(&gorm.Session{DisableNestedTransaction: true})
				return cmp.Or(NewWithAccounts(&mockDB{db: tx}, func() addon.Accounts { return keptAccounts }).(*repository).followMerges(ctx, amFrom), undone)
			})
			if errors.Is(err, undone) {
				return nil
			}
			return err
		}, func(int) {})
		failEach(t, db, func() error { return r.(*repository).settleMoves(ctx, amFrom) }, func(int) {})
		checkMerged(t, db, r, before)
		failEach(t, db, func() error { _, err := r.MergedInto(ctx, mgThere, amTo); return err }, func(int) {})
		failEach(t, db, func() error { _, err := r.ListMergedWorkspaces(ctx, amTo); return err }, func(int) {})
		failEach(t, db, func() error { _, err := r.ListWorkspaceIDResets(ctx, time.Time{}); return err }, func(int) {})
		if ids, err := r.MergedWorkspaceIDs(ctx, mgHere); err != nil || !slices.Equal(ids, []int64{mgThere}) {
			t.Errorf("merged into the one: %v, %v", ids, err)
		}
	})
}

func TestSameNamed(t *testing.T) {
	gone := time.Now()
	all := []model.Workspace{
		{ID: 1, UserID: 1, Name: "Site"}, {ID: 2, UserID: 2, Name: "site"}, // not one name
		{ID: 3, UserID: 1, Name: "app", ArchivedAt: &gone}, {ID: 4, UserID: 1, Name: "app"}, {ID: 5, UserID: 1, Name: "app"},
		{ID: 6, UserID: 2, Name: "app", ArchivedAt: &gone}, {ID: 7, UserID: 2, Name: "other"},
		{ID: 8, UserID: 2, Name: "twice"}, {ID: 9, UserID: 2, Name: "twice"},
		{ID: 10, UserID: 1, Name: "f", ForkOfID: 4}, {ID: 11, UserID: 2, Name: "f", ForkOfID: 6},
		{ID: 12, UserID: 1, Name: "app", ForkOfID: 4}, {ID: 13, UserID: 2, Name: "f", ForkOfID: 7},
	}
	want := []model.WorkspaceMerge{{WorkspaceID: 4, OtherID: 6, Name: "app"}, {WorkspaceID: 10, OtherID: 11, Name: "f", ForkOfID: 4}}
	if got := sameNamed(all, 1, 2); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Only what the person saw is merged, and only where every add-on agrees.
func TestMergeWorkspaces_OnlyWhatWasAgreed(t *testing.T) {
	db, _ := crudDB(t)
	r := seedMerge(t, db)
	ctx, soon := context.Background(), time.Now().Add(time.Minute)
	m := mergeRequest(t, r)
	hold := func(m model.AccountMoveRequest) error { return r.HoldAccountMove(ctx, m, soon, allowed) }
	none, terms := m, m
	none.Merges = nil
	terms.Merges = slices.Clone(m.Merges)
	terms.Merges[0].AllowsAll = false
	for name, tc := range map[string]model.AccountMoveRequest{"none": none, "other terms": terms} {
		if err := hold(tc); !errors.Is(err, ErrMergesChanged) {
			t.Errorf("with %s agreed: %v", name, err)
		}
	}
	no := errors.New("no")
	asked := m
	asked.Apart = func(*gorm.DB, []model.WorkspaceMerge) ([]int64, error) { return nil, no }
	if err := hold(asked); !errors.Is(err, no) {
		t.Errorf("an add-on that cannot say: %v", err)
	}
	if _, err := r.AccountMerges(ctx, amFrom, 99, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("with no such account: %v", err)
	}
	// A fork is left apart with its parent, and by itself.
	for id, want := range map[int64]int{mgHere: 1, mgHereFork: 2} {
		if got, err := r.AccountMerges(ctx, amFrom, amTo, func(*gorm.DB, []model.WorkspaceMerge) ([]int64, error) { return []int64{id, mgApartHere}, nil }); err != nil || len(got) != want {
			t.Errorf("with %d apart: %+v, %v", id, got, err)
		}
	}
	// Renamed between the yes and the move.
	if err := hold(m); err != nil {
		t.Fatal(err)
	}
	move := func() error {
		_, err := r.MoveAccount(ctx, m, time.Now().Add(-time.Minute), allowed, nobodyUsed)
		return err
	}
	db.Model(&model.Workspace{}).Where("id = ?", mgThere).UpdateColumn("name", "web")
	if err := move(); !errors.Is(err, ErrMergesChanged) {
		t.Errorf("renamed since: %v", err)
	}
	db.Model(&model.Workspace{}).Where("id = ?", mgThere).UpdateColumn("name", "site")
	// An agent of a workspace that takes part is stopped too, and only such.
	now := time.Now().UTC()
	db.Model(&model.Machine{}).Where("1 = 1").UpdateColumns(map[string]any{"enabled": true, "last_seen_at": now})
	mustCreate(t, db, &model.Session{ID: 1, UserID: amTo, WorkspaceID: mgThere, MachineID: 2, Status: "running"},
		&model.Session{ID: 2, UserID: amTo, WorkspaceID: mgThereOnly, MachineID: 2, Status: "running"})
	agents, err := r.StopAccountAgents(ctx, amFrom, []int64{mgThere})
	if err != nil || len(agents) != 1 || agents[0].SessionID != 1 {
		t.Errorf("asked to stop: %+v, %v", agents, err)
	}
	if err := move(); !errors.Is(err, ErrAgentRunning) {
		t.Errorf("with one running: %v", err)
	}
	db.Model(&model.Session{}).Where("id = 1").UpdateColumn("status", "exited")
	// An add-on that keeps rows on workspaces and knows no merge.
	moved := func(*gorm.DB, int64, int64, int64) error { return nil }
	t.Cleanup(func() { SetHooks(nil) })
	SetHooks([]addon.Hooks{{WorkspaceMoved: moved}})
	if err := move(); !errors.Is(err, ErrMergeNotKnown) {
		t.Errorf("with an add-on that knows no merge: %v", err)
	}
	for name, h := range map[string]addon.Hooks{
		"the merge": {WorkspaceMerged: func(*gorm.DB, int64, int64, int64) error { return no }},
		"the move":  {AccountMoved: func(*gorm.DB, int64, int64) error { return no }},
	} {
		SetHooks([]addon.Hooks{h})
		if err := move(); !errors.Is(err, no) {
			t.Errorf("with an add-on that refuses %s: %v", name, err)
		}
	}
	var told [][3]int64
	SetHooks([]addon.Hooks{{WorkspaceMoved: moved, WorkspaceMerged: func(tx *gorm.DB, userID, workspaceID, otherID int64) error {
		told = append(told, [3]int64{userID, workspaceID, otherID})
		if countRows(tx, &model.Workspace{}, "id = ?", otherID) != 1 {
			t.Errorf("%d is gone before the add-on is told", otherID)
		}
		return nil
	}}})
	if err := move(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, [][3]int64{{amTo, mgHere, mgThere}, {amTo, mgHereFork, mgThereFork}, {amTo, mgHereSup, mgThereSup}}) {
		t.Errorf("the add-on was told %v", told)
	}
	if countRows(db, &model.Session{}, "id = 2 AND stop_asked = ?", true) != 0 {
		t.Error("an agent that takes no part was stopped")
	}
}

// What the moved one has not is taken from the other, and it is open when
// either was.
func TestMergeWorkspaces_TakesWhatItHasNot(t *testing.T) {
	db, _ := crudDB(t)
	r := seedMerge(t, db)
	for _, m := range []any{&model.SlackWorkspaceLink{}, &model.WorkspaceGitSync{}, &model.Memory{}} {
		if err := db.Where("workspace_id = ?", mgHere).Delete(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&model.Workspace{}).Where("id = ?", mgHere).UpdateColumn("archived_at", dbT0)
	// Two alike with a file each are two, and a run nobody waits beside stays.
	file := datatypes.JSON(`[{"id":"x"}]`)
	for _, id := range []int64{mgHereSup, mgThereSup} {
		db.Model(&model.Task{}).Where("id = ?", id*10+1).UpdateColumn("attachments", file)
	}
	db.Where("id = ?", mgHere*10+3).Delete(&model.Task{})
	out := runMerge(t, r)
	if len(out.SlackLinks) != 1 {
		t.Errorf("%d Slack links ended, want the supervisor's", len(out.SlackLinks))
	}
	var w model.Workspace
	var link model.SlackWorkspaceLink
	var sync model.WorkspaceGitSync
	db.Take(&w, mgHere)
	db.Where("workspace_id = ?", mgHere).Find(&link)
	db.Where("workspace_id = ?", mgHere).Find(&sync)
	if w.ArchivedAt != nil || w.UnarchivedAt == nil || link.SlackChannelID != "C"+b62(mgThere) || sync.Repo != b62(mgThere) {
		t.Errorf("it is %+v, linked %+v, synced %+v", w, link, sync)
	}
	if n := countRows(db, &model.Task{}, "workspace_id = ? AND title = ? AND status = ?", mgHereSup, "every day", "cron"); n != 2 {
		t.Errorf("%d schedules with a file of their own, want both", n)
	}
	if n := countRows(db, &model.Task{}, "workspace_id = ? AND title = ? AND status = ?", mgHere, "every day", "notstarted"); n != 1 {
		t.Errorf("%d runs wait, want the only one", n)
	}
	var index model.Memory
	db.Where("workspace_id = ? AND name = ?", mgHere, "memory.md").Take(&index)
	if !strings.HasPrefix(index.Content, "- [n](memory://notes.md) of "+b62(mgThere)) || !strings.Contains(index.Content, "settings-merged.md") {
		t.Errorf("the only index is %q", index.Content)
	}
}

// Every memory of both is there, each link leads to what it led to, and an
// index is never longer than one may be saved.
func TestMergeMemories(t *testing.T) {
	db, _ := crudDB(t)
	now := time.Now().UTC()
	id := int64(500)
	next := func() int64 { id++; return id }
	type rows = map[string]string
	long := strings.Repeat("x", 9<<10)
	for i, tc := range []struct {
		name         string
		w, other     model.Workspace
		mine, theirs rows
		want         rows
	}{
		{name: "nothing"},
		{name: "one name, and one under which it was merged before", mine: rows{"a.md": "1", "a-merged.md": "2"}, theirs: rows{"a.md": "3", "b.md": "memory://a memory://A.md memory://ab"},
			want: rows{"a.md": "1", "a-merged.md": "2", "a-merged-2.md": "3", "b.md": "memory://a-merged-2.md memory://a-merged-2.md memory://ab"}},
		{name: "a long name", mine: rows{"abcdefghijklmnopqrstuvwxyzabc.md": "1"}, theirs: rows{"abcdefghijklmnopqrstuvwxyzabc.md": "2"},
			want: rows{"abcdefghijklmnopqrstuvwxyzabc.md": "1", "abcdefghijklmnopqrstuv-merged.md": "2"}},
		{name: "indexes too long for one", mine: rows{"memory.md": long, "a.md": ""}, theirs: rows{"memory.md": long + "memory://a.md", "b.md": "memory://memory.md", "a.md": ""},
			want: rows{"memory.md": long + "\n\n- [Index of the workspace merged into this one](memory://memory-merged.md)\n", "memory-merged.md": long + "memory://a-merged.md", "b.md": "memory://memory-merged.md", "a.md": "", "a-merged.md": ""}},
		{name: "only the other's index", mine: rows{"a.md": "1"}, theirs: rows{"memory.md": "memory://a.md", "a.md": "2"},
			want: rows{"memory.md": "memory://a-merged.md", "a.md": "1", "a-merged.md": "2"}},
		{name: "settings that are the same", w: model.Workspace{Description: "d"}, other: model.Workspace{Description: "d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, other := tc.w, tc.other
			w.ID, other.ID, w.UserID = int64(1000+2*i), int64(1001+2*i), 1
			for name, text := range tc.mine {
				mustCreate(t, db, &model.Memory{ID: next(), UserID: 1, WorkspaceID: w.ID, Name: name, Content: text, Version: 1})
			}
			for name, text := range tc.theirs {
				mustCreate(t, db, &model.Memory{ID: next(), UserID: 1, WorkspaceID: other.ID, Name: name, Content: text, Version: 1})
			}
			moved, err := mergeMemories(db, w, other, renames{memories: map[string]string{}}, next, now)
			if err != nil || len(moved) != len(tc.theirs) {
				t.Fatalf("moved %+v: %v", moved, err)
			}
			got := rows{}
			var all []model.Memory
			db.Where("workspace_id IN ?", []int64{w.ID, other.ID}).Find(&all)
			for _, m := range all {
				got[m.Name] = m.Content
				if m.WorkspaceID != w.ID {
					t.Errorf("%s is left behind", m.Name)
				}
			}
			if tc.want == nil {
				tc.want = rows{}
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("the memories are %v, want %v", got, tc.want)
			}
		})
	}
	// Settings alone make an index too.
	w, other := model.Workspace{ID: 2000, UserID: 1}, model.Workspace{ID: 2001, UserID: 1, Name: "site", Description: "theirs"}
	if _, err := mergeMemories(db, w, other, renames{memories: map[string]string{}}, next, now); err != nil {
		t.Fatal(err)
	}
	var index model.Memory
	if err := db.Where("workspace_id = ? AND name = ?", 2000, "memory.md").Take(&index).Error; err != nil || index.Content != "- [Settings of the workspace merged into this one](memory://settings-merged.md)\n" {
		t.Errorf("the index is %q: %v", index.Content, err)
	}
}

// Between the move and the end of what follows, the merged workspace may be
// given a new id, or be deleted.
func TestMergeWorkspaces_ChangedBeforeAllFollowed(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r Repository) error
		into   int64
	}{
		"a new id": {func(r Repository) error {
			_, err := r.ResetWorkspaceID(context.Background(), mgHere, 999, amTo)
			return err
		}, 999},
		"deleted": {func(r Repository) error { _, err := r.DeleteWorkspace(context.Background(), mgHere, amTo); return err }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := crudDB(t)
			r := seedMerge(t, db)
			ctx, m := context.Background(), mergeRequest(t, r)
			if err := r.HoldAccountMove(ctx, m, time.Now().Add(time.Minute), allowed); err != nil {
				t.Fatal(err)
			}
			if _, err := r.MoveAccount(ctx, m, time.Now().Add(-time.Minute), allowed, nobodyUsed); err != nil {
				t.Fatal(err)
			}
			if err := tc.change(r); err != nil {
				t.Fatal(err)
			}
			if _, err := r.FollowAccountMove(ctx, amFrom); err != nil {
				t.Fatal(err)
			}
			into, err := r.MergedInto(ctx, mgThere, amTo)
			if into != tc.into || (err == nil) != (tc.into != 0) {
				t.Errorf("the other's id leads to %d: %v", into, err)
			}
			calls := countRows(db, &model.ToolCall{}, "workspace_id = ?", tc.into)
			if left := countRows(db, &model.ToolCall{}, "workspace_id = ?", mgThere); left != 0 && tc.into != 0 || tc.into != 0 && calls != 2 {
				t.Errorf("%d tool calls followed, %d are left", calls, left)
			}
		})
	}
}

// A task written by somebody who read the workspace before it was merged is in
// none, so it is refused.
func TestMergeWorkspaces_RefusesALateTask(t *testing.T) {
	db, _ := crudDB(t)
	r := seedMerge(t, db)
	runMerge(t, r)
	if _, err := r.CreateTask(context.Background(), model.Task{ID: 1, UserID: amTo, WorkspaceID: mgThere, Title: "late", Status: "notstarted"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a late task: %v", err)
	}
	// One that waits for a task which is in the other workspace by now.
	late := model.Task{ID: 3, UserID: amTo, WorkspaceID: mgThere, Title: "late", Status: "notstarted", BlockerTaskIDs: []int64{mgThere * 10}}
	if _, err := r.CreateTask(context.Background(), late); !errors.Is(err, ErrNotFound) {
		t.Errorf("a late task that waits: %v", err)
	}
	// The scheduler read the schedule before the merge, and makes its run after.
	run := model.Task{ID: 2, UserID: amTo, WorkspaceID: mgThere, ParentID: mgThere*10 + 2, Title: "late", Status: "notstarted"}
	if made, err := r.SystemCreateCronRun(context.Background(), run); made || !errors.Is(err, ErrNotFound) || countRows(db, &model.Task{}, "id = 2") != 0 {
		t.Errorf("a late run was made: %v, %v", made, err)
	}
}

// An archived workspace's schedules and waiting tasks don't start because the
// other is in use, whichever of the two it is.
func TestMergeWorkspaces_PausesWhatAnArchivedOneHad(t *testing.T) {
	waiting := []string{"cron", "notstarted"}
	for _, archived := range []int64{mgHere, mgThere} {
		db, _ := crudDB(t)
		r := seedMerge(t, db)
		// Only the one of this round is archived.
		if err := db.Model(&model.Workspace{}).Where("id IN ?", []int64{mgHere, mgThere}).UpdateColumn("archived_at", nil).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Workspace{}).Where("id = ?", archived).UpdateColumn("archived_at", time.Now()).Error; err != nil {
			t.Fatal(err)
		}
		var ids []int64
		if err := db.Model(&model.Task{}).Where("workspace_id = ? AND (status = 'cron' OR status IN ? AND assignee = ?)", archived, []string{"notstarted", "ongoing"}, "agent").Pluck("id", &ids).Error; err != nil {
			t.Fatal(err)
		}
		other := countRows(db, &model.Task{}, "workspace_id = ? AND status = ?", mgHere+mgThere-archived, "cron")
		runMerge(t, r)
		if n := countRows(db, &model.Task{}, "id IN ? AND status IN ?", ids, waiting); len(ids) == 0 || n != 0 {
			t.Errorf("%d archived: %d of %d still wait to run", archived, n, len(ids))
		}
		if n := countRows(db, &model.Task{}, "id IN ? AND status = ?", ids, pausedStatus); n == 0 {
			t.Errorf("%d archived: nothing is paused", archived)
		}
		if n := countRows(db, &model.Task{}, "workspace_id = ? AND status = ?", mgHere, "cron"); n != other {
			t.Errorf("%d archived: %d schedules run, want the %d of the one in use", archived, n, other)
		}
	}
}

func TestAllowsMore(t *testing.T) {
	tools := func(all bool, list string) model.Workspace {
		return model.Workspace{AllowAllCommands: all, AutoAllowedTools: []byte(list)}
	}
	for i, tc := range []struct {
		w, other model.Workspace
		want     bool
	}{
		{tools(true, ""), tools(false, ""), true},
		{tools(true, ""), tools(true, ""), false},
		{tools(false, `["Bash"]`), tools(true, ""), false},
		{tools(false, `["Bash","Read"]`), tools(false, `["Read"]`), true},
		{tools(false, `["Read"]`), tools(false, `["Bash","Read"]`), false},
		{tools(false, ""), tools(false, ""), false},
	} {
		if got := allowsMore(tc.w, tc.other); got != tc.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}

// What the other's agent was at is not ended, though the schedule it is of is.
func TestMergeWorkspaces_KeepsARunUnderWay(t *testing.T) {
	db, _ := crudDB(t)
	r := seedMerge(t, db)
	run := mgThere*10 + 3
	if err := db.Model(&model.Task{}).Where("id = ?", run).UpdateColumn("status", "ongoing").Error; err != nil {
		t.Fatal(err)
	}
	runMerge(t, r)
	if countRows(db, &model.Task{}, "id = ? AND status = ?", run, "notstarted") != 1 {
		t.Error("the run under way does not wait for the agent")
	}
}

// Once a fork is merged into its parent, what was merged into the fork before is
// in the parent.
func TestMergeWorkspaces_ThenItsFork(t *testing.T) {
	db, _ := crudDB(t)
	r := seedMerge(t, db)
	runMerge(t, r)
	if err := db.Model(&model.Task{}).Where("workspace_id = ?", mgHereFork).UpdateColumn("status", "completed").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := r.MergeForkIntoParent(context.Background(), mgHereFork, mgHere); err != nil {
		t.Fatal(err)
	}
	if into, err := r.MergedInto(context.Background(), mgThereFork, amTo); err != nil || into != mgHere {
		t.Errorf("the fork's id leads to %d: %v", into, err)
	}
}

func TestMoveAccount_RenamedSkills(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r := seedMerge(t, db)
		const before = "/release skill://release/a.md /usr/release /local /team"
		const after = "/release-2 skill://release-2/a.md /usr/release /local /team"
		const scoped = after + "-2"
		mustCreate(t, db,
			&model.Workspace{ID: 121, UserID: amFrom, Name: "child", ForkOfID: mgApartHere},
			&model.Task{ID: 1210, WorkspaceID: 121, UserID: amFrom, Status: "notstarted"},
			&model.Task{ID: 1234, WorkspaceID: mgHere, UserID: amFrom, Status: "completed"},
			&model.Skill{ID: 3, UserID: amFrom, Name: "release"},
			&model.Skill{ID: 4, UserID: amTo, Name: "release"},
			&model.Skill{ID: 5, UserID: amFrom, Name: "local", WorkspaceID: mgHere},
			&model.Skill{ID: 6, UserID: amTo, Name: "local", WorkspaceID: mgHere},
			&model.Skill{ID: 7, UserID: amFrom, Name: "team", TeamWorkspaceID: mgApartHere},
			&model.Skill{ID: 8, UserID: amTo, Name: "team", TeamWorkspaceID: mgApartHere},
			&model.Preset{ID: 1, UserID: amFrom, Name: "account"})
		for m, col := range map[any]string{&model.Workspace{}: "description", &model.Task{}: "body", &model.Message{}: "text", &model.EventTrigger{}: "body", &model.WorkflowStep{}: "body", &model.Memory{}: "content", &model.Preset{}: "body", &model.Skill{}: "description"} {
			if err := db.Model(m).Where("id > 0").UpdateColumn(col, before).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Model(&model.Workspace{}).Where("id > 0").UpdateColumn("self_learning_loop_note", before).Error; err != nil {
			t.Fatal(err)
		}
		runMerge(t, r)
		check := func(m any, col, where string, id int64, want string) {
			t.Helper()
			var got string
			if err := db.Model(m).Select(col).Where(where, id).Take(&got).Error; err != nil || got != want {
				t.Errorf("%T %d %s = %q, %v, want %q", m, id, col, got, err, want)
			}
		}
		local := strings.Replace(after, "/local", "/local-2", 1)
		for id, want := range map[int64]string{mgHere: local, mgHereFork: after, mgHereOnly: after, mgApartHere: scoped, 121: after, mgThere: before, mgThereFork: before, mgThereOnly: before, mgApartThere: before} {
			check(&model.Task{}, "body", "id = ?", id*10, want)
		}
		check(&model.Task{}, "body", "id = ?", 1234, before)
		check(&model.Task{}, "body", "id = ?", mgHere*10+2, local)
		check(&model.Message{}, "text", "task_id = ?", mgHere*10, before)
		check(&model.Skill{}, "description", "id = ?", 1, after)
		check(&model.Skill{}, "description", "id = ?", 2, before)
		check(&model.Preset{}, "body", "id = ?", 1, after)
		check(&model.Memory{}, "content", "workspace_id = ? AND name = 'notes.md'", mgHere, local)
		check(&model.Memory{}, "content", "workspace_id = ? AND name = 'notes-merged.md'", mgHere, before)
		for _, col := range []string{"description", "self_learning_loop_note"} {
			check(&model.Workspace{}, col, "id = ?", mgHere, local)
		}
		for _, m := range []any{&model.EventTrigger{}, &model.WorkflowStep{}, &model.Preset{}} {
			check(m, "body", "workspace_id = ?", mgApartHere, scoped)
		}
	})
}
