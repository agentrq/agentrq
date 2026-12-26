// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A change to something removed after it was read is answered "not found",
// never as a server error, and brings nothing back.
func TestAChangeToWhatWasRemovedMeanwhileIsNotFound(t *testing.T) {
	const userID, wsID = contractUser, int64(7001)
	server, signIn := signedInApp(t)
	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	for _, row := range []any{
		&model.Machine{ID: 7000, UserID: userID, Name: "m", TokenHash: "h", Enabled: true},
		&model.Workspace{ID: wsID, UserID: userID, Name: "w"},
		&model.Event{ID: 7002, UserID: userID, Name: "deploy"},
		&model.EventTrigger{ID: 7003, UserID: userID, EventID: 7002, WorkspaceID: wsID, Title: "t", Assignee: "agent"},
		&model.Workflow{ID: 7004, UserID: userID, Name: "release"},
		&model.HookRegistration{ID: 7005, UserID: userID, Name: "ci", Enabled: true, Routes: "{}"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// The write finds no row, as when another request removed it since.
	for _, table := range []string{"machines", "workspaces", "events", "event_triggers", "workflows", "hook_registrations"} {
		if err := db.Exec("CREATE TRIGGER gone_" + table + " BEFORE UPDATE ON " + table + " BEGIN SELECT RAISE(IGNORE); END").Error; err != nil {
			t.Fatal(err)
		}
	}
	id := func(n int64) string { return monoflake.ID(n).String() }
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPatch, "/machines/" + id(7000), `{"name":"new"}`},
		{http.MethodPatch, "/workspaces/" + id(wsID), `{"workspace":{"name":"new"}}`},
		{http.MethodPost, "/workspaces/" + id(wsID) + "/archive", ""},
		{http.MethodPatch, "/events/" + id(7002), `{"payloadGuidelines":"new"}`},
		{http.MethodPatch, "/events/" + id(7002) + "/triggers/" + id(7003), `{"workspaceId":"` + id(wsID) + `","title":"new"}`},
		{http.MethodPatch, "/workflows/" + id(7004), `{"name":"new"}`},
		{http.MethodPatch, "/hooks/registrations/" + id(7005), `{"name":"new"}`},
	} {
		req := httptest.NewRequest(tc.method, "/api/v1"+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		signIn(req)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d, want 404: %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
}
