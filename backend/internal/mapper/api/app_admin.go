// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromAdminSessionToHTTPResponse renders who is signed in to the admin pages,
// and the add-ons that are on.
func FromAdminSessionToHTTPResponse(id, role string, addOns []string) []byte {
	b, _ := json.Marshal(view.AdminSession{ID: id, Role: role, AddOns: addOns})
	return b
}

// FromAppAdminEntitiesToHTTPResponse renders the admins.
func FromAppAdminEntitiesToHTTPResponse(es []entity.AppAdmin) []byte {
	out := view.ListAppAdminsResponse{Admins: make([]view.AppAdmin, len(es))}
	for i, e := range es {
		out.Admins[i] = fromAppAdminEntityToView(e)
	}
	b, _ := json.Marshal(out)
	return b
}

// FromAppAdminEntityToHTTPResponse renders one admin.
func FromAppAdminEntityToHTTPResponse(e *entity.AppAdmin) []byte {
	b, _ := json.Marshal(fromAppAdminEntityToView(*e))
	return b
}

func fromAppAdminEntityToView(e entity.AppAdmin) view.AppAdmin {
	return view.AppAdmin{
		ID: monoflake.ID(e.ID).String(), Email: e.Email, LastSignedInAt: e.LastSignedInAt, CreatedAt: e.CreatedAt, DeletedAt: e.DeletedAt,
	}
}

// FromHTTPRequestToCreateAppAdminRequestEntity reads the admin to add; nil
// when the body is not JSON.
func FromHTTPRequestToCreateAppAdminRequestEntity(c fiber.Ctx) *entity.CreateAppAdminRequest {
	var rq view.CreateAppAdminRequest
	if err := json.Unmarshal(c.Body(), &rq); err != nil {
		return nil
	}
	return &entity.CreateAppAdminRequest{Email: rq.Email}
}

// FromAdminOIDCEntityToHTTPResponse renders the admins' provider, with the
// addresses to register there.
func FromAdminOIDCEntityToHTTPResponse(e *entity.AdminOIDC, callbackURLs []string) []byte {
	b, _ := json.Marshal(view.AdminOIDC{
		Enabled: e.Enabled, Name: e.Name, Issuer: e.Issuer, ClientID: e.ClientID,
		HasClientSecret: e.HasClientSecret, Scopes: e.Scopes, Icon: e.Icon, CallbackURLs: callbackURLs,
	})
	return b
}

// FromHTTPRequestToUpdateAdminOIDCRequestEntity reads the provider to save;
// nil when the body is not JSON.
func FromHTTPRequestToUpdateAdminOIDCRequestEntity(c fiber.Ctx) *entity.UpdateAdminOIDCRequest {
	var rq view.UpdateAdminOIDCRequest
	if err := json.Unmarshal(c.Body(), &rq); err != nil {
		return nil
	}
	out := entity.UpdateAdminOIDCRequest(rq)
	return &out
}

// AdminSignInClosedHTTPResponse tells the admin sign-in page that nobody can
// sign in, for want of a root access token.
func AdminSignInClosedHTTPResponse() []byte {
	b, _ := json.Marshal(view.AdminAuthConfig{Closed: true})
	return b
}

// FromAdminOIDCEntityToAuthConfigHTTPResponse renders what the admin sign-in
// page shows: nothing of the provider while it is off.
func FromAdminOIDCEntityToAuthConfigHTTPResponse(e *entity.AdminOIDC) []byte {
	var out view.AdminAuthConfig
	if e != nil && e.Enabled {
		out.OIDC = &view.AdminOIDCButton{Name: e.Name, Icon: e.Icon}
	}
	b, _ := json.Marshal(out)
	return b
}
