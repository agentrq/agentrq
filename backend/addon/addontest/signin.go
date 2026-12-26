// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
)

// SignInAddOn is an add-on that signs people in and has no route of its own:
// with it on, the session a test makes for a person holds, as it does where a
// server has a sign-in add-on. Without one only root's session does.
func SignInAddOn() addon.AddOn {
	return addon.AddOn{
		Name: "addontestsignin", Block: "addontestsignin", SignsIn: true, Defaults: []byte("enabled: false\n"),
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{Authn: &addon.Authn{
				Routes:       func(fiber.Router) {},
				Authenticate: h.SignIn.Authenticate,
				LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
			}}, nil
		},
	}
}
