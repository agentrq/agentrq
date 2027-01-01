// Copyright 2027 Contextual, Inc. https://agentrq.com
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

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	token, err := h.tokenSvc.CreateToken("person", "person", "p@example.com", "P", "")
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
	req.Header.Set(auth.PageAccountHeader, "account")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(res.Body); string(body) != "person on account" {
		t.Errorf("signed in as %q", body)
	}
}

// A session on an account its person may not work on is a 403 of its own, not
// a sign-out; and /auth/user names an account only when it is not one's own.
func TestTheSignInRefusesAnAccount(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})
	// The server's own, with no add-on, lets root alone in, on its own account.
	h := &handler{authn: auth.NewRootAuthenticator(tokens), tokenSvc: tokens}
	token, err := tokens.CreateToken("root", "another", rootaccount.Email, "Root", "")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Use(h.authMiddleware())
	app.Get("/", func(c fiber.Ctx) error { return c.SendString("in") })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusForbidden || res.Header.Get(auth.RefusalHeader) != "account_not_allowed" {
		t.Errorf("answered %d %v", res.StatusCode, res.Header)
	}
}
