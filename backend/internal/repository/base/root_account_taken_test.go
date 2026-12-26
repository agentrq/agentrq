// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/tasklatency"
)

var rollupModels = []any{
	&model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
	&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
}

func tableOf(t *testing.T, db *gorm.DB, m any) string {
	t.Helper()
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(m); err != nil {
		t.Fatal(err)
	}
	return stmt.Schema.Table
}

// Every unique key that names an account has its rule for the move, or one
// added later stops a server's start where both of root's ids have a row.
func TestEveryAccountUniqueKeyHasAMoveRule(t *testing.T) {
	db, _ := crudDB(t)
	rules := map[string]string{}
	for _, k := range takenKeys {
		key := append([]string{"user_id"}, k.by...)
		if k.size > 0 {
			key = append(key, "name")
		}
		slices.Sort(key)
		rules[tableOf(t, db, k.model)] = strings.Join(key, ",")
	}
	added := map[string]bool{}
	for _, m := range rollupModels {
		added[tableOf(t, db, m)] = true
	}
	found := map[string]bool{}
	for _, m := range model.Migrated() {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			t.Fatal(err)
		}
		var keys [][]string
		var primary []string
		for _, f := range stmt.Schema.PrimaryFields {
			primary = append(primary, f.DBName)
		}
		keys = append(keys, primary)
		for _, f := range stmt.Schema.Fields {
			if f.Unique {
				keys = append(keys, []string{f.DBName})
			}
		}
		for _, i := range stmt.Schema.ParseIndexes() {
			if i.Class != "UNIQUE" {
				continue
			}
			var key []string
			for _, o := range i.Fields {
				key = append(key, o.DBName)
			}
			keys = append(keys, key)
		}
		for _, key := range keys {
			if !slices.ContainsFunc(key, func(c string) bool { return c == "user_id" || strings.HasSuffix(c, "_user_id") }) {
				continue
			}
			table := stmt.Schema.Table
			found[table] = true
			slices.Sort(key)
			if got := strings.Join(key, ","); !added[table] && rules[table] != got {
				t.Errorf("%s is unique over %s, and the move's rule is for %q: give it one in takenKeys", table, got, rules[table])
			}
		}
	}
	if len(found) != len(rules)+len(added) {
		t.Errorf("unique keys on %v; the rules name %v and %v", slices.Collect(maps.Keys(found)), slices.Collect(maps.Keys(rules)), slices.Collect(maps.Keys(added)))
	}
}

// bothIDs is a database as a release from before root had one id leaves it:
// account 1's rows from before, and root under another id with a row of the
// same unique key in every table that has one.
func bothIDs(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateOld(t, db)
	one := rootaccount.ID
	seedAccount(t, db, one, "a")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Where("1 = 1").Delete(&model.AccountIDReset{}).Error)
	// That release made the users table anew.
	must(db.Unscoped().Where("1 = 1").Delete(&model.User{}).Error)
	mustCreate(t, db, &model.User{ID: oldRoot, Email: rootaccount.Email})
	must(db.Model(&model.Memory{}).Where("user_id = ?", one).UpdateColumn("name", "memory.md").Error)

	for _, k := range takenKeys {
		var found []map[string]any
		must(db.Unscoped().Model(freshModel(k.model)).Where("user_id = ?", one).Find(&found).Error)
		if len(found) != 1 {
			t.Fatalf("%d rows of %T seeded", len(found), k.model)
		}
		found[0]["user_id"] = oldRoot
		if _, ok := found[0]["id"]; ok {
			found[0]["id"] = oldRoot
		}
		must(db.Table(tableOf(t, db, k.model)).Create(found[0]).Error)
	}
	must(db.Model(&model.AccountSetting{}).Where("user_id = ?", oldRoot).UpdateColumn("value", "newer").Error)

	for _, m := range rollupModels {
		must(db.Where("1 = 1").Delete(m).Error)
	}
	for _, m := range rollupModels[:3] {
		table := tableOf(t, db, m)
		for _, row := range []struct {
			user, period, count int64
		}{{one, 100, 3}, {oldRoot, 100, 4}, {oldRoot, 200, 5}} {
			must(db.Table(table).Create(map[string]any{"period_start": row.period, "user_id": row.user, "workspace_id": 0, "action": 1, "sub_action_id": 0, "actor": 1, "count": row.count}).Error)
		}
	}
	for _, m := range rollupModels[3:] {
		table := tableOf(t, db, m)
		for _, row := range []struct {
			user, period, value int64
		}{{one, 100, 10}, {oldRoot, 100, 30}, {oldRoot, 200, 50}} {
			var s tasklatency.Stats
			s.Add(row.value)
			must(db.Table(table).Create(&model.TaskLatencyRollup{PeriodStart: row.period, UserID: row.user, Metric: 1,
				Count: s.Count, Sum: s.Sum, Min: s.Min, Max: s.Max, Histogram: tasklatency.EncodeHist(s.Hist)}).Error)
		}
	}

	// Both wrote the same note.
	must(db.Model(&model.AgentNote{}).Where("user_id = ?", one).UpdateColumn("id", model.AgentNoteID(one, "a")).Error)
	must(db.Model(&model.Task{}).Where("user_id = ?", one).UpdateColumn("agent_note_id", model.AgentNoteID(one, "a")).Error)
	mustCreate(t, db,
		&model.AgentNote{ID: model.AgentNoteID(oldRoot, "a"), UserID: oldRoot, Text: "a"},
		&model.Task{ID: oldRoot, UserID: oldRoot, AgentNoteID: model.AgentNoteID(oldRoot, "a")},
	)
}

// Root's start goes on where both of its ids have rows of one unique key:
// settings stay as account 1 had them, counts are added up, and what has a
// name is kept under a free one.
func TestMoveRootAccountOntoRowsOfItsNewID(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		bothIDs(t, db)
		one := rootaccount.ID
		// A free name is the next one, cut to fit its column.
		long := strings.Repeat("h", 64)
		mustCreate(t, db, &model.Event{ID: 77, UserID: one, Name: "a_2"})
		for _, id := range []int64{one, oldRoot} {
			if err := db.Model(&model.Hook{}).Where("user_id = ?", id).UpdateColumn("name", long).Error; err != nil {
				t.Fatal(err)
			}
		}
		var said bytes.Buffer
		capture(t, &said)
		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		// What an agent or a person calls by name is what root used last.
		for name, m := range map[string]any{"a": &model.Event{}, "a ": &model.Workflow{}, long: &model.Hook{}} {
			var ids []int64
			if err := db.Model(m).Where("user_id = ? AND name = ?", one, strings.TrimSpace(name)).Pluck("id", &ids).Error; err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ids, []int64{oldRoot}) {
				t.Errorf("%T %q is row %v, want the one of the id root used last", m, name, ids)
			}
		}
		// One line for each thing renamed or dropped, with no row's contents.
		for _, want := range []string{
			`"table":"events","id":`, `"from":"a","to":"a_3"`,
			`"table":"workflows","id":`, `"from":"a","to":"a_2"`,
			`"from":"memory.md","to":"memory-2.md"`,
			`"table":"account_settings","name":`,
			`"table":"github_installations","installation_id":`,
			`"table":"site_shares","origin":`,
			`"table":"gitlab_connections","message"`,
			`"table":"agent_notes","id":`,
		} {
			if !strings.Contains(said.String(), want) {
				t.Errorf("no line with %s in:\n%s", want, said.String())
			}
		}
		if got := strings.Count(said.String(), "renamed"); got != 6 {
			t.Errorf("%d renames told", got)
		}
		if strings.Contains(said.String(), "newer") {
			t.Errorf("a setting's value was logged:\n%s", said.String())
		}
		names := func(m any) []string {
			t.Helper()
			var got []string
			if err := db.Unscoped().Model(m).Where("user_id = ?", one).Order("name").Pluck("name", &got).Error; err != nil {
				t.Fatal(err)
			}
			return got
		}
		for what, tc := range map[string]struct {
			got, want []string
		}{
			"events":    {names(&model.Event{}), []string{"a", "a_2", "a_3"}},
			"workflows": {names(&model.Workflow{}), []string{"a", "a_2"}},
			"hooks":     {names(&model.Hook{}), []string{strings.Repeat("h", 62) + "-2", long}},
			"presets":   {names(&model.Preset{}), []string{"a", "a-2"}},
			"memories":  {names(&model.Memory{}), []string{"memory-2.md", "memory.md"}},
			"skills":    {names(&model.Skill{}), []string{"a", "a-2"}},
		} {
			slices.Sort(tc.want)
			slices.Sort(tc.got)
			if !slices.Equal(tc.got, tc.want) {
				t.Errorf("%s are named %q, want %q", what, tc.got, tc.want)
			}
		}
		var settings []model.AccountSetting
		if err := db.Find(&settings).Error; err != nil || len(settings) != 1 || settings[0].UserID != one || settings[0].Value != "a" {
			t.Errorf("settings: %+v, %v", settings, err)
		}
		for _, m := range []any{&model.GitLabConnection{}, &model.GitHubInstallation{}, &model.SiteShare{}, &model.AccountDeletion{}} {
			if n := countRows(db, m, "user_id = ?", one); n != 1 || countRows(db, m, "user_id = ?", oldRoot) != 0 {
				t.Errorf("%T: %d rows of account 1", m, n)
			}
		}
		for _, m := range rollupModels[:3] {
			var got []model.HourlyTelemetry
			if err := db.Table(tableOf(t, db, m)).Order("period_start").Find(&got).Error; err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got[0].UserID != one || got[0].Count != 7 || got[1].UserID != one || got[1].Count != 5 {
				t.Errorf("%T: %+v", m, got)
			}
		}
		for _, m := range rollupModels[3:] {
			var got []model.TaskLatencyRollup
			if err := db.Table(tableOf(t, db, m)).Order("period_start").Find(&got).Error; err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got[0].UserID != one || got[0].Count != 2 || got[0].Sum != 40 || got[0].Min != 10 || got[0].Max != 30 ||
				got[1].UserID != one || got[1].Count != 1 || got[1].Sum != 50 {
				t.Errorf("%T: %+v", m, got)
			}
		}
		var notes []int64
		if err := db.Model(&model.AgentNote{}).Pluck("id", &notes).Error; err != nil || !slices.Equal(notes, []int64{model.AgentNoteID(one, "a")}) {
			t.Errorf("notes: %v, %v", notes, err)
		}
		if n := countRows(db, &model.Task{}, "user_id = ? AND agent_note_id = ?", one, model.AgentNoteID(one, "a")); n != 2 {
			t.Errorf("%d tasks point at the note, want 2", n)
		}
		if err := MoveRootAccount(db); err != nil {
			t.Errorf("the next start: %v", err)
		}
	})
}

// Whichever statement of the move fails, nothing has moved, and the error says
// where: the next start tries it all again.
func TestMoveRootAccountOntoRows_IsAllOrNothing(t *testing.T) {
	db, _ := crudDB(t)
	bothIDs(t, db)
	before := dump(t, db)
	at, seen := 0, 0
	fail := func(tx *gorm.DB) {
		if seen++; seen == at {
			_ = tx.AddError(errInjected)
		}
	}
	for _, err := range []error{
		db.Callback().Query().Before("gorm:query").Register("test:q", fail),
		db.Callback().Row().Before("gorm:row").Register("test:row", fail),
		db.Callback().Raw().Before("gorm:raw").Register("test:raw", fail),
		db.Callback().Create().Before("gorm:create").Register("test:c", fail),
		db.Callback().Update().Before("gorm:update").Register("test:u", fail),
		db.Callback().Delete().Before("gorm:delete").Register("test:d", fail),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	named := map[string]bool{}
	for at = 1; ; at++ {
		seen = 0
		err := MoveRootAccount(db)
		if err == nil {
			break
		}
		wantInjected(t, fmt.Sprintf("statement %d", at), err)
		failed := at
		at = 0 // while the database is read
		if !reflect.DeepEqual(dump(t, db), before) {
			t.Fatalf("statement %d left something moved", failed)
		}
		at = failed
		if table, _, ok := strings.Cut(err.Error(), ": "); ok {
			named[table] = true
		}
		if at == 1000 {
			t.Fatal("the move never got through")
		}
	}
	for _, table := range []string{"account_settings", "events", "hourly_telemetries", "monthly_task_latencies", "agent_notes", "tasks"} {
		if !named[table] {
			t.Errorf("no error named %s; they named %v", table, slices.Collect(maps.Keys(named)))
		}
	}
	if at < 100 {
		t.Errorf("only %d statements were failed", at)
	}
	// The first run that failed nowhere moved everything.
	if countRows(db, &model.User{}, "id = ?", oldRoot) != 0 {
		t.Error("root was not moved")
	}
}

// An error of what is no table is passed on as it is.
func TestInTableWithNoTable(t *testing.T) {
	db, _ := crudDB(t)
	if err := inTable(db, 5, errInjected); !errors.Is(err, errInjected) || err.Error() != errInjected.Error() {
		t.Errorf("err = %v", err)
	}
}

// Root's latency rollups are never pruned, so a long-used server has more of
// them than either database takes as parameters of one statement.
func TestMoveRootAccountWithALongHistory(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		migrateOld(t, db)
		mustCreate(t, db, &model.User{ID: oldRoot, Email: rootaccount.Email})
		rows := make([]model.HourlyTaskLatency, 66_000) // above both limits
		for i := range rows {
			rows[i] = model.HourlyTaskLatency{PeriodStart: int64(i), UserID: oldRoot, WorkspaceID: 5, Metric: 1, Count: 1}
		}
		if err := db.CreateInBatches(&rows, 500).Error; err != nil {
			t.Fatal(err)
		}
		// One period that account 1 holds already, to add into.
		mustCreate(t, db, &model.HourlyTaskLatency{PeriodStart: 7, UserID: rootaccount.ID, WorkspaceID: 5, Metric: 1, Count: 2})
		if err := MoveRootAccount(db); err != nil {
			t.Fatal(err)
		}
		if n := countRows(db, &model.HourlyTaskLatency{}, "user_id = ?", rootaccount.ID); n != int64(len(rows)) {
			t.Errorf("account 1 has %d rows", n)
		}
		var added int64
		db.Model(&model.HourlyTaskLatency{}).Where("user_id = ? AND period_start = ?", rootaccount.ID, 7).Select("count").Scan(&added)
		if added != 3 {
			t.Errorf("the shared period counts %d", added)
		}
	})
}

// capture sends the log to w for the test.
func capture(t *testing.T, w io.Writer) {
	t.Helper()
	before := zlog.Logger
	zlog.Logger = zerolog.New(w)
	t.Cleanup(func() { zlog.Logger = before })
}

// A move that is undone renames nothing and says so of nothing.
func TestAFailedMoveTellsOfNoRename(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		bothIDs(t, db)
		refused := errors.New("refused")
		SetHooks([]addon.Hooks{{AccountIDReset: func(*gorm.DB, int64, int64) error { return refused }}})
		t.Cleanup(func() { SetHooks(nil) })
		var said bytes.Buffer
		capture(t, &said)
		if err := MoveRootAccount(db); !errors.Is(err, refused) {
			t.Fatal(err)
		}
		if strings.Contains(said.String(), "renamed") || strings.Contains(said.String(), "dropped") {
			t.Errorf("told of what was undone:\n%s", said.String())
		}
	})
}
