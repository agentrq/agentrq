// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

const (
	oldRoot   = int64(482467435371298817)
	otherUser = int64(482467435371300817)
)

// otherIDs are the columns that look like an id, or like who did something,
// and name no account, with what they name. A column in neither this list
// nor namesAccount fails TestEveryAccountIDColumnIsKnown: name one that
// holds an account's id user_id or <something>_user_id, and MoveRootAccount
// moves it.
var otherIDs = map[string]string{
	"id": "the row's own; users' is moved by name", "workspace_id": "a workspace", "fork_of_id": "a workspace",
	"fork_workspace_id": "a workspace", "other_id": "a workspace that was merged into another",
	"created_by_workspace_id": "a workspace", "updated_by_workspace_id": "a workspace", "by_workspace_id": "a workspace",
	"target_workspace_id": "a workspace", "team_workspace_id": "a team workspace", "team_id": "a Slack team", "enterprise_id": "a Slack organisation",
	"task_id": "a task", "message_id": "a message", "source_id": "a file's id on another server", "blocker_id": "a task", "follows_task_id": "a task", "parent_id": "a task", "trigger_id": "an event trigger", "event_id": "an event, or Slack's",
	"emit_event_id": "an event", "start_event_id": "an event", "workflow_id": "a workflow", "target_id": "an add-on's target",
	"agent_note_id": "a note, moved by rekeyAgentNotes", "agent_id": "an agent", "agent_model_id": "a model",
	"agent_effort_id": "an effort", "agent_mode_id": "a mode", "model_id": "a model", "effort_id": "an effort",
	"client_id": "an MCP or OAuth client", "sub_action_id": "a telemetry action", "region_id": "a region",
	"sign_in_id": "an admin's sign-in", "admin_id": "an admin", "mailing_id": "a mailing", "overridden_by": "an admin", "created_by": "human or agent",
	"slack_channel_id": "a Slack channel", "bot_user_id": "a Slack user", "code_id": "an OAuth code",
	"job_id": "an account's import job", "thing_id": "what an add-on's file is of, such as a team",
	"call_id": "a tool call", "session_id": "an agent's session", "installation_id": "a GitHub App installation",
	"skill_id": "a skill", "done_file_id": "a skill's file", "linked_skill_id": "a skill", "storage_id": "a file's key, which stays", "doc_id": "a Pano doc",
	"browser_id": "a browser", "instance_id": "a server instance", "machine_id": "a machine",
	"old_id": "the record of a reset", "new_id": "the record of a reset", "hook_id": "a hook",
	"registration_id": "a hook registration", "connection_id": "a browser's connection",
}

// unknownIDs are the columns of models that look like an id and are in
// neither list.
func unknownIDs(t *testing.T, models []any) (unknown []string, listed map[string]bool) {
	t.Helper()
	db, _ := crudDB(t)
	listed = map[string]bool{}
	for _, m := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			t.Fatal(err)
		}
		for _, f := range stmt.Schema.Fields {
			name := f.DBName
			looks := name == "id" || slices.ContainsFunc([]string{"_id", "_ids", "_by"}, func(s string) bool { return strings.HasSuffix(name, s) }) ||
				slices.ContainsFunc([]string{"user", "account", "owner", "author", "member"}, func(s string) bool { return strings.Contains(name, s) }) && f.DataType == schema.Int
			if !looks || namesAccount(f) {
				continue
			}
			listed[name] = true
			if otherIDs[name] == "" {
				unknown = append(unknown, stmt.Schema.Table+"."+name)
			}
		}
	}
	return unknown, listed
}

func TestEveryAccountIDColumnIsKnown(t *testing.T) {
	got, listed := unknownIDs(t, model.Migrated())
	if len(got) != 0 {
		t.Errorf("%v: a column that names an account must be user_id or end in _user_id, so MoveRootAccount moves it; list any other in otherIDs with what it names", got)
	}
	for name := range otherIDs {
		if !listed[name] {
			t.Errorf("no table has a column %s: take it out of otherIDs", name)
		}
	}
	// It does catch one.
	type sharedRow struct {
		ID         int64
		ApprovedBy int64
		Owner      int64
		UserID     int64
		ByUserID   int64
		ForUserID  string
	}
	if got, _ := unknownIDs(t, []any{&sharedRow{}}); !slices.Equal(got, []string{"shared_rows.approved_by", "shared_rows.owner", "shared_rows.for_user_id"}) {
		t.Errorf("unknown columns %v", got)
	}
}

// tableRows are a table's rows, each as text by its column.
func tableRows(t *testing.T, db *gorm.DB, m any) []map[string]string {
	t.Helper()
	var rows []map[string]any
	if err := db.Unscoped().Model(m).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]string, len(rows))
	for i, r := range rows {
		out[i] = map[string]string{}
		for k, v := range r {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			out[i][k] = fmt.Sprint(v)
		}
	}
	return out
}

type tableDump map[string][]map[string]string

func dump(t *testing.T, db *gorm.DB) tableDump {
	t.Helper()
	out := tableDump{}
	models := model.Migrated()
	if db.Migrator().HasTable(&model.User{}) {
		models = append(models, &model.User{})
	}
	for _, m := range models {
		rows := tableRows(t, db, m)
		slices.SortFunc(rows, func(a, b map[string]string) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		out[reflect.TypeOf(m).Elem().Name()] = rows
	}
	return out
}

// migrateOld makes every table of a server an earlier release set up, its
// users table among them, which the move of root's id rewrites.
func migrateOld(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateAll(t, db)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
}

// seedRoot gives root, at id, and another account a row in every table.
func seedRoot(t *testing.T, db *gorm.DB, id int64) {
	t.Helper()
	migrateOld(t, db)
	seedAccount(t, db, id, "a")
	seedAccount(t, db, otherUser, "b")
	if err := db.Model(&model.User{}).Where("id = ?", id).UpdateColumn("email", rootaccount.Email).Error; err != nil {
		t.Fatal(err)
	}
	// Its note as RecordAgentNote files one.
	for _, u := range []struct {
		id   int64
		text string
	}{{id, "a"}, {otherUser, "b"}} {
		note := model.AgentNoteID(u.id, u.text)
		for _, err := range []error{
			db.Model(&model.AgentNote{}).Where("user_id = ?", u.id).UpdateColumn("id", note).Error,
			db.Model(&model.Task{}).Where("user_id = ?", u.id).UpdateColumn("agent_note_id", note).Error,
			db.Where("1 = 1").Delete(&model.AccountIDReset{}).Error,
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Every row of root's names account 1, whatever the table, with nothing else
// of it changed, its files' keys included; another account's rows are as they
// were, and a second start changes nothing.
func TestMoveRootAccount(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedRoot(t, db, oldRoot)
		rec := &hookRec{}
		SetHooks([]addon.Hooks{rec.hooks()})
		t.Cleanup(func() { SetHooks(nil) })

		want := dump(t, db)
		old, one := fmt.Sprint(oldRoot), fmt.Sprint(rootaccount.ID)
		moved := 0
		for name, rows := range want {
			for _, row := range rows {
				for column := range row {
					if row[column] == old && (strings.HasSuffix(column, "user_id") || name == "User" && column == "id") {
						row[column] = one
						moved++
					}
				}
				oldNote, newNote := fmt.Sprint(model.AgentNoteID(oldRoot, "a")), fmt.Sprint(model.AgentNoteID(rootaccount.ID, "a"))
				if name == "AgentNote" && row["id"] == oldNote {
					row["id"] = newNote
				}
				if name == "Task" && row["agent_note_id"] == oldNote {
					row["agent_note_id"] = newNote
				}
			}
			slices.SortFunc(rows, func(a, b map[string]string) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		}
		if moved < 35 {
			t.Fatalf("only %d account ids are seeded", moved)
		}

		before := time.Now().Add(-time.Minute)
		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		got := dump(t, db)
		if reset := got["AccountIDReset"]; len(reset) != 1 || reset[0]["old_id"] != old || reset[0]["new_id"] != one {
			t.Errorf("on record: %v", reset)
		}
		if resets, err := r.ListAccountIDResets(t.Context(), before); err != nil || len(resets) != 1 || resets[0].ResetAt.After(time.Now().Add(time.Minute)) {
			t.Errorf("resets %+v, %v", resets, err)
		}
		again := maps.Clone(got)
		delete(got, "AccountIDReset")
		delete(want, "AccountIDReset")
		for name := range want {
			if !reflect.DeepEqual(got[name], want[name]) {
				t.Errorf("%s holds\n%v, want\n%v", name, got[name], want[name])
			}
		}
		if ran := rec.took(); ran != "AccountIDReset "+old+" 1; after AccountIDReset" {
			t.Errorf("hooks ran %q", ran)
		}

		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		if now := dump(t, db); !reflect.DeepEqual(now, again) || rec.took() != "" {
			t.Error("a second start changed something")
		}
	})
}

func TestMoveRootAccountLeavesAServerWithoutOne(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		migrateOld(t, db)
		seedAccount(t, db, otherUser, "b")
		before := dump(t, db)
		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(dump(t, db), before) {
			t.Error("a server with no root changed")
		}
	})
}

// Id 1 with another account, one deleted included, stops the start, root
// there or not.
func TestMoveRootAccountRefusesATakenID(t *testing.T) {
	for name, deleted := range map[string]bool{"live": false, "deleted": true} {
		t.Run(name, func(t *testing.T) {
			db, _ := crudDB(t)
			seedRoot(t, db, oldRoot)
			u := model.User{ID: rootaccount.ID, Email: "ada@example.com"}
			if deleted {
				u.Email, u.DeletedAt = model.DeletedEmail(u.ID), gorm.DeletedAt{Time: dbT0, Valid: true}
			}
			mustCreate(t, db, &u)
			before := dump(t, db)
			if err := MoveRootAccount(db); !errors.Is(err, ErrRootIDTaken) {
				t.Errorf("err = %v", err)
			}
			if !reflect.DeepEqual(dump(t, db), before) {
				t.Error("a refused move changed something")
			}
		})
	}
}

// Root given its former id again by hand is moved again, over the record of
// the first time.
func TestMoveRootAccountAgainFromTheSameID(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		seedRoot(t, db, oldRoot)
		mustCreate(t, db, &model.AccountIDReset{OldID: oldRoot, NewID: rootaccount.ID, ResetAt: dbT0})
		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		var resets []model.AccountIDReset
		if err := db.Find(&resets).Error; err != nil || len(resets) != 1 || resets[0].NewID != rootaccount.ID || !resets[0].ResetAt.After(dbT0) {
			t.Errorf("resets %+v, %v", resets, err)
		}
		if countRows(db, &model.User{}, "id = ? AND email = ?", rootaccount.ID, rootaccount.Email) != 1 {
			t.Error("root was not moved")
		}
	})
}

// Whichever statement fails, or an add-on's hook does, everything is as it
// was, and the next start moves it whole.
func TestMoveRootAccountIsAllOrNothing(t *testing.T) {
	db, _ := crudDB(t)
	seedRoot(t, db, oldRoot)
	rec := &hookRec{fail: "AccountIDReset"}
	SetHooks([]addon.Hooks{rec.hooks()})
	t.Cleanup(func() { SetHooks(nil) })
	before := dump(t, db)
	if err := MoveRootAccount(db); !errors.Is(err, errHook) {
		t.Errorf("a refused hook: %v", err)
	}
	if ran := rec.took(); ran != "AccountIDReset "+fmt.Sprint(oldRoot)+" 1" {
		t.Errorf("a rolled back move ran %q", ran)
	}
	if !reflect.DeepEqual(dump(t, db), before) {
		t.Error("a refused hook left something moved")
	}
	rec.fail = ""
	for n := 1; ; n++ {
		if n > 200 {
			t.Fatal("it never succeeded")
		}
		ran := failNth(db, n)
		err := MoveRootAccount(db)
		reached := *ran >= n
		failNth(db, 0)
		if !reached {
			if err != nil || n < 45 {
				t.Fatalf("with no failure, after %d statements: %v", n-1, err)
			}
			break
		}
		if !errors.Is(err, errInjected) || !reflect.DeepEqual(dump(t, db), before) {
			t.Fatalf("statement %d failed: %v, and something moved", n, err)
		}
	}
	if countRows(db, &model.Task{}, "user_id = ?", rootaccount.ID) != 1 {
		t.Error("root's task was not moved")
	}
}

func TestMoveAccountRowsNeedsAModel(t *testing.T) {
	db, _ := crudDB(t)
	if _, err := NamesAccounts(db, []any{new(int)}); err == nil {
		t.Error("a model that is none was read")
	}
	if err := moveAccountRows(db, []any{new(int)}, 2, 1); err == nil {
		t.Error("a model that is none was moved")
	}
}
