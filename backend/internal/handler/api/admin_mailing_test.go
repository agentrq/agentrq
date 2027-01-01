// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type fakeMailing struct {
	mailing.Controller
	err   error
	asked []any
}

var mailingAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func (f *fakeMailing) Overview(context.Context, int64) (entity.MailingOverview, error) {
	return entity.MailingOverview{SetUp: true, TestAddress: "ada@example.com", Recipients: 3, NewsRecipients: 2, NewsLacks: "an address", PerMinute: 10, Mailings: []entity.Mailing{
		{ID: 42, Kind: "terms", Subject: "s", StartedAt: mailingAt, StoppedAt: mailingAt, Recipients: 3, Sent: 1, Open: 1, Sending: 4, Failed: 1},
		{ID: 43, Kind: "change", Subject: "t", StartedAt: mailingAt, Unsure: 2},
	}}, f.err
}

func (f *fakeMailing) Preview(_ context.Context, adminID int64, rq entity.MailingText) (entity.MailingPreview, error) {
	f.asked = append(f.asked, rq)
	if adminID != entity.SuperAdminID {
		return entity.MailingPreview{}, errors.New("not the asking admin")
	}
	if rq.Subject == mailing.Placeholder {
		return entity.MailingPreview{Subject: "Ada", Name: "Ada", WithoutName: &entity.MailingPreview{Subject: "-"}}, f.err
	}
	return entity.MailingPreview{Subject: rq.Subject, Text: rq.Body, HTML: "<p>h</p>"}, f.err
}

func (f *fakeMailing) Test(_ context.Context, rq entity.TestMailingRequest) (entity.TestedMailing, error) {
	f.asked = append(f.asked, rq)
	out := entity.TestedMailing{ID: 42, SentTo: "ada@example.com", Recipients: 3}
	if rq.Mail.Subject == mailing.Placeholder {
		out.WithoutName = new(int64)
	}
	return out, f.err
}

func (f *fakeMailing) Send(_ context.Context, adminID, id int64) (entity.Mailing, error) {
	f.asked = append(f.asked, [2]int64{adminID, id})
	return entity.Mailing{ID: id, Kind: "terms", Subject: "s", StartedAt: mailingAt, Recipients: 3, Open: 3}, f.err
}

func (f *fakeMailing) Stop(_ context.Context, id int64) error {
	f.asked = append(f.asked, id)
	return f.err
}

func (f *fakeMailing) SetRate(_ context.Context, n int) error {
	f.asked = append(f.asked, n)
	return f.err
}

func TestAdminMailingRoutes(t *testing.T) {
	fake := &fakeMailing{}
	app := fiber.New()
	(&handler{rootToken: "s3cret", hooks: &fakeHooks{}, mailing: fake}).registerAdminRoutes(app)
	resp, _ := adminLogin(t, app, "s3cret", nil)
	cookie := adminCookie(resp)
	signedIn := map[string]string{"Cookie": cookie.Name + "=" + cookie.Value}
	call := func(method, path, body string) (int, string) {
		resp, out := adminRequest(t, app, method, "/admin/v1/email/mailings"+path, body, signedIn)
		return resp.StatusCode, out
	}
	id := monoflake.ID(42).String()
	writes := []struct{ method, path, body, want string }{
		{http.MethodPost, "/preview", `{"kind":"terms","subject":"s","body":"b"}`, `{"subject":"s","text":"b","html":"\u003cp\u003eh\u003c/p\u003e"}`},
		{http.MethodPost, "/test", `{"kind":"terms","subject":"s","body":"b","to":"me@example.org"}`, `{"id":"` + id + `","sentTo":"ada@example.com","recipients":3}`},
		{http.MethodPut, "/rate", `{"perMinute":30}`, `{}`},
		{http.MethodPost, "/" + id + "/send", "", `{"id":"` + id + `","kind":"terms","subject":"s","startedAt":"2026-01-02T03:04:05Z","recipients":3,"sent":0,"open":3,"sending":0,"failed":0,"unsure":0}`},
		{http.MethodPost, "/" + id + "/stop", "", `{}`},
	}

	for _, w := range writes {
		if resp, _ := adminRequest(t, app, w.method, "/admin/v1/email/mailings"+w.path, w.body, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s with no session: %d", w.path, resp.StatusCode)
		}
		// Another site's page on the same domain has the cookie.
		foreign, _ := adminRequest(t, app, w.method, "/admin/v1/email/mailings"+w.path, w.body,
			map[string]string{"Cookie": signedIn["Cookie"], "Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com", "Content-Type": "text/plain"})
		if foreign.StatusCode != http.StatusForbidden {
			t.Errorf("%s from another site: %d", w.path, foreign.StatusCode)
		}
	}
	if len(fake.asked) != 0 {
		t.Fatalf("refused requests reached the controller: %+v", fake.asked)
	}
	for _, w := range writes {
		if code, body := call(w.method, w.path, w.body); code != http.StatusOK || body != w.want {
			t.Errorf("%s: %d %s", w.path, code, body)
		}
	}
	text := entity.MailingText{Kind: "terms", Subject: "s", Body: "b"}
	want := []any{text, entity.TestMailingRequest{AdminID: entity.SuperAdminID, To: "me@example.org", Mail: text}, 30, [2]int64{entity.SuperAdminID, 42}, int64(42)}
	if len(fake.asked) != len(want) {
		t.Fatalf("asked %+v", fake.asked)
	}
	for i := range want {
		if fake.asked[i] != want[i] {
			t.Errorf("asked %+v, want %+v", fake.asked[i], want[i])
		}
	}
	// None without a name is said too, and not said of a text with no name in it.
	for path, want := range map[string]string{
		"/preview": `{"subject":"Ada","text":"","html":"","withoutName":{"subject":"-","text":"","html":""},"name":"Ada"}`,
		"/test":    `{"id":"` + id + `","sentTo":"ada@example.com","recipients":3,"withoutName":0}`,
	} {
		if code, body := call(http.MethodPost, path, `{"kind":"terms","subject":"{{name}}","body":"b"}`); code != http.StatusOK || body != want {
			t.Errorf("%s of a text with a name: %d %s", path, code, body)
		}
	}
	for _, path := range []string{"/preview", "/test", "/rate"} {
		method := http.MethodPost
		if path == "/rate" {
			method = http.MethodPut
		}
		if code, _ := call(method, path, "{"); code != http.StatusBadRequest {
			t.Errorf("%s with a broken body: %d", path, code)
		}
	}

	list := `{"setUp":true,"testAddress":"ada@example.com","recipients":3,"newsRecipients":2,"newsLacks":"an address","perMinute":10,"mailings":[` +
		`{"id":"` + id + `","kind":"terms","subject":"s","startedAt":"2026-01-02T03:04:05Z","stoppedAt":"2026-01-02T03:04:05Z","recipients":3,"sent":1,"open":1,"sending":4,"failed":1,"unsure":0},` +
		`{"id":"` + monoflake.ID(43).String() + `","kind":"change","subject":"t","startedAt":"2026-01-02T03:04:05Z","recipients":0,"sent":0,"open":0,"sending":0,"failed":0,"unsure":2}]}`
	if code, body := call(http.MethodGet, "", ""); code != http.StatusOK || body != list {
		t.Errorf("list: %d %s", code, body)
	}

	fake.err = &entity.MailingError{Message: "Send yourself a test of this text first."}
	for _, w := range writes {
		if code, body := call(w.method, w.path, w.body); code != http.StatusUnprocessableEntity ||
			body != `{"error":{"message":"Send yourself a test of this text first.","code":422}}` {
			t.Errorf("%s refused: %d %s", w.path, code, body)
		}
	}
	fake.err = errors.New("database is down")
	if code, _ := call(http.MethodGet, "", ""); code != http.StatusInternalServerError {
		t.Errorf("list with no database: %d", code)
	}
}
