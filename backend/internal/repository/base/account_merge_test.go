// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
	"gorm.io/gorm"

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
			&model.Task{ID: own + 2, UserID: w.UserID, WorkspaceID: w.ID, Title: "of " + b62(w.ID), Status: "cron", CronSchedule: "0 9 * * *", Assignee: "agent"},
			&model.Task{ID: own + 3, UserID: w.UserID, WorkspaceID: w.ID, Title: "every day", Status: "notstarted", Assignee: "agent", ParentID: own + 1, CreatedAt: dbT0},
			&model.Message{ID: next(), TaskID: own, UserID: w.UserID, ByWorkspaceID: w.ID, Text: "hi"},
			&model.ToolCall{ID: next(), TaskID: own, WorkspaceID: w.ID},
			&model.TaskStateTransition{ID: next(), TaskID: own, WorkspaceID: w.ID, UserID: w.UserID, ByWorkspaceID: w.ID, ToState: model.TaskStateOngoing},
			&model.TaskLatency{TaskID: own, WorkspaceID: w.ID, UserID: w.UserID},
			&model.TaskAgentSession{ID: own},
			&model.EventTrigger{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, EventID: event, Title: "T"},
			&model.WorkflowStep{ID: next(), UserID: w.UserID, WorkspaceID: w.ID, WorkflowID: event, EventID: event, Title: "S"},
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

// The merge from start to end: one workspace of each name with what was in both.
func TestMergeWorkspaces(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		r := seedMerge(t, db)
		ctx := context.Background()
		count := func(m any) int64 { return countRows(db, m, "1 = 1") }
		tables := []any{&model.Task{}, &model.Message{}, &model.ToolCall{}, &model.EventTrigger{}, &model.WorkflowStep{},
			&model.Preset{}, &model.WorkspaceSkill{}, &model.SiteShare{}, &model.Telemetry{}, &model.PanoDocTask{}, &model.Session{}, &model.ForkFolder{}}
		before := map[string]int64{}
		for _, m := range tables {
			before[modelName(m)] = count(m)
		}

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
		if !slices.Equal(out.Merged, want) || len(out.SlackLinks) != 2 || out.DeletedWorkspaceID != 0 || out.RenamedWorkspaceID != 0 {
			t.Errorf("answered %+v", out)
		}

		var left []int64
		db.Model(&model.Workspace{}).Where("user_id = ?", amTo).Order("id").Pluck("id", &left)
		if !slices.Equal(left, []int64{mgHere, mgHereFork, mgHereOnly, mgHereSup, mgApartHere, mgThereOnly, mgApartThere}) {
			t.Errorf("the workspaces are %v", left)
		}
		for _, m := range tables {
			if n := count(m); n != before[modelName(m)] {
				t.Errorf("%s has %d rows, and had %d", modelName(m), n, before[modelName(m)])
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
		for _, say := range []string{"of b", "note b", "/b"} {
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
		var taken model.MergedContents
		if err := json.Unmarshal([]byte(records[0].Taken), &taken); err != nil || records[0].OtherDescription != "of b" || records[0].Description != "of a" ||
			len(taken.Tasks) != 4 || !slices.Equal(taken.EndedSchedules, []string{b62(mgThere*10 + 1)}) ||
			!slices.Contains(taken.Memories, model.MergedMemory{From: "notes.md", To: "notes-merged.md"}) {
			t.Errorf("the record is %+v, %+v: %v", records[0], taken, err)
		}
	})
}

// b62 is an id as the API writes it.
func b62(id int64) string { return monoflake.ID(id).String() }
