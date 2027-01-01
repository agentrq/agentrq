// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

// newsAsked is a News whose people get it until they say no.
type newsAsked struct {
	wants               bool
	wantsErr, choiceErr error
}

func (n *newsAsked) WantsNews(context.Context, int64) (bool, error) { return n.wants, n.wantsErr }

func (n *newsAsked) ChoseNews(_ context.Context, _ int64, on, byLink bool) error {
	if n.choiceErr == nil && !byLink {
		n.wants = on
	}
	return n.choiceErr
}

// Where an add-on has a part in the news, the settings and the export show what
// holds, not what was saved, and a choice is the add-on's first.
func TestAccountSettings_NewsAsTheAddOnHasIt(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	n := &newsAsked{wants: true}
	c := e.controller.(*controller)
	c.news, c.newsToAll = n, true
	ctx, down := context.Background(), errors.New("down")
	e.repo.EXPECT().ListAccountSettings(gomock.Any(), testUserID).Return(nil, nil).AnyTimes()
	said := func(rs *entity.AccountSettingsResponse, err error) string {
		t.Helper()
		if err != nil || !rs.NewsToAll {
			t.Fatalf("%+v, %v", rs, err)
		}
		return rs.Settings[entity.SettingsEmail][entity.SettingNews]
	}
	read := func() (*entity.AccountSettingsResponse, error) {
		return c.GetAccountSettings(ctx, entity.GetAccountSettingsRequest{UserID: testUserIDStr})
	}
	save := func(group, field, value string) (*entity.AccountSettingsResponse, error) {
		return c.UpdateAccountSettings(ctx, entity.UpdateAccountSettingsRequest{UserID: testUserIDStr, Settings: entity.AccountSettings{group: {field: value}}})
	}
	if got := said(read()); got != entity.NewsOn {
		t.Errorf("who never chose reads %q", got)
	}
	e.repo.EXPECT().SaveAccountSetting(gomock.Any(), model.AccountSetting{UserID: testUserID, Name: model.NewsSettings, Value: "{" + model.NewsRefused + "}"}).Return(nil)
	if got := said(save(entity.SettingsEmail, entity.SettingNews, entity.NewsOff)); got != entity.NewsOff {
		t.Errorf("turned off it reads %q", got)
	}
	// Another setting is no choice.
	e.repo.EXPECT().SaveAccountSetting(gomock.Any(), displayRow(`{"timeFormat":"24h"}`)).Return(nil)
	n.choiceErr = down
	if got := said(save(displayGroup, entity.SettingTimeFormat, entity.TimeFormat24h)); got != entity.NewsOff {
		t.Errorf("after another setting it reads %q", got)
	}
	// Refused by the add-on, nothing is saved.
	if _, err := save(entity.SettingsEmail, entity.SettingNews, entity.NewsOn); !errors.Is(err, down) {
		t.Errorf("not refused: %v", err)
	}
	n.wantsErr = down
	if _, err := read(); !errors.Is(err, down) {
		t.Errorf("read without the add-on: %v", err)
	}
}
