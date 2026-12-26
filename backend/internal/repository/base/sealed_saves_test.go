// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The saves of a row that holds a sealed value leave the value alone.
func TestSavesThatLeaveTheSealedValueAlone(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.AutoMigrate(&model.HookRegistration{}, &model.SlackWorkspaceLink{}); err != nil {
			t.Fatal(err)
		}
		reg := model.HookRegistration{ID: 1, UserID: 7, Name: "a", Enabled: true, Inputs: "sealed", Routes: "{}"}
		link := model.SlackWorkspaceLink{WorkspaceID: 1, AccessToken: "sealed", TokenNonce: "nonce", TeamID: "T", AutoCreated: true}
		for _, row := range []any{&reg, &link} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}

		if _, err := r.UpdateHookRegistration(ctx, model.HookRegistration{ID: 1, UserID: 7, Name: "b", Inputs: "plain"}, "Name", "Enabled"); err != nil {
			t.Fatal(err)
		}
		var gotReg model.HookRegistration
		if err := db.First(&gotReg, 1).Error; err != nil || gotReg.Name != "b" || gotReg.Enabled || gotReg.Inputs != "sealed" || gotReg.Routes != "{}" {
			t.Errorf("registration = %+v, %v", gotReg, err)
		}
		if _, err := r.UpdateHookRegistration(ctx, model.HookRegistration{ID: 1, UserID: 8, Name: "c"}, "Name"); !errors.Is(err, ErrNotFound) {
			t.Errorf("another account's: %v", err)
		}

		if err := r.SetSlackWorkspaceChannel(ctx, 1, "C9", "ops", false); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetSlackWorkspaceLink(ctx, 1)
		want := link
		want.SlackChannelID, want.SlackChannelName, want.AutoCreated = "C9", "ops", false
		if err != nil || got != want {
			t.Errorf("link = %+v, %v", got, err)
		}
		if err := r.SetSlackWorkspaceChannel(ctx, 2, "C9", "ops", false); !errors.Is(err, ErrNotFound) {
			t.Errorf("no link: %v", err)
		}

		boom := errors.New("boom")
		if err := db.Callback().Update().Before("gorm:update").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(boom) }); err != nil {
			t.Fatal(err)
		}
		if _, err := r.UpdateHookRegistration(ctx, model.HookRegistration{ID: 1, UserID: 7, Name: "c"}, "Name"); !errors.Is(err, boom) {
			t.Errorf("hook err = %v", err)
		}
		if err := r.SetSlackWorkspaceChannel(ctx, 1, "C9", "ops", false); !errors.Is(err, boom) {
			t.Errorf("slack err = %v", err)
		}
	})
}
