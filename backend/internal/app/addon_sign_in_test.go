// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// One add-on signs people in: a second refuses the start by name, and so does
// one that lacks a part of it.
func TestCheckAddOnAuthn(t *testing.T) {
	whole := func() *addon.Authn {
		return &addon.Authn{
			Routes:       func(fiber.Router) {},
			Authenticate: func(context.Context, string) (addon.Identity, error) { return addon.Identity{}, nil },
			LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
		}
	}
	without := func(drop func(a *addon.Authn)) *addon.Authn {
		a := whole()
		drop(a)
		return a
	}
	for name, tc := range map[string]struct {
		authn  *addon.Authn
		before []builtAddOn
		want   string
	}{
		"none":            {nil, []builtAddOn{{name: "first", parts: addon.Parts{Authn: whole()}}}, ""},
		"one":             {whole(), []builtAddOn{{name: "first"}}, ""},
		"two":             {whole(), []builtAddOn{{name: "other"}, {name: "first", parts: addon.Parts{Authn: whole()}}}, "add-on second: first already signs people in"},
		"no routes":       {without(func(a *addon.Authn) { a.Routes = nil }), nil, "Authn needs"},
		"no authenticate": {without(func(a *addon.Authn) { a.Authenticate = nil }), nil, "Authn needs"},
		"no login page":   {without(func(a *addon.Authn) { a.LoginPage = nil }), nil, "Authn needs"},
	} {
		err := checkAddOnParts("second", addon.Parts{Authn: tc.authn}, tc.before)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

// With no add-on that signs people in, a session is the server's alone to
// check.
func TestNewAuthenticatorWithoutAnAddOn(t *testing.T) {
	own := auth.NewAuthenticator(newTestTokenService(t))
	if a := newAuthenticator(own, addOnAuthn([]builtAddOn{{name: "teams"}})); a != own {
		t.Errorf("the authenticator is %T, want the server's own", a)
	}
}
