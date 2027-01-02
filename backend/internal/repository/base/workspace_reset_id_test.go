// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"go/types"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/storedlink"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	rsUser  = int64(482467435371298817)
	rsOld   = int64(710000000000000001)
	rsNew   = int64(710000000000000099)
	rsFork  = int64(710000000000000002)
	rsOther = int64(710000000000000003)
)

// forEachResetDB runs fn on each of forEachDB's databases, with every table
// there is, holding a workspace with one row in each table a reset touches,
// a fork, and another workspace. No add-on is registered: what the add-ons'
// rows hear of a reset is their WorkspaceIDReset hook's (TestWorkspaceHooks).
func forEachResetDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, repo Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		// One transaction, so that SQLite waits for the disk once.
		if err := db.Transaction(func(tx *gorm.DB) error {
			migrateAll(t, tx)
			seedReset(t, tx)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, repo)
	})
}

func seedReset(t *testing.T, db *gorm.DB) {
	t.Helper()
	past := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, w := range []model.Workspace{
		{ID: rsOld, UserID: rsUser, Name: "app", CreatedAt: past, UpdatedAt: past},
		{ID: rsFork, UserID: rsUser, Name: "app-fork", ForkOfID: rsOld, CreatedAt: past, UpdatedAt: past},
		{ID: rsOther, UserID: rsUser, Name: "other", CreatedAt: past, UpdatedAt: past},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatalf("seed workspace: %v", err)
		}
	}
	seedNaming(t, db, rsOld, 1)
	rows := []any{
		&model.SkillShare{ID: 1, SkillID: 1, TargetWorkspaceID: rsOld},
		&model.PanoDoc{ID: 1, CreatedByWorkspaceID: rsOld, UpdatedByWorkspaceID: rsOld},
		&model.PanoDoc{ID: 2, CreatedByWorkspaceID: rsOther, UpdatedByWorkspaceID: rsOld},
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
}

// seedNaming writes one row naming the workspace in each table a reset
// touches, with ids from first on: its task's is first.
func seedNaming(t *testing.T, db *gorm.DB, workspaceID, first int64) {
	t.Helper()
	for i, m := range resetTables() {
		row := reflect.New(reflect.TypeOf(m).Elem())
		row.Elem().FieldByName("WorkspaceID").SetInt(workspaceID)
		if fork := row.Elem().FieldByName("ForkWorkspaceID"); fork.IsValid() {
			fork.SetInt(workspaceID)
		}
		if other := row.Elem().FieldByName("OtherID"); other.IsValid() {
			other.SetInt(first) // one that was merged into it
		}
		if origin := row.Elem().FieldByName("Origin"); origin.IsValid() {
			origin.SetString(fmt.Sprint("https://", workspaceID, ".example")) // one share a site
		}
		if id := row.Elem().FieldByName("ID"); id.IsValid() && id.Kind() == reflect.Int64 {
			id.SetInt(first + int64(i))
		}
		if task := row.Elem().FieldByName("TaskID"); task.IsValid() && task.Kind() == reflect.Int64 {
			task.SetInt(first) // Postgres holds some to a task there is
		}
		if err := db.Create(row.Interface()).Error; err != nil {
			t.Fatalf("seed %T: %v", m, err)
		}
	}
}

func ptrTo[T any](v T) *T { return &v }

// attachments is an attachment list whose link names the file's key.
func attachments(workspaceID int64) datatypes.JSON {
	return datatypes.JSON(`[{"id":"a1","filename":"a.png","mimeType":"image/png","url":"https://files.example/` + storage.AttachmentKey(workspaceID, 1, "a1") + `"}]`)
}

func TestResetWorkspaceID_MovesEveryRowNamingTheWorkspace(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		past := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := db.Model(&model.Task{}).Where("id = ?", 1).UpdateColumns(map[string]any{"attachments": attachments(rsOld), "updated_at": past}).Error; err != nil {
			t.Fatal(err)
		}
		// A fork's files are kept under its parent; another workspace's are not.
		for _, task := range []model.Task{
			{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Attachments: attachments(rsOld)},
			{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Attachments: attachments(rsOther)},
			// Another workspace's task that this one delegated to it.
			{ID: 700, WorkspaceID: rsOther, UserID: rsUser, CreatedByWorkspaceID: rsOld},
		} {
			if err := db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, msg := range []model.Message{
			{ID: 1, TaskID: 1, Attachments: attachments(rsOld)},
			{ID: 2, TaskID: 500, Attachments: attachments(rsOld)},
			{ID: 3, TaskID: 600, Attachments: attachments(rsOther)},
			// Its agent's message, and its status change, on another's task.
			{ID: 4, TaskID: 700, UserID: rsUser, ByWorkspaceID: rsOld},
		} {
			if err := db.Create(&msg).Error; err != nil {
				t.Fatal(err)
			}
		}

		if err := db.Create(&model.TaskStateTransition{ID: 900, TaskID: 700, UserID: rsUser, WorkspaceID: rsOther, ByWorkspaceID: rsOld}).Error; err != nil {
			t.Fatal(err)
		}

		if _, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser); err != nil {
			t.Fatalf("reset: %v", err)
		}
		var byMsg model.Message
		db.First(&byMsg, 4)
		var byMove model.TaskStateTransition
		db.First(&byMove, 900)
		if byMsg.ByWorkspaceID != rsNew || byMove.ByWorkspaceID != rsNew {
			t.Errorf("its agent's message and status change are put down to %d and %d, want the new id %d", byMsg.ByWorkspaceID, byMove.ByWorkspaceID, rsNew)
		}

		var w model.Workspace
		if err := db.First(&w, rsNew).Error; err != nil {
			t.Fatalf("the workspace is not under its new id: %v", err)
		}
		if w.Name != "app" || !w.UpdatedAt.Equal(past) {
			t.Errorf("the workspace under the new id is %q updated at %v, want app updated at %v", w.Name, w.UpdatedAt, past)
		}
		var n int64
		db.Model(&model.Workspace{}).Where("id = ?", rsOld).Count(&n)
		if n != 0 {
			t.Errorf("%d workspaces are still under the old id, want 0", n)
		}
		var fork model.Workspace
		db.First(&fork, rsFork)
		if fork.ForkOfID != rsNew {
			t.Errorf("the fork is a fork of %d, want the new id %d", fork.ForkOfID, rsNew)
		}
		for _, m := range resetTables() {
			if c := countIn(t, db, m, rsNew); c != 1 {
				t.Errorf("%d rows of %T name the new id, want 1", c, m)
			}
			if c := countIn(t, db, m, rsOld); c != 0 {
				t.Errorf("%d rows of %T still name the old id, want 0", c, m)
			}
		}
		// The log records it, for an add-on that was not there.
		if log, err := repo.ListWorkspaceIDResets(context.Background(), time.Now().Add(-time.Minute)); err != nil || len(log) != 1 || log[0].OldID != rsOld || log[0].NewID != rsNew || log[0].UserID != rsUser {
			t.Errorf("the reset log %+v, %v", log, err)
		}
		if log, err := repo.ListWorkspaceIDResets(context.Background(), time.Now().Add(time.Minute)); err != nil || len(log) != 0 {
			t.Errorf("the reset log after now %+v, %v", log, err)
		}
		var intoFork int64
		db.Model(&model.SiteShare{}).Where("fork_workspace_id = ?", rsNew).Count(&intoFork)
		if intoFork != 1 {
			t.Errorf("%d sites shared into it name its new id, want 1", intoFork)
		}
		var share model.SkillShare
		db.First(&share, 1)
		if share.TargetWorkspaceID != rsNew {
			t.Errorf("the skill share targets %d, want the new id %d", share.TargetWorkspaceID, rsNew)
		}
		var docs []model.PanoDoc
		db.Order("id").Find(&docs)
		if docs[0].CreatedByWorkspaceID != rsNew || docs[0].UpdatedByWorkspaceID != rsNew || docs[1].CreatedByWorkspaceID != rsOther || docs[1].UpdatedByWorkspaceID != rsNew {
			t.Errorf("the Pano docs were written by %d/%d and %d/%d, want %d/%d and %d/%d",
				docs[0].CreatedByWorkspaceID, docs[0].UpdatedByWorkspaceID, docs[1].CreatedByWorkspaceID, docs[1].UpdatedByWorkspaceID,
				rsNew, rsNew, rsOther, rsNew)
		}

		var delegated model.Task
		db.First(&delegated, 700)
		if delegated.CreatedByWorkspaceID != rsNew {
			t.Errorf("the delegated task names %d as its delegator, want the new id %d", delegated.CreatedByWorkspaceID, rsNew)
		}

		var task model.Task
		db.First(&task, 1)
		if !task.UpdatedAt.Equal(past) {
			t.Errorf("the task was updated at %v, want it left at %v: a reset must not reorder tasks", task.UpdatedAt, past)
		}
		for id, want := range map[int64]datatypes.JSON{1: attachments(rsNew), 500: attachments(rsNew), 600: attachments(rsOther)} {
			var tk model.Task
			db.First(&tk, id)
			if !sameJSON(tk.Attachments, string(want)) {
				t.Errorf("task %d's attachments are %s, want %s", id, tk.Attachments, want)
			}
		}
		for id, want := range map[int64]datatypes.JSON{1: attachments(rsNew), 2: attachments(rsNew), 3: attachments(rsOther)} {
			var msg model.Message
			db.First(&msg, id)
			if !sameJSON(msg.Attachments, string(want)) {
				t.Errorf("message %d's attachments are %s, want %s", id, msg.Attachments, want)
			}
		}
	})
}

func TestResetWorkspaceID_AnotherAccountsWorkspaceIsNotFound(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		_, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser+1)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("a reset by another account returned %v, want ErrNotFound", err)
		}
		if c := countIn(t, db, &model.Task{}, rsOld); c != 1 {
			t.Errorf("%d tasks are under the old id, want the 1 left where it was", c)
		}
	})
}

// Whichever statement fails, every table is as it was.
func TestResetWorkspaceID_AFailureAtAnyStepChangesNothing(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		mustCreate(t, db,
			&model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Attachments: attachments(rsOld)},
			&model.Message{ID: 1, TaskID: 500, Attachments: attachments(rsOld)})
		seedImportPlace(t, db, rsUser, rsOld)
		before := everyRow(t, db)
		for step := 1; ; step++ {
			ran := failNth(db, step)
			_, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser)
			reached := *ran >= step
			failNth(db, 0)
			if !reached {
				if err != nil {
					t.Fatalf("a reset with no failure returned %v", err)
				}
				// Its last statements are the task's links and the message's.
				if step <= len(workspaceIDTables)+4 {
					t.Fatalf("the reset ran only %d statements", step-1)
				}
				return
			}
			if !errors.Is(err, errInjected) {
				t.Fatalf("a reset failing at statement %d returned %v, want %v", step, err, errInjected)
			}
			if after := everyRow(t, db); !reflect.DeepEqual(after, before) {
				t.Fatalf("a reset failing at statement %d left\n%v, want\n%v", step, after, before)
			}
		}
	})
}

// everyRow is every table's rows as text, sorted.
func everyRow(t *testing.T, db *gorm.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, m := range model.Migrated() {
		var rows []map[string]any
		if err := db.Unscoped().Model(m).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		name := reflect.TypeOf(m).Elem().Name()
		for _, row := range rows {
			out[name] = append(out[name], fmt.Sprint(row))
		}
		sort.Strings(out[name])
	}
	return out
}

// A task's and a message's attachments come out the same on both databases:
// the link of each file kept under the old id moves, and nothing else that
// reads like it.
func TestResetWorkspaceID_MovesOnlyTheLinks(t *testing.T) {
	link := func(workspaceID int64, id string) string {
		return "https://files.example/" + storage.AttachmentKey(workspaceID, 1, id)
	}
	from, to := storage.AttachmentPrefix(rsOld), storage.AttachmentPrefix(rsNew)
	file := func(name, url string) string {
		return `{"id":"a1","filename":"` + name + `","mimeType":"text/plain","data":"","url":"` + url + `"}`
	}
	unnamed := `{"id":"a2","filename":"b.png","mimeType":"image/png","data":""}`
	cases := []struct{ name, stored, want string }{
		{"no column", "", ""},
		{"null", `null`, `null`},
		{"an empty list", `[]`, `[]`},
		{"one", `[` + file("a.png", link(rsOld, "a1")) + `]`, `[` + file("a.png", link(rsNew, "a1")) + `]`},
		{"several, in their order",
			`[` + file("a.png", link(rsOld, "a1")) + `,` + unnamed + `,` + file("c", link(rsOther, "a3")) + `,` + file("d", link(rsOld, "a4")) + `]`,
			`[` + file("a.png", link(rsNew, "a1")) + `,` + unnamed + `,` + file("c", link(rsOther, "a3")) + `,` + file("d", link(rsNew, "a4")) + `]`},
		{"a name that reads like a link",
			`[` + file("/"+from+"a.png", link(rsOld, "a1")) + `,` + file("https://files.example/"+from+"00000000001/a1", "") + `]`,
			`[` + file("/"+from+"a.png", link(rsNew, "a1")) + `,` + file("https://files.example/"+from+"00000000001/a1", "") + `]`},
		{"a link that only ends in the old id's", `[` + file("a", "https://files.example/x"+from+"00000000001/a1") + `]`, `[` + file("a", "https://files.example/x"+from+"00000000001/a1") + `]`},
		{"special characters, and a key of no file's", `[{"filename":"<é&\"\\>.png","url":"/` + from + `00000000001/a1","size":12345678901234567890}]`, `[{"filename":"<é&\"\\>.png","url":"/` + to + `00000000001/a1","size":12345678901234567890}]`},
		{"a link that is no text", `[{"id":"/` + from + `","url":7}]`, `[{"id":"/` + from + `","url":7}]`},
		{"no list of files", `{"url":"/` + from + `00000000001/a1"}`, `{"url":"/` + from + `00000000001/a1"}`},
	}
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		for i, tc := range cases {
			id := int64(1000 + i)
			mustCreate(t, db,
				&model.Task{ID: id, WorkspaceID: rsOld, UserID: rsUser, Attachments: datatypes.JSON(tc.stored)},
				&model.Message{ID: id, TaskID: id, UserID: rsUser, Text: "see /" + from, Attachments: datatypes.JSON(tc.stored)})
		}
		if _, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser); err != nil {
			t.Fatal(err)
		}
		for i, tc := range cases {
			var task model.Task
			var msg model.Message
			if err := errors.Join(db.First(&task, 1000+i).Error, db.First(&msg, 1000+i).Error); err != nil {
				t.Fatal(err)
			}
			same := func(got datatypes.JSON) bool { return string(got) == tc.want || sameJSON(got, tc.want) }
			if !same(task.Attachments) || !same(msg.Attachments) {
				t.Errorf("%s: the task holds %s and the message %s, want %s", tc.name, task.Attachments, msg.Attachments, tc.want)
			}
			if msg.Text != "see /"+from {
				t.Errorf("%s: the message reads %q", tc.name, msg.Text)
			}
		}
	})
}

// Every column naming a workspace must move with it, or a reset leaves the
// row behind under an id nothing has any more.
func TestResetWorkspaceID_CoversEveryColumnNamingAWorkspace(t *testing.T) {
	_, imp := sourceTypes()
	pkg, err := imp.Import("github.com/agentrq/agentrq/backend/internal/data/model")
	if err != nil {
		t.Fatalf("load the model package: %v", err)
	}
	// Rows a query reads out of the tables, never stored: the tables they
	// come from are the ones the reset moves.
	queryResults := map[string]bool{"TaskLatencyRollup": true, "WorkspaceStatsRow": true, "AccountImportHeld": true, "MovedAccount": true, "WorkspaceMerge": true}
	var found []string
	for _, name := range pkg.Scope().Names() {
		st, ok := pkg.Scope().Lookup(name).Type().Underlying().(*types.Struct)
		if !ok || queryResults[name] {
			continue
		}
		for i := 0; i < st.NumFields(); i++ {
			// A TeamWorkspaceID names a team workspace, which no reset moves.
			if f := st.Field(i).Name(); strings.HasSuffix(f, "WorkspaceID") && !strings.HasSuffix(f, "TeamWorkspaceID") || f == "ForkOfID" {
				found = append(found, name+"."+f)
			}
		}
	}
	covered := map[string]bool{
		"Workspace.ForkOfID":                true,
		"SiteShare.ForkWorkspaceID":         true,
		"SkillShare.TargetWorkspaceID":      true,
		"PanoDoc.CreatedByWorkspaceID":      true,
		"PanoDoc.UpdatedByWorkspaceID":      true,
		"Task.CreatedByWorkspaceID":         true,
		"Message.ByWorkspaceID":             true,
		"TaskStateTransition.ByWorkspaceID": true,
	}
	for _, m := range resetTables() {
		covered[reflect.TypeOf(m).Elem().Name()+".WorkspaceID"] = true
	}
	var missing []string
	for _, f := range found {
		if !covered[f] {
			missing = append(missing, f)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("ResetWorkspaceID does not move %v; add the model to workspaceIDTables", missing)
	}
	if len(found) != len(covered) {
		t.Errorf("the model package has %d columns naming a workspace and the reset moves %d", len(found), len(covered))
	}
}

// A second reset in the same process moves every row too: UpdateColumn writes
// the new id back into the model it is given, so a shared model left the
// tables keyed by workspace_id matching nothing on the next reset.
func TestResetWorkspaceID_ASecondResetMovesEveryRowToo(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		for _, move := range [][2]int64{{rsOld, rsNew}, {rsNew, rsNew + 1}} {
			if _, err := repo.ResetWorkspaceID(context.Background(), move[0], move[1], rsUser); err != nil {
				t.Fatalf("reset to %d: %v", move[1], err)
			}
			for _, m := range workspaceIDTables {
				if c := countIn(t, db, m, move[1]); c != 1 {
					t.Errorf("reset to %d: %d rows of %T name it, want 1", move[1], c, m)
				}
			}
		}
	})
}

// resetTables are the tables a reset moves by workspace_id: the server's.
// An add-on's are its WorkspaceIDReset hook's to move.
func resetTables() []any {
	return append([]any{}, workspaceIDTables...)
}

// The accounts' reset log is read since a moment, oldest first.
func TestListAccountIDResets(t *testing.T) {
	db, repo := hooked(t, &hookRec{})
	for _, r := range []model.AccountIDReset{{OldID: 7, NewID: 1, ResetAt: dbT0.Add(time.Hour)}, {OldID: 8, NewID: 1, ResetAt: dbT0}, {OldID: 9, NewID: 1, ResetAt: dbT0.Add(-time.Hour)}} {
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ListAccountIDResets(context.Background(), dbT0)
	if err != nil || len(got) != 2 || got[0].OldID != 8 || got[1].OldID != 7 || got[1].NewID != 1 {
		t.Fatalf("resets %+v, %v", got, err)
	}
}

// A card's media is a link stored in its message: it moves with the file's,
// whether a store made it or it is the API's own route, and only where it is
// the whole of a string.
func TestResetWorkspaceID_MovesTheLinksInCards(t *testing.T) {
	public := func(workspaceID int64) string {
		return "https://files.example/" + storage.AttachmentKey(workspaceID, 1, "a1")
	}
	card := func(link, route, forks string) datatypes.JSON {
		return datatypes.JSON(`{"type":"a2ui","messages":[{"url":"` + link + `"},{"url":"` + route + `"},{"url":"` + forks + `"},` +
			`{"text":"see ` + public(rsOld) + `"},{"text":"\"` + public(rsOld) + `\" it was"},{"url":"` + public(rsOld) + `x"}]}`)
	}
	forks := storage.AttachmentRoute(rsFork, 1, "a2")
	files := func(link string) datatypes.JSON {
		return datatypes.JSON(`[{"id":"a1","url":"` + link + `"},{"id":"a2"},null]`)
	}
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		mustCreate(t, db,
			&model.Message{ID: 1, TaskID: 1, UserID: rsUser, Attachments: files(public(rsOld)),
				Metadata: card(public(rsOld), storage.AttachmentRoute(rsOld, 1, "a2"), forks)},
			// No store made a link, so only the card changes.
			&model.Message{ID: 2, TaskID: 1, UserID: rsUser, Attachments: datatypes.JSON(`[{"id":"a2"}]`),
				Metadata: datatypes.JSON(`{"url":"` + storage.AttachmentRoute(rsOld, 1, "a2") + `"}`)})
		if _, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser); err != nil {
			t.Fatal(err)
		}
		var first, second model.Message
		if err := errors.Join(db.First(&first, 1).Error, db.First(&second, 2).Error); err != nil {
			t.Fatal(err)
		}
		if want := card(public(rsNew), storage.AttachmentRoute(rsNew, 1, "a2"), forks); !sameJSON(first.Metadata, string(want)) {
			t.Errorf("the card holds %s, want %s", first.Metadata, want)
		}
		if want := files(public(rsNew)); !sameJSON(first.Attachments, string(want)) {
			t.Errorf("its files are %s, want %s", first.Attachments, want)
		}
		if want := `{"url":"` + storage.AttachmentRoute(rsNew, 1, "a2") + `"}`; !sameJSON(second.Metadata, want) {
			t.Errorf("the card of a file with no link holds %s, want %s", second.Metadata, want)
		}
		if string(second.Attachments) == "" || !sameJSON(second.Attachments, `[{"id":"a2"}]`) {
			t.Errorf("its files are %s, want them as they were", second.Attachments)
		}
	})
}

// A card updated since a bucket's links moved holds the link as it is read,
// the list still the one saved: both move.
func TestResetWorkspaceID_MovesACardsLinkAsItIsRead(t *testing.T) {
	storedlink.SetMoves(storedlink.Move{From: "https://bucket.example/artifacts", To: "https://app.example/storage/artifacts"})
	t.Cleanup(func() { storedlink.SetMoves() })
	link := func(workspaceID int64) string {
		return "https://bucket.example/artifacts/" + storage.AttachmentKey(workspaceID, 1, "a1")
	}
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		mustCreate(t, db, &model.Message{ID: 1, TaskID: 1, UserID: rsUser,
			Attachments: datatypes.JSON(`[{"id":"a1","url":"` + link(rsOld) + `"}]`),
			Metadata:    datatypes.JSON(`{"saved":"` + link(rsOld) + `","read":"` + storedlink.Read(link(rsOld)) + `"}`)})
		if _, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser); err != nil {
			t.Fatal(err)
		}
		var msg model.Message
		if err := db.First(&msg, 1).Error; err != nil {
			t.Fatal(err)
		}
		if want := `{"saved":"` + link(rsNew) + `","read":"` + storedlink.Read(link(rsNew)) + `"}`; !sameJSON(msg.Metadata, want) {
			t.Errorf("the card holds %s, want %s", msg.Metadata, want)
		}
	})
}

// SQLite keeps what is no JSON in a list's column too: it is left as it is,
// and stops no reset.
func TestResetWorkspaceID_LeavesAColumnThatIsNoJSON(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		if db.Name() == "postgres" {
			t.Skip("jsonb holds JSON only")
		}
		for i, column := range []string{"", "not json"} {
			if err := db.Exec("UPDATE tasks SET attachments = ? WHERE id = ?", column, 1).Error; err != nil {
				t.Fatal(err)
			}
			move := [][2]int64{{rsOld, rsNew}, {rsNew, rsNew + 1}}[i]
			if _, err := repo.ResetWorkspaceID(context.Background(), move[0], move[1], rsUser); err != nil {
				t.Fatalf("a reset with %q in the column: %v", column, err)
			}
			var got string
			if err := db.Raw("SELECT attachments FROM tasks WHERE id = 1").Scan(&got).Error; err != nil || got != column {
				t.Errorf("the column is %q, %v, want %q", got, err, column)
			}
		}
	})
}

// A list written while a reset runs keeps what was written: the reset waits
// for it, and moves the links it then holds.
func TestResetWorkspaceID_KeepsAListWrittenMeanwhile(t *testing.T) {
	list := func(workspaceID int64, ids ...string) datatypes.JSON {
		files := make([]string, len(ids))
		for i, id := range ids {
			files[i] = `{"id":"` + id + `","url":"/` + storage.AttachmentKey(workspaceID, 500, id) + `"}`
		}
		return datatypes.JSON("[" + strings.Join(files, ",") + "]")
	}
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		if db.Name() != "postgres" {
			t.Skip("SQLite has one writer")
		}
		// A fork's task: no earlier step of the reset writes its row.
		mustCreate(t, db, &model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Attachments: list(rsOld, "a1")},
			&model.Message{ID: 1, TaskID: 500, Attachments: list(rsOld, "a1")})
		tx := db.Begin()
		for _, m := range []any{&model.Task{ID: 500}, &model.Message{ID: 1}} {
			if err := tx.Model(m).UpdateColumn("attachments", list(rsOld, "a1", "a2")).Error; err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error)
		var moved []model.TaskAttachment
		go func() {
			var err error
			moved, err = repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser)
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("the reset did not wait: %v", err)
		case <-time.After(500 * time.Millisecond):
		}
		if err := errors.Join(tx.Commit().Error, <-done); err != nil {
			t.Fatal(err)
		}
		var task model.Task
		var msg model.Message
		if err := errors.Join(db.First(&task, 500).Error, db.First(&msg, 1).Error); err != nil {
			t.Fatal(err)
		}
		if want := string(list(rsNew, "a1", "a2")); !sameJSON(task.Attachments, want) || !sameJSON(msg.Attachments, want) {
			t.Errorf("the task holds %s and the message %s, want %s", task.Attachments, msg.Attachments, want)
		}
		// The file written meanwhile is among those returned, to be copied.
		if !slices.Contains(moved, model.TaskAttachment{TaskID: 500, ID: "a2"}) {
			t.Errorf("returned %+v, want the file written meanwhile", moved)
		}
	})
}

// The reset returns each file the tasks and messages list, for its blob to be
// copied, and none of another workspace's.
func TestResetWorkspaceID_ReturnsTheListedFiles(t *testing.T) {
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		mustCreate(t, db,
			&model.Task{ID: 500, WorkspaceID: rsFork, UserID: rsUser, Attachments: datatypes.JSON(`[{"id":"a1","mimeType":"image/png"},{"filename":"no id"},null]`)},
			&model.Message{ID: 1, TaskID: 500, Attachments: datatypes.JSON(`[{"id":"a2","mimeType":7}]`)},
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Attachments: attachments(rsOther)})
		got, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser)
		want := []model.TaskAttachment{{TaskID: 500, ID: "a1", MimeType: "image/png"}, {TaskID: 500, ID: "a2"}}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("returned %+v, %v, want %+v", got, err, want)
		}
	})
}

// A link moves when the task it names is being reset, as only those tasks'
// files are copied: a scheduled run shares its template's.
func TestResetWorkspaceID_MovesAScheduledRunsSharedFiles(t *testing.T) {
	list := func(workspaceID, taskID int64) datatypes.JSON {
		return datatypes.JSON(`[{"id":"a1","url":"/` + storage.AttachmentKey(workspaceID, taskID, "a1") + `"}]`)
	}
	forEachResetDB(t, func(t *testing.T, db *gorm.DB, repo Repository) {
		mustCreate(t, db,
			// A template here with a run moved away, and one moved away with a
			// run here. A task moved away keeps its own files where they were.
			&model.Task{ID: 500, WorkspaceID: rsOld, UserID: rsUser, Attachments: list(rsOld, 500)},
			&model.Task{ID: 501, WorkspaceID: rsOther, UserID: rsUser, ParentID: 500, Attachments: list(rsOld, 500)},
			&model.Task{ID: 600, WorkspaceID: rsOther, UserID: rsUser, Attachments: list(rsOld, 600)},
			&model.Task{ID: 601, WorkspaceID: rsOld, UserID: rsUser, ParentID: 600, Attachments: list(rsOld, 600)},
			&model.Task{ID: 502, WorkspaceID: rsOther, UserID: rsUser, ParentID: 500, Attachments: list(rsOld, 502)})
		files, err := repo.ResetWorkspaceID(context.Background(), rsOld, rsNew, rsUser)
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[int64]datatypes.JSON{500: list(rsNew, 500), 501: list(rsNew, 500), 600: list(rsOld, 600), 601: list(rsOld, 600), 502: list(rsOld, 502)} {
			var task model.Task
			if err := db.First(&task, id).Error; err != nil {
				t.Fatal(err)
			}
			if !sameJSON(task.Attachments, string(want)) {
				t.Errorf("task %d holds %s, want %s", id, task.Attachments, want)
			}
		}
		if slices.ContainsFunc(files, func(a model.TaskAttachment) bool { return a.TaskID == 501 || a.TaskID == 502 }) {
			t.Errorf("returned %+v, want none of a task elsewhere", files)
		}
	})
}
