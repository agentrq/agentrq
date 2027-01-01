// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	cwUser      int64 = 7
	cwWorkspace int64 = 100
	cwFork      int64 = 101
)

// forEachSeededDB is forEachDB with every table, and one workspace with a fork.
func forEachSeededDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(model.Migrated()...); err != nil {
			t.Fatal(err)
		}
		cwCreate(t, db,
			&model.Workspace{ID: cwWorkspace, UserID: cwUser, Name: "ws", AllowAllCommands: true},
			&model.Workspace{ID: cwFork, UserID: cwUser, Name: "fork", ForkOfID: cwWorkspace, AllowAllCommands: true})
		fn(t, db, r)
	})
}

func cwCreate(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func cwMust[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func cwOK(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Each case reads a row, lets somebody else switch off or delete something,
// and then writes its change: what a request does that overlaps another.
func TestAWriteBringsNothingBack(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, db *gorm.DB, r Repository)
	}{
		{"a machine renamed after it was disabled stays disabled", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.Machine{ID: 1, UserID: cwUser, Name: "old", Enabled: true, TokenHash: "h"})
			read := cwMust[model.Machine](t)(r.GetMachine(ctx, 1, cwUser))
			off := read
			off.Enabled = false
			cwMust[model.Machine](t)(r.UpdateMachine(ctx, off, "Enabled"))

			read.Name = "new"
			got := cwMust[model.Machine](t)(r.UpdateMachine(ctx, read, "Name"))
			if got.Enabled || got.Name != "new" {
				t.Errorf("machine = %+v, want it renamed and still disabled", got)
			}
		}},
		{"a machine renamed after it was removed stays removed", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.Machine{ID: 1, UserID: cwUser, Name: "old", Enabled: true, TokenHash: "h"})
			read := cwMust[model.Machine](t)(r.GetMachine(ctx, 1, cwUser))
			cwOK(t, r.DeleteMachine(ctx, 1, cwUser))

			read.Name = "new"
			if _, err := r.UpdateMachine(ctx, read, "Name"); !errors.Is(err, ErrNotFound) {
				t.Errorf("rename = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.Machine{}, "token_hash = ?", "h")
		}},
		{"a workspace renamed after it was archived stays archived", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwFork, cwUser))
			archived := read
			now := time.Now()
			archived.ArchivedAt = &now
			cwMust[model.Workspace](t)(r.ArchiveWorkspace(ctx, archived))

			read.Name = "new"
			got := cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, read, "Name"))
			if got.ArchivedAt == nil || got.Name != "new" {
				t.Errorf("workspace = %+v, want it renamed and still archived", got)
			}
		}},
		{"allow-all switched off stays off in the workspace and its forks", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwWorkspace, cwUser))
			off := read
			off.AllowAllCommands = false
			cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, off, "AllowAllCommands"))

			read.Name = "new"
			cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, read, "Name"))
			for _, id := range []int64{cwWorkspace, cwFork} {
				if w := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, id, cwUser)); w.AllowAllCommands {
					t.Errorf("workspace %d runs every command again", id)
				}
			}
		}},
		{"archiving after allow-all was switched off leaves it off", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwFork, cwUser))
			off := read
			off.AllowAllCommands = false
			cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, off, "AllowAllCommands"))

			now := time.Now()
			read.ArchivedAt = &now
			got := cwMust[model.Workspace](t)(r.ArchiveWorkspace(ctx, read))
			if got.AllowAllCommands || got.ArchivedAt == nil {
				t.Errorf("workspace = %+v, want it archived with allow-all off", got)
			}
		}},
		{"a deleted workspace is not written back", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwFork, cwUser))
			_, err := r.DeleteWorkspace(ctx, cwFork, cwUser)
			cwOK(t, err)

			if _, err := r.UpdateWorkspace(ctx, read, "Name", "ArchivedAt", "AutoAllowedTools"); !errors.Is(err, ErrNotFound) {
				t.Errorf("update = %v, want ErrNotFound", err)
			}
			now := time.Now()
			read.ArchivedAt = &now
			if _, err := r.ArchiveWorkspace(ctx, read); !errors.Is(err, ErrNotFound) {
				t.Errorf("archive = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.Workspace{}, "id = ?", cwFork)
		}},
		{"a tool allowed always brings back none that was taken off", func(t *testing.T, db *gorm.DB, r Repository) {
			tools := func(w model.Workspace, list string) {
				t.Helper()
				w.AutoAllowedTools = datatypes.JSON(list)
				cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, w, "AutoAllowedTools"))
			}
			ws := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwWorkspace, cwUser))
			tools(ws, `["Bash","Read"]`)
			tools(ws, `["Read"]`)
			for range 2 {
				got := cwMust[model.Workspace](t)(r.AllowWorkspaceTool(ctx, cwWorkspace, cwUser, "Edit"))
				fork := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwFork, cwUser))
				// Postgres pads the JSON.
				for _, w := range []model.Workspace{got, fork} {
					if list := strings.ReplaceAll(string(w.AutoAllowedTools), " ", ""); list != `["Read","Edit"]` {
						t.Errorf("workspace %d allows %s, want Read and Edit", w.ID, list)
					}
				}
			}
			if _, err := r.AllowWorkspaceTool(ctx, 999, cwUser, "Edit"); !errors.Is(err, ErrNotFound) {
				t.Errorf("in a workspace that is gone = %v, want ErrNotFound", err)
			}
		}},
		{"a deleted event is not written back", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.Event{ID: 1, UserID: cwUser, Name: "deploy"})
			cwOK(t, r.DeleteEvent(ctx, 1, cwUser))
			if _, err := r.UpdateEvent(ctx, 1, cwUser, "new"); !errors.Is(err, ErrNotFound) {
				t.Errorf("update = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.Event{}, "id = ?", 1)
		}},
		{"a deleted trigger is not written back", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.EventTrigger{ID: 2, UserID: cwUser, EventID: 1, WorkspaceID: cwWorkspace, Title: "old"})
			read := cwMust[model.EventTrigger](t)(r.GetEventTrigger(ctx, 2, cwUser))
			cwOK(t, r.DeleteEventTrigger(ctx, 2, cwUser))
			read.Title = "new"
			if _, err := r.UpdateEventTrigger(ctx, 2, cwUser, read, "Title"); !errors.Is(err, ErrNotFound) {
				t.Errorf("update = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.EventTrigger{}, "id = ?", 2)
		}},
		{"a trigger does not name a deleted event to publish again", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db,
				&model.Event{ID: 9, UserID: cwUser, Name: "next"},
				&model.EventTrigger{ID: 2, UserID: cwUser, EventID: 1, WorkspaceID: cwWorkspace, Title: "old", EmitEventID: 9})
			read := cwMust[model.EventTrigger](t)(r.GetEventTrigger(ctx, 2, cwUser))
			cwOK(t, r.DeleteEvent(ctx, 9, cwUser))
			read.Title = "new"
			if got := cwMust[model.EventTrigger](t)(r.UpdateEventTrigger(ctx, 2, cwUser, read, "Title")); got.EmitEventID != 0 {
				t.Errorf("emit event = %d, want none", got.EmitEventID)
			}
		}},
		{"a trigger put back where it was takes no allow-all along", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.EventTrigger{ID: 2, UserID: cwUser, EventID: 1, WorkspaceID: cwWorkspace, Title: "t", Assignee: "agent"})
			read := cwMust[model.EventTrigger](t)(r.GetEventTrigger(ctx, 2, cwUser))
			moved := read
			moved.WorkspaceID, moved.AllowAllCommands, moved.CronSchedule = cwFork, true, "0 9 * * *"
			cwMust[model.EventTrigger](t)(r.UpdateEventTrigger(ctx, 2, cwUser, moved, "WorkspaceID", "TargetKind", "TargetID", "AllowAllCommands", "CronSchedule"))

			read.Assignee = "human"
			got := cwMust[model.EventTrigger](t)(r.UpdateEventTrigger(ctx, 2, cwUser, read, "WorkspaceID", "TargetKind", "TargetID", "Assignee"))
			if got.WorkspaceID != cwWorkspace || got.Assignee != "human" || got.AllowAllCommands || got.CronSchedule != "" {
				t.Errorf("trigger = %+v, want it as the last request says", got)
			}
			// Where it stays, a switch turned off since stays off.
			on := got
			on.AllowAllCommands, on.Assignee = true, "agent"
			if got := cwMust[model.EventTrigger](t)(r.UpdateEventTrigger(ctx, 2, cwUser, on, "WorkspaceID", "TargetKind", "TargetID", "Assignee")); got.AllowAllCommands {
				t.Error("allow-all is on again")
			}
		}},
		{"a fork made of a workspace read earlier has its settings as they stand", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwWorkspace, cwUser))
			off := read
			off.AllowAllCommands, off.SelfLearningLoopNote = false, "note"
			cwMust[model.Workspace](t)(r.UpdateWorkspace(ctx, off, "AllowAllCommands", "SelfLearningLoopNote"))

			fork := read
			fork.ID, fork.ForkOfID = 102, cwWorkspace
			cwMust[model.Workspace](t)(r.CreateWorkspace(ctx, fork))
			got := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, 102, cwUser))
			parent := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwWorkspace, cwUser))
			if !reflect.DeepEqual(got.ForkSettings(), parent.ForkSettings()) {
				t.Errorf("fork has %v, want its parent's %v", got.ForkSettings(), parent.ForkSettings())
			}
			fork.ID, fork.ForkOfID = 103, 999
			if _, err := r.CreateWorkspace(ctx, fork); !errors.Is(err, ErrNotFound) {
				t.Errorf("fork of a workspace that is gone = %v, want ErrNotFound", err)
			}
		}},
		{"a fork is not made of a workspace archived since it was read", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwMust[model.Workspace](t)(r.GetWorkspace(ctx, cwWorkspace, cwUser))
			archived := read
			now := time.Now()
			archived.ArchivedAt = &now
			cwMust[model.Workspace](t)(r.ArchiveWorkspace(ctx, archived))

			fork := read
			fork.ID, fork.ForkOfID = 102, cwWorkspace
			if _, err := r.CreateWorkspace(ctx, fork); !errors.Is(err, ErrWorkspaceArchived) {
				t.Errorf("fork = %v, want ErrWorkspaceArchived", err)
			}
			cwNone(t, db, &model.Workspace{}, "id = ?", 102)
		}},
		{"a deleted workflow and its steps are not written back", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.Workflow{ID: 3, UserID: cwUser, Name: "release"})
			read := cwMust[model.Workflow](t)(r.GetWorkflow(ctx, 3, cwUser))
			cwOK(t, r.DeleteWorkflow(ctx, 3, cwUser))
			read.Name = "new"
			if _, err := r.UpdateWorkflow(ctx, read, "Name"); !errors.Is(err, ErrNotFound) {
				t.Errorf("update = %v, want ErrNotFound", err)
			}
			step := model.WorkflowStep{ID: 4, UserID: cwUser, WorkflowID: 3, EventID: 1, WorkspaceID: cwWorkspace}
			if _, err := r.ReplaceWorkflow(ctx, read, []model.WorkflowStep{step}, nil); !errors.Is(err, ErrNotFound) {
				t.Errorf("replace steps = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.Workflow{}, "id = ?", 3)
			cwNone(t, db, &model.WorkflowStep{}, "workflow_id = ?", 3)
		}},
		{"saving a skill that was turned off leaves it off", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwSkill(t, r)
			cwOK(t, r.SetSkillDisabled(ctx, read.ID, true))

			read.Description = "new"
			saved, _, _, err := r.UpsertSkillFile(ctx, read, false, model.SkillFile{ID: 12, Path: "notes.md", StorageID: "b"}, nil, nil, "Description")
			cwOK(t, err)
			if !saved.Disabled || saved.Description != "new" || saved.FileCount != 2 {
				t.Errorf("after a file was saved: %+v", saved)
			}
			saved, _, err = r.DeleteSkillFile(ctx, read, "notes.md")
			cwOK(t, err)
			if !saved.Disabled || saved.Description != "new" || saved.FileCount != 1 {
				t.Errorf("after a file was deleted: %+v", saved)
			}
			saved, _, err = r.ReplaceSkill(ctx, read, false, []model.SkillFile{{ID: 13, Path: "SKILL.md", StorageID: "c"}}, nil)
			cwOK(t, err)
			if stored := cwMust[model.Skill](t)(r.GetSkill(ctx, cwUser, "tdd")); !saved.Disabled || !stored.Disabled {
				t.Errorf("after an import: %+v", stored)
			}
		}},
		{"an import over a link makes it a skill of its own", func(t *testing.T, db *gorm.DB, r Repository) {
			link := cwSkill(t, r)
			cwOK(t, db.Model(&model.Skill{}).Where("id = ?", link.ID).UpdateColumn("linked_skill_id", 50).Error)
			link.LinkedSkillID = 50
			saved, _, err := r.ReplaceSkill(ctx, link, false, []model.SkillFile{{ID: 12, Path: "SKILL.md", StorageID: "b"}}, nil)
			cwOK(t, err)
			if stored := cwMust[model.Skill](t)(r.GetSkill(ctx, cwUser, "tdd")); saved.LinkedSkillID != 0 || stored.LinkedSkillID != 0 {
				t.Errorf("still a link to %d", stored.LinkedSkillID)
			}
		}},
		{"a deleted skill is not written back", func(t *testing.T, db *gorm.DB, r Repository) {
			read := cwSkill(t, r)
			cwMust[[]string](t)(r.DeleteSkill(ctx, read.ID))

			_, _, _, err := r.UpsertSkillFile(ctx, read, false, model.SkillFile{ID: 12, Path: "SKILL.md", StorageID: "b"}, nil, nil, "Description")
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("save a file = %v, want ErrNotFound", err)
			}
			if _, _, err := r.ReplaceSkill(ctx, read, false, []model.SkillFile{{ID: 13, Path: "SKILL.md", StorageID: "c"}}, nil); !errors.Is(err, ErrNotFound) {
				t.Errorf("replace = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.Skill{}, "id = ?", read.ID)
			cwNone(t, db, &model.SkillFile{}, "skill_id = ?", read.ID)
		}},
		{"renaming a registration that was turned off leaves it off", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.HookRegistration{ID: 5, UserID: cwUser, Name: "ci", Enabled: true, Inputs: "i", Routes: "{}"})
			read := cwMust[model.HookRegistration](t)(r.GetHookRegistration(ctx, 5, cwUser))
			off := read
			off.Enabled = false
			cwMust[model.HookRegistration](t)(r.UpdateHookRegistration(ctx, off, "Enabled"))

			read.Name = "new"
			cwMust[model.HookRegistration](t)(r.UpdateHookRegistration(ctx, read, "Name"))
			if got := cwMust[model.HookRegistration](t)(r.GetHookRegistration(ctx, 5, cwUser)); got.Enabled || got.Name != "new" {
				t.Errorf("registration = %+v, want it renamed and still off", got)
			}
			cwOK(t, r.DeleteHookRegistration(ctx, 5, cwUser))
			if _, err := r.UpdateHookRegistration(ctx, read, "Name"); !errors.Is(err, ErrNotFound) {
				t.Errorf("rename = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.HookRegistration{}, "id = ?", 5)
		}},
		{"a disconnected Slack channel is not connected again", func(t *testing.T, db *gorm.DB, r Repository) {
			cwCreate(t, db, &model.SlackWorkspaceLink{WorkspaceID: cwWorkspace, AccessToken: "t"})
			cwOK(t, r.DeleteSlackWorkspaceLink(ctx, cwWorkspace))
			if err := r.SetSlackWorkspaceChannel(ctx, cwWorkspace, "C9", "ops", false); !errors.Is(err, ErrNotFound) {
				t.Errorf("set channel = %v, want ErrNotFound", err)
			}
			cwNone(t, db, &model.SlackWorkspaceLink{}, "workspace_id = ?", cwWorkspace)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { forEachSeededDB(t, tc.run) })
	}
}

func cwNone(t *testing.T, db *gorm.DB, m any, where string, args ...any) {
	t.Helper()
	if n := countRows(db, m, where, args...); n != 0 {
		t.Errorf("%T: %d rows came back", m, n)
	}
}

// cwSkill stores a skill with its SKILL.md and returns it as stored.
func cwSkill(t *testing.T, r Repository) model.Skill {
	t.Helper()
	s, _, err := r.ReplaceSkill(context.Background(), model.Skill{ID: 1, UserID: cwUser, Name: "tdd", Description: "d"}, true,
		[]model.SkillFile{{ID: 11, Path: "SKILL.md", StorageID: "a"}}, nil)
	cwOK(t, err)
	return s
}

// A rename and a disable, or a removal, really at once, each reading the
// machine and then writing it as a request does: whichever lands first, the
// machine ends disabled, or gone.
func TestARenameBesideADisableOrARemoval(t *testing.T) {
	ctx := context.Background()
	forEachSeededDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		for i := range 40 {
			id, remove := int64(1000+i), i%2 == 1
			cwCreate(t, db, &model.Machine{ID: id, UserID: cwUser, Name: "old", Enabled: true, TokenHash: "h" + time.Now().String()})
			read := cwMust[model.Machine](t)(r.GetMachine(ctx, id, cwUser))

			var renamed, other error
			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Go(func() {
				<-start
				m := read
				m.Name = "new"
				_, renamed = r.UpdateMachine(ctx, m, "Name")
			})
			wg.Go(func() {
				<-start
				if remove {
					other = r.DeleteMachine(ctx, id, cwUser)
					return
				}
				m := read
				m.Enabled = false
				_, other = r.UpdateMachine(ctx, m, "Enabled")
			})
			close(start)
			wg.Wait()

			cwOK(t, other)
			got, err := r.GetMachine(ctx, id, cwUser)
			switch {
			case remove:
				// Before the removal, or too late to find it.
				if renamed != nil && !errors.Is(renamed, ErrNotFound) {
					t.Fatalf("round %d: rename = %v", i, renamed)
				}
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("round %d: a removed machine is back: %+v, %v", i, got, err)
				}
			default:
				cwOK(t, renamed, err)
				if got.Enabled || got.Name != "new" {
					t.Fatalf("round %d: machine = %+v, want it renamed and disabled", i, got)
				}
			}
		}
	})
}

func TestSetSlackWorkspaceChannelWritesTheChannelAlone(t *testing.T) {
	ctx := context.Background()
	forEachSeededDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		cwCreate(t, db, &model.SlackWorkspaceLink{WorkspaceID: cwWorkspace, TeamID: "T1", AccessToken: "t", AutoCreated: true})
		cwOK(t, r.SetSlackWorkspaceChannel(ctx, cwWorkspace, "C9", "ops", false))
		got := cwMust[model.SlackWorkspaceLink](t)(r.GetSlackWorkspaceLink(ctx, cwWorkspace))
		if got.SlackChannelID != "C9" || got.SlackChannelName != "ops" || got.AutoCreated || got.TeamID != "T1" || got.AccessToken != "t" {
			t.Errorf("link = %+v", got)
		}
	})
}

// A write the database refuses is passed on, not taken for a row that is gone.
func TestANamedWriteThatFailsIsPassedOn(t *testing.T) {
	ctx := context.Background()
	forEachSeededDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		cwCreate(t, db, &model.Event{ID: 1, UserID: cwUser, Name: "deploy"})
		if _, err := r.UpdateMachine(ctx, model.Machine{ID: 1, UserID: cwUser}, "TokenHash"); !errors.Is(err, errColumn) {
			t.Errorf("a column it may not write = %v", err)
		}
		cwOK(t, db.Migrator().DropTable(&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.Workspace{}, &model.MergedWorkspace{}))
		if _, err := r.UpdateEventTrigger(ctx, 1, cwUser, model.EventTrigger{}, "Title"); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("trigger update with no table = %v", err)
		}
		if _, err := r.AllowWorkspaceTool(ctx, cwWorkspace, cwUser, "Edit"); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("allow with no table = %v", err)
		}
		if _, err := r.UpdateEvent(ctx, 1, cwUser, "g"); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("update with no table = %v", err)
		}
		if _, err := r.ReplaceWorkflow(ctx, model.Workflow{ID: 3, UserID: cwUser}, nil, nil); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("replace steps with no table = %v", err)
		}
	})
}
