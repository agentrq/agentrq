// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

func TestSignInAddOn(t *testing.T) {
	a := SignInAddOn()
	if !a.SignsIn || string(a.Defaults) != "enabled: false\n" {
		t.Fatalf("%+v", a)
	}
	asked := ""
	parts, err := a.Build(addon.Host{SignIn: addon.SignIn{Authenticate: func(_ context.Context, token string) (addon.Identity, error) {
		asked = token
		return addon.Identity{UserID: 7}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	who, err := parts.Authn.Authenticate(context.Background(), "a-token")
	if err != nil || who.UserID != 7 || asked != "a-token" {
		t.Errorf("%+v, %v, asked about %q", who, err, asked)
	}
	parts.Authn.Routes(nil) // it has none
	if page := parts.Authn.LoginPage(context.Background()); page.Google || page.GitHub || page.Providers != nil {
		t.Errorf("the login page offers %+v", page)
	}
}
