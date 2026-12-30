// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"reflect"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Every field an update may name is emptied or switched off when it is named
// with nothing in it, once each, and nothing beside it changes. A field added
// to a list has to be filled in here to pass.
func TestANamedFieldIsEmptied(t *testing.T) {
	ctx := context.Background()
	now, five := dbT0, 5
	js := datatypes.JSON(`["x"]`)
	forEachSeededDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		emptied(t, db, machineColumns, model.Machine{ID: 1, UserID: cwUser, Name: "n", TokenHash: "h", Enabled: true, MaxSessions: &five},
			func(m model.Machine, c string) (model.Machine, error) { return r.UpdateMachine(ctx, m, c) })
		emptied(t, db, workspaceColumns, model.Workspace{ID: 2, UserID: cwUser, Name: "n", Description: "d", ArchivedAt: &now, UnarchivedAt: &now, Icon: "i",
			NotificationSettings: js, AutoAllowedTools: js, AllowAllCommands: true, ClearContextDefault: true,
			SelfLearningLoopNote: "s", InputSendDelaySeconds: 5, WorkingDirectory: "/w"},
			func(w model.Workspace, c string) (model.Workspace, error) { return r.UpdateWorkspace(ctx, w, c) })
		emptied(t, db, eventColumns, model.Event{ID: 3, UserID: cwUser, Name: "n", PayloadGuidelines: "g"},
			func(e model.Event, _ string) (model.Event, error) {
				return r.UpdateEvent(ctx, e.ID, e.UserID, e.PayloadGuidelines)
			})
		emptied(t, db, eventTriggerColumns, model.EventTrigger{ID: 4, UserID: cwUser, EventID: 3, WorkspaceID: 2, Title: "t", Body: "b",
			Assignee: "agent", CronSchedule: "0 9 * * *", AllowAllCommands: true, EmitEventID: 3, TargetKind: "k", TargetID: 9, MadeForUserID: 7, ChangedForUserID: 8, Status: "paused"},
			func(e model.EventTrigger, c string) (model.EventTrigger, error) {
				// Not UpdateEventTrigger: a move names how it runs too.
				return updateRow(db, e, owned(e.ID, e.UserID), eventTriggerColumns, []string{c})
			})
		emptied(t, db, workflowColumns, model.Workflow{ID: 5, UserID: cwUser, Name: "n", Description: "d", StartEventID: 3, Layout: js},
			func(w model.Workflow, c string) (model.Workflow, error) { return r.UpdateWorkflow(ctx, w, c) })
		emptied(t, db, hookRegistrationColumns, model.HookRegistration{ID: 6, UserID: cwUser, HookID: 1, Name: "n", Enabled: true, TokenHash: "h", Inputs: "i", Routes: "r"},
			func(h model.HookRegistration, c string) (model.HookRegistration, error) {
				return r.UpdateHookRegistration(ctx, h, c)
			})
		emptied(t, db, skillColumns, model.Skill{ID: 7, UserID: cwUser, Name: "n", Description: "d", SourceType: "github", SourceRepo: "r",
			SourceRef: "f", SourceCommit: "c", SourcePath: "p", LocallyModified: true, LinkedSkillID: 8, Disabled: true},
			func(s model.Skill, c string) (model.Skill, error) {
				err := saveSkill(db, &s, false, []string{c})
				return s, err
			})
	})
}

// emptied stores full once for each column, writes the column alone with its
// zero value and everything else of the row zero too, and reads it back.
func emptied[T any](t *testing.T, db *gorm.DB, columns map[string]bool, full T, write func(T, string) (T, error)) {
	t.Helper()
	id := reflect.ValueOf(full).FieldByName("ID").Int()
	for c := range columns {
		if reflect.ValueOf(full).FieldByName(c).IsZero() {
			t.Fatalf("%T: %s has no value here to empty", full, c)
		}
		row := full
		cwCreate(t, db, &row)
		var before, stored T
		cwOK(t, db.First(&before, "id = ?", id).Error)

		var zero T
		v := reflect.ValueOf(&zero).Elem()
		v.FieldByName("ID").SetInt(id)
		v.FieldByName("UserID").SetInt(cwUser)
		got, err := write(zero, c)
		if err != nil {
			t.Fatalf("%T: emptying %s: %v", full, c, err)
		}
		cwOK(t, db.First(&stored, "id = ?", id).Error)
		for name, row := range map[string]T{"answered": got, "stored": stored} {
			want := before
			w, have := reflect.ValueOf(&want).Elem(), reflect.ValueOf(&row).Elem()
			w.FieldByName(c).SetZero()
			for _, at := range []reflect.Value{w, have} {
				at.FieldByName("UpdatedAt").Set(reflect.ValueOf(time.Time{}))
			}
			if !reflect.DeepEqual(want, row) {
				t.Errorf("%s with %s emptied:\n got %+v\nwant %+v", name, c, row, want)
			}
		}
		cwOK(t, db.Delete(new(T), "id = ?", id).Error)
	}
}
