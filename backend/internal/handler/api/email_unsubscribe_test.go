// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// unsubscriber takes the token "good".
type unsubscriber struct {
	mailing.Controller
	err          error
	unsubscribed []string
}

func (u *unsubscriber) Unsubscribable(token string) bool { return token == "good" }

func (u *unsubscriber) Unsubscribe(_ context.Context, token string) error {
	if token != "good" {
		return entity.ErrNotFound
	}
	u.unsubscribed = append(u.unsubscribed, token)
	return u.err
}

func unsubscribe(t *testing.T, u *unsubscriber, method, token, body string) (*http.Response, string) {
	t.Helper()
	app := fiber.New()
	h := &handler{router: app.Group("/api/v1"), mailing: u}
	h.registerPublicMailRoutes()
	req := httptest.NewRequest(method, mailing.UnsubscribePath+"?token="+token, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	return res, string(page)
}

// Mail scanners open every link: opening it only asks.
func TestOpeningAnUnsubscribeLinkOnlyAsks(t *testing.T) {
	u := &unsubscriber{}
	res, page := unsubscribe(t, u, http.MethodGet, "good", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(page, `<form method="post">`) || len(u.unsubscribed) != 0 {
		t.Fatal(res.StatusCode, page, u.unsubscribed)
	}
	for header, want := range map[string]string{
		"Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store",
		"Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY",
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s = %q", header, got)
		}
	}
}

// What a mail program posts for its own button (RFC 8058), and the page's form.
func TestPostingAnUnsubscribeLinkUnsubscribes(t *testing.T) {
	for _, body := range []string{"List-Unsubscribe=One-Click", ""} {
		u := &unsubscriber{}
		res, page := unsubscribe(t, u, http.MethodPost, "good", body)
		if res.StatusCode != http.StatusOK || !strings.Contains(page, "no more news") || len(u.unsubscribed) != 1 {
			t.Fatal(res.StatusCode, page, u.unsubscribed)
		}
	}
}

func TestABadUnsubscribeLinkAndAFailingSave(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		res, page := unsubscribe(t, &unsubscriber{}, method, "forged", "")
		if res.StatusCode != http.StatusNotFound || !strings.Contains(page, "does not work") || strings.Contains(page, "<form") {
			t.Fatal(method, res.StatusCode, page)
		}
	}
	// A save that failed must not read as done.
	res, page := unsubscribe(t, &unsubscriber{err: errors.New("database unavailable")}, http.MethodPost, "good", "")
	if res.StatusCode != http.StatusInternalServerError || strings.Contains(page, "no more news") || !strings.Contains(page, `<form method="post">`) {
		t.Fatal(res.StatusCode, page)
	}
}

// Through the server's own routes: registered before the sign-in, or nobody
// who is signed out could leave.
func TestAnUnsubscribeLinkNeedsNoSignIn(t *testing.T) {
	app := fiber.New()
	if _, err := New(Params{Router: app.Group(_routeBasePath), Mailing: &unsubscriber{}}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		res, err := app.Test(httptest.NewRequest(method, mailing.UnsubscribePath+"?token=good", nil))
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatal(method, res.StatusCode, err)
		}
	}
}

func TestTheLinkOfATestEmailSaysSo(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		u := &unsubscriber{}
		res, page := unsubscribe(t, u, method, mailing.TestToken, "")
		if res.StatusCode != http.StatusOK || !strings.Contains(page, "test email") || strings.Contains(page, "<form") || len(u.unsubscribed) != 0 {
			t.Fatal(method, res.StatusCode, page)
		}
	}
}
