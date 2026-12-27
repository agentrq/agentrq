// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/controller/maildelivery"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type fakeMail struct {
	maildelivery.Controller
	err   error
	fine  bool
	asked []entity.SendTestEmailRequest
}

func (f *fakeMail) Status(_ context.Context, adminID int64) (entity.MailStatus, error) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if adminID != entity.SuperAdminID {
		return entity.MailStatus{}, errors.New("not the superadmin")
	}
	if f.fine {
		return entity.MailStatus{SetUp: true, TestAddress: "ada@example.com"}, nil
	}
	return entity.MailStatus{SetUp: true, FailingSince: at, LastFailedAt: at, Reason: "554 no"}, f.err
}

func (f *fakeMail) SendTest(_ context.Context, rq entity.SendTestEmailRequest) (string, error) {
	f.asked = append(f.asked, rq)
	return rq.To, f.err
}

func TestAdminMailRoutes(t *testing.T) {
	mail := &fakeMail{}
	app := fiber.New()
	(&handler{rootToken: "s3cret", hooks: &fakeHooks{}, mail: mail}).registerAdminRoutes(app)
	resp, _ := adminLogin(t, app, "s3cret", nil)
	cookie := adminCookie(resp)
	call := func(method, path, body string) (int, string) {
		resp, out := adminRequest(t, app, method, path, body, map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
		return resp.StatusCode, out
	}

	if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/email", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("with no session: %d", resp.StatusCode)
	}
	want := `{"setUp":true,"failingSince":"2026-01-02T03:04:05Z","lastFailedAt":"2026-01-02T03:04:05Z","reason":"554 no"}`
	if code, body := call(http.MethodGet, "/admin/v1/email", ""); code != http.StatusOK || body != want {
		t.Errorf("status: %d %s", code, body)
	}
	if code, body := call(http.MethodPost, "/admin/v1/email/test", `{"to":"me@example.org"}`); code != http.StatusOK || body != `{"sentTo":"me@example.org"}` {
		t.Errorf("test: %d %s", code, body)
	}
	if code, _ := call(http.MethodPost, "/admin/v1/email/test", ""); code != http.StatusOK {
		t.Errorf("test with no body: %d", code)
	}
	if code, _ := call(http.MethodPost, "/admin/v1/email/test", "{"); code != http.StatusBadRequest {
		t.Errorf("test with a broken body: %d", code)
	}
	if got := mail.asked; len(got) != 2 || got[0] != (entity.SendTestEmailRequest{AdminID: entity.SuperAdminID, To: "me@example.org"}) {
		t.Errorf("asked %+v", got)
	}

	// Another site's page on the same domain has the cookie, and may not send.
	asked := len(mail.asked)
	foreign, _ := adminRequest(t, app, http.MethodPost, "/admin/v1/email/test", `{"to":"them@example.org"}`,
		map[string]string{"Cookie": cookie.Name + "=" + cookie.Value, "Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com", "Content-Type": "text/plain"})
	if foreign.StatusCode != http.StatusForbidden || len(mail.asked) != asked {
		t.Errorf("from another site: %d, asked %+v", foreign.StatusCode, mail.asked[asked:])
	}

	mail.fine = true
	if code, body := call(http.MethodGet, "/admin/v1/email", ""); code != http.StatusOK || body != `{"setUp":true,"testAddress":"ada@example.com"}` {
		t.Errorf("status with no failure: %d %s", code, body)
	}
	mail.fine = false
	mail.err = &entity.TestEmailError{Message: "554 no"}
	if code, body := call(http.MethodPost, "/admin/v1/email/test", `{}`); code != http.StatusUnprocessableEntity || body != `{"error":{"message":"554 no","code":422}}` {
		t.Errorf("refused test: %d %s", code, body)
	}
	mail.err = errors.New("database is down")
	if code, _ := call(http.MethodGet, "/admin/v1/email", ""); code != http.StatusInternalServerError {
		t.Errorf("status with no database: %d", code)
	}
}
