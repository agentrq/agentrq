// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
)

func FromHTTPRequestToUpdateAccountSettingsRequestEntity(c fiber.Ctx) *entity.UpdateAccountSettingsRequest {
	var payload view.UpdateAccountSettingsRequest
	if err := json.Unmarshal(c.Body(), &payload); err != nil {
		return nil
	}
	settings := entity.AccountSettings{}
	if d := payload.Display; d != nil {
		display := map[string]string{}
		if d.TimeFormat != nil {
			display[entity.SettingTimeFormat] = *d.TimeFormat
		}
		settings[entity.SettingsDisplay] = display
	}
	if e := payload.Email; e != nil {
		email := map[string]string{}
		if e.News != nil {
			email[entity.SettingNews] = *e.News
		}
		settings[entity.SettingsEmail] = email
	}
	return &entity.UpdateAccountSettingsRequest{Settings: settings}
}

func FromHTTPRequestToDeleteAccountRequestEntity(c fiber.Ctx) *entity.DeleteAccountRequest {
	var payload view.DeleteAccountRequest
	if err := json.Unmarshal(c.Body(), &payload); err != nil {
		return nil
	}
	return &entity.DeleteAccountRequest{Confirmation: payload.Confirmation}
}

func FromAccountSettingsResponseEntityToHTTPResponse(rs *entity.AccountSettingsResponse) []byte {
	payload, _ := json.Marshal(view.AccountSettingsResponse{Settings: accountSettingsView(rs.Settings), NewsToAll: rs.NewsToAll})
	return payload
}

func accountSettingsView(s entity.AccountSettings) view.AccountSettings {
	return view.AccountSettings{
		Display: view.DisplaySettings{TimeFormat: s[entity.SettingsDisplay][entity.SettingTimeFormat]},
		Email:   view.EmailSettings{News: s[entity.SettingsEmail][entity.SettingNews]},
	}
}
