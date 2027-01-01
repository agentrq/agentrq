// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
)

// Only cluster mode brings every answer to the server holding its request, so
// only there may an answer nobody here waits for close its card.
func TestOnlyClusterModeClosesACardNobodyHolds(t *testing.T) {
	const userID, wsID, taskID, cardID int64 = 4101, 4102, 4103, 4104
	for name, tc := range map[string]struct {
		cluster bool
		want    string
		refusal error
	}{
		"a server on its own": {false, "pending", mcp.ErrNotHeld},
		"cluster mode":        {true, "cancelled", nil},
	} {
		t.Run(name, func(t *testing.T) {
			var db dbconn.DBConn
			on := func(cfg *Config) {
				var err error
				if cfg.DB, err = openMigratedDatabase(cfg.ConfigSvc); err != nil {
					t.Fatal(err)
				}
				db = cfg.DB
				t.Cleanup(func() { db.Close(context.Background()) })
			}
			if tc.cluster {
				cluster := clusterOn(t, freeAddr(t))
				on = func(cfg *Config) {
					cluster(cfg)
					db = cfg.DB
				}
			}
			a := newTestApp(t, on)
			conn := db.Conn(context.Background())
			for _, row := range []any{
				&model.Workspace{ID: wsID, UserID: userID, Name: "w"},
				&model.Task{ID: taskID, WorkspaceID: wsID, UserID: userID, Status: "ongoing"},
				&model.Message{ID: cardID, TaskID: taskID, UserID: userID, Sender: "agent", Text: "card",
					Metadata: datatypes.JSON(`{"type":"permission_request","requestId":"r","status":"pending"}`)},
			} {
				if err := conn.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}

			srv := a.questions.(*mcp.Manager).Get(wsID, monoflake.ID(userID).String())
			err := srv.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: taskID, CardID: cardID, Behavior: "allow"})
			if err == nil || tc.refusal != nil && !errors.Is(err, tc.refusal) {
				t.Errorf("the answer returned %v", err)
			}
			var m model.Message
			if err := conn.Take(&m, cardID).Error; err != nil {
				t.Fatal(err)
			}
			var card struct{ Status string }
			if err := json.Unmarshal(m.Metadata, &card); err != nil {
				t.Fatal(err)
			}
			if card.Status != tc.want {
				t.Errorf("the card says %q, want %q", card.Status, tc.want)
			}
		})
	}
}
