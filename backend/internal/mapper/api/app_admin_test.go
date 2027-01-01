// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestAdminsAreRenderedWithBase62IDs(t *testing.T) {
	at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	admin := entity.AppAdmin{ID: 7, Email: "a@b.co", CreatedAt: at, LastSignedInAt: &at}
	const one = `{"id":"00000000007","email":"a@b.co","lastSignedInAt":"2026-12-24T06:00:00Z","createdAt":"2026-12-24T06:00:00Z","deletedAt":null}`
	for name, c := range map[string]struct {
		got  []byte
		want string
	}{
		"session":              {FromAdminSessionToHTTPResponse("00000000001", "sys_superadmin", nil), `{"id":"00000000001","role":"sys_superadmin"}`},
		"session with add-ons": {FromAdminSessionToHTTPResponse("00000000001", "sys_superadmin", []string{"boards"}), `{"id":"00000000001","role":"sys_superadmin","addons":["boards"]}`},
		"one":                  {FromAppAdminEntityToHTTPResponse(&admin), one},
		"list":                 {FromAppAdminEntitiesToHTTPResponse([]entity.AppAdmin{admin}), `{"admins":[` + one + `]}`},
		"none":                 {FromAppAdminEntitiesToHTTPResponse(nil), `{"admins":[]}`},
		"provider": {
			FromAdminOIDCEntityToHTTPResponse(&entity.AdminOIDC{Enabled: true, Name: "N", Issuer: "I", ClientID: "C", HasClientSecret: true, Scopes: "S", Icon: "P"}, []string{"U"}),
			`{"enabled":true,"name":"N","issuer":"I","clientId":"C","hasClientSecret":true,"scopes":"S","icon":"P","callbackUrls":["U"]}`,
		},
		"sign-in on":     {FromAdminOIDCEntityToAuthConfigHTTPResponse(&entity.AdminOIDC{Enabled: true, Name: "N", Icon: "P", Issuer: "I"}), `{"oidc":{"name":"N","icon":"P"}}`},
		"sign-in off":    {FromAdminOIDCEntityToAuthConfigHTTPResponse(&entity.AdminOIDC{Name: "N"}), `{"oidc":null}`},
		"sign-in unread": {FromAdminOIDCEntityToAuthConfigHTTPResponse(nil), `{"oidc":null}`},
	} {
		if string(c.got) != c.want {
			t.Errorf("%s: got %s, want %s", name, c.got, c.want)
		}
	}
}

func TestAdminRequestsAreRead(t *testing.T) {
	var admin *entity.CreateAppAdminRequest
	var provider *entity.UpdateAdminOIDCRequest
	app := fiber.New()
	app.Post("/", func(c fiber.Ctx) error {
		admin, provider = FromHTTPRequestToCreateAppAdminRequestEntity(c), FromHTTPRequestToUpdateAdminOIDCRequestEntity(c)
		return nil
	})
	send := func(body string) {
		t.Helper()
		if _, err := app.Test(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"email":"a@b.co","enabled":true,"name":"N","issuer":"I","clientId":"C","clientSecret":"X","scopes":"S","icon":"P"}`)
	if admin == nil || admin.Email != "a@b.co" {
		t.Errorf("admin %+v", admin)
	}
	want := &entity.UpdateAdminOIDCRequest{Enabled: true, Name: "N", Issuer: "I", ClientID: "C", ClientSecret: "X", Scopes: "S", Icon: "P"}
	if !reflect.DeepEqual(provider, want) {
		t.Errorf("provider %+v", provider)
	}
	if send("not json"); admin != nil || provider != nil {
		t.Errorf("read %+v and %+v from no JSON", admin, provider)
	}
}

func TestARefusedAdminChangeSaysWhy(t *testing.T) {
	for conflict, want := range map[bool]int{false: http.StatusUnprocessableEntity, true: http.StatusConflict} {
		_, got := FromErrorToHTTPResponse(&entity.AppAdminError{Message: "taken", Conflict: conflict})
		if got != want {
			t.Errorf("conflict %v: got %d, want %d", conflict, got, want)
		}
	}
}
