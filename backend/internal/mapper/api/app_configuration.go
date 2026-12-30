// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// FromAppConfigurationEntitiesToHTTPResponse renders the stored config blocks.
func FromAppConfigurationEntitiesToHTTPResponse(es []entity.AppConfiguration) []byte {
	out := view.ListAppConfigurationsResponse{Configurations: make([]view.AppConfiguration, len(es))}
	for i, e := range es {
		out.Configurations[i] = fromAppConfigurationEntityToView(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromAppConfigurationEntityToHTTPResponse renders one config block.
func FromAppConfigurationEntityToHTTPResponse(e *entity.AppConfiguration) []byte {
	b, _ := json.Marshal(fromAppConfigurationEntityToView(*e))
	return b
}

func fromAppConfigurationEntityToView(e entity.AppConfiguration) view.AppConfiguration {
	v := view.AppConfiguration{Key: e.Key, Value: e.Value, Revision: e.Revision, SecretsRenewed: e.SecretsRenewed, UnusedAccounts: e.UnusedAccounts, PublishedEncryptionKey: e.PublishedEncryptionKey, Env: e.Env, AppURL: e.AppURL, SignInURLs: e.SignInURLs, DefaultBaseURL: e.DefaultBaseURL, WaitsForRestart: e.WaitsForRestart}
	if e.AddOn != nil {
		v.AddOn = &view.AppConfigurationAddOn{
			Name: e.AddOn.Name, License: e.AddOn.License, LicenseURL: e.AddOn.LicenseURL,
			LicenseEmail: e.AddOn.LicenseEmail, LicenseSubject: e.AddOn.LicenseSubject,
			LicenseField: e.AddOn.LicenseField, ServerLicensed: e.AddOn.ServerLicensed,
			EnabledEnv: e.AddOn.EnabledEnv, OffReason: e.AddOn.OffReason,
		}
	}
	return v
}

// FromHTTPRequestToUpdateAppConfigurationRequestEntity reads the block named
// by :key from the body; nil when the body is not JSON or has no value.
func FromHTTPRequestToUpdateAppConfigurationRequestEntity(c fiber.Ctx) *entity.UpdateAppConfigurationRequest {
	var rq view.UpdateAppConfigurationRequest
	if err := json.Unmarshal(c.Body(), &rq); err != nil || len(rq.Value) == 0 || string(rq.Value) == "null" {
		return nil
	}
	return &entity.UpdateAppConfigurationRequest{Key: c.Params("key"), Value: rq.Value, Revision: rq.Revision, Reason: rq.Reason, AdminID: adminID(c)}
}

// adminID is the admin signed in to the admin pages, whom the admin
// middleware names.
func adminID(c fiber.Ctx) int64 {
	id := signedin.PersonID(c)
	return monoflake.IDFromBase62(id).Int64()
}

// FromAppConfigurationHistoriesEntityToHTTPResponse renders the replaced
// versions of the config.
func FromAppConfigurationHistoriesEntityToHTTPResponse(e *entity.AppConfigurationHistories) []byte {
	out := view.ListAppConfigurationHistoriesResponse{CurrentVersion: e.CurrentVersion, Histories: make([]view.AppConfigurationHistory, len(e.Histories))}
	for i, h := range e.Histories {
		out.Histories[i] = view.AppConfigurationHistory{
			Version: h.Version, OverriddenAt: h.OverriddenAt, OverriddenBy: monoflake.ID(h.OverriddenBy).String(), OverrideReason: h.OverrideReason,
		}
	}
	b, _ := json.Marshal(out)
	return b
}

// FromHTTPRequestToRollbackAppConfigurationRequestEntity reads the version
// named by :version and the reason from the body; nil when the body is not
// JSON or the version is no number.
func FromHTTPRequestToRollbackAppConfigurationRequestEntity(c fiber.Ctx) *entity.RollbackAppConfigurationRequest {
	var rq view.RollbackAppConfigurationRequest
	version, err := strconv.ParseInt(c.Params("version"), 10, 64)
	if err != nil || json.Unmarshal(c.Body(), &rq) != nil {
		return nil
	}
	return &entity.RollbackAppConfigurationRequest{Version: version, Reason: rq.Reason, AdminID: adminID(c)}
}

// FromHTTPRequestToUploadLoginIconRequestEntity reads the image the body
// carries; nil when it is empty.
func FromHTTPRequestToUploadLoginIconRequestEntity(c fiber.Ctx) *entity.UploadLoginIconRequest {
	if len(c.Body()) == 0 {
		return nil
	}
	return &entity.UploadLoginIconRequest{Data: append([]byte(nil), c.Body()...)}
}

// FromUploadLoginIconResponseEntityToHTTPResponse renders the icon's link.
func FromUploadLoginIconResponseEntityToHTTPResponse(rs *entity.UploadLoginIconResponse) []byte {
	b, _ := json.Marshal(view.UploadLoginIconResponse{URL: rs.URL})
	return b
}
