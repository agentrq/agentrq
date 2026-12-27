// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// onAccount signs a person in who works on another account than their own.
type onAccount struct{ auth.Authenticator }

func (onAccount) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{PersonID: "person", Account: "account"}, nil
}

// The sign-in in front of the routes names both as the session has them.
func TestTheSignInNamesThePersonAndTheAccount(t *testing.T) {
	h := &handler{authn: onAccount{}, tokenSvc: auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})}
	token, err := h.tokenSvc.CreateToken("person", "p@example.com", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Use(h.authMiddleware())
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString(signedin.PersonID(c) + " on " + signedin.AccountID(c))
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(res.Body); string(body) != "person on account" {
		t.Errorf("signed in as %q", body)
	}
}
