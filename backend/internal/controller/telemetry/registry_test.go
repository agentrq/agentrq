// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"context"
	"testing"

	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func registryNames(t *testing.T, db *gorm.DB) map[uint8]string {
	t.Helper()
	var rows []model.TelemetryAddOnAction
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[uint8]string{}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out
}

// Each add-on action gets an id once, named addon.<add-on>.<action>, and
// keeps it at every start; one no add-on lists any more keeps its id, which
// no other is given; outcomes share their action's. A row is stored under
// its action's id.
func TestRegisterAddOnActions(t *testing.T) {
	db := openMemDB(t, &model.Telemetry{}, &model.TelemetryAddOnAction{})
	conn := &memDBConn{db: db}
	first := New(Params{DB: conn, AddOnActions: []AddOnAction{{Label: "teams.team_create"}, {Label: "projects.issue_create"}}}).(*controller)
	if err := first.registerAddOnActions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := registryNames(t, db); len(got) != 2 || got[1] != "addon.projects.issue_create" || got[2] != "addon.teams.team_create" {
		t.Fatalf("registry %v", got)
	}

	again := New(Params{DB: conn, AddOnActions: []AddOnAction{{Label: "teams.push", Outcomes: []string{"failed"}}, {Label: "teams.team_create"}}}).(*controller)
	if err := again.registerAddOnActions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := registryNames(t, db); len(got) != 3 || got[1] != "addon.projects.issue_create" || got[2] != "addon.teams.team_create" || got[3] != "addon.teams.push" {
		t.Fatalf("registry after a second start %v", got)
	}
	again.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: "teams.team_create", ResourceType: entity.ResourceAddOn})
	again.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, SubAction: "teams.push.failed", ResourceType: entity.ResourceAddOn})
	if rows := queued(again); len(rows) != 2 || rows[0].SubActionID != 2 || rows[1].SubActionID != 3 || rows[0].Action != model.ActionIDAddOn {
		t.Fatalf("queued %+v", rows)
	}
}

// Instances starting together race for an id: one that lost it reads again
// and takes the next.
func TestRegisterAddOnActions_Race(t *testing.T) {
	db := openMemDB(t, &model.TelemetryAddOnAction{})
	raced := false
	if err := db.Callback().Create().Before("gorm:create").Register("rival", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*[]model.TelemetryAddOnAction); ok && !raced {
			raced = true
			tx.Session(&gorm.Session{NewDB: true}).Exec("INSERT INTO telemetry_addon_actions (id, name) VALUES (1, 'addon.rival.x')")
		}
	}); err != nil {
		t.Fatal(err)
	}
	c := New(Params{DB: &memDBConn{db: db}, AddOnActions: []AddOnAction{{Label: "teams.team_create"}}}).(*controller)
	if err := c.registerAddOnActions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := registryNames(t, db); !raced || got[1] != "addon.rival.x" || got[2] != "addon.teams.team_create" || c.addOnIDs["teams.team_create"] != 2 {
		t.Fatalf("registry %v, ids %v", got, c.addOnIDs)
	}
}

// Past the last id an action is stored as unknown; with storage off, or no
// database, nothing is registered; a registry that cannot be read is an
// error, which Start only logs.
func TestRegisterAddOnActions_Limits(t *testing.T) {
	db := openMemDB(t, &model.TelemetryAddOnAction{})
	if err := db.Create(&model.TelemetryAddOnAction{ID: 255, Name: "addon.full.x"}).Error; err != nil {
		t.Fatal(err)
	}
	c := New(Params{DB: &memDBConn{db: db}, AddOnActions: []AddOnAction{{Label: "teams.team_create"}}}).(*controller)
	if err := c.registerAddOnActions(context.Background()); err != nil || len(registryNames(t, db)) != 1 || c.addOnIDs["teams.team_create"] != 0 {
		t.Fatalf("past the last id: %v, %v", err, c.addOnIDs)
	}
	for name, p := range map[string]Params{
		"storage off": {DB: &memDBConn{db: db}, SkipStorage: true, AddOnActions: []AddOnAction{{Label: "a.b"}}},
		"no database": {AddOnActions: []AddOnAction{{Label: "a.b"}}},
	} {
		if err := New(p).(*controller).registerAddOnActions(context.Background()); err != nil || len(registryNames(t, db)) != 1 {
			t.Errorf("%s: %v", name, err)
		}
	}
	empty := New(Params{DB: &memDBConn{db: openMemDB(t)}, AddOnActions: []AddOnAction{{Label: "a.b"}}}).(*controller)
	if err := empty.registerAddOnActions(context.Background()); err == nil {
		t.Error("a registry with no table read")
	}
}
