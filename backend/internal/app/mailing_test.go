// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

// The whole app: an admin writes on the admin pages, sends it to themselves,
// then to everyone, and the server sends it on its own.
func TestAServiceEmailGoesToEveryAccount(t *testing.T) {
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in-4f9c2a7b1d8e")
	withAddOns(t)
	mails := smtptest.New(t)
	a := newTestApp(t, keepingAccounts(t), func(cfg *Config) {
		cfg.SMTP = smtp.Config{Enabled: true, Host: "127.0.0.1", Port: mails.Port(), Username: "u", Password: "p", From: "noreply@example.com"}
	})
	db := a.db.Conn(context.Background())
	var want []string
	for i := range int64(3) {
		email := fmt.Sprintf("person%d@example.com", i)
		if err := testAccounts().Create(db, addon.Account{ID: 500 + i, Email: email, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		want = append(want, email)
	}

	login := asRequest(a, http.MethodPost, "/auth/admin/login", `{"rootToken":"let-root-in-4f9c2a7b1d8e"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("admin sign-in: %d %s", login.Code, login.Body)
	}
	var cookies []string
	for _, c := range login.Result().Cookies() {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	call := func(method, path, body string, out any) {
		t.Helper()
		rec := asRequest(a, method, "/admin/v1/email/mailings"+path, body, func(r *http.Request) { r.Header.Set("Cookie", strings.Join(cookies, "; ")) })
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	call(http.MethodPut, "/rate", `{"perMinute":600}`, nil)
	var tested struct {
		ID         string
		SentTo     string
		Recipients int
	}
	call(http.MethodPost, "/test", `{"kind":"security","subject":"A fix","body":"Sign in again.","to":"me@example.com"}`, &tested)
	if tested.SentTo != "me@example.com" || tested.Recipients != 3 {
		t.Fatalf("%+v", tested)
	}
	mails.Forget()
	call(http.MethodPost, "/"+tested.ID+"/send", "", nil)

	var page struct {
		Mailings []struct{ Sent, Open, Failed, Unsure int }
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		call(http.MethodGet, "", "", &page)
		if len(page.Mailings) == 1 && page.Mailings[0].Sent == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after a minute: %+v", page)
		}
	}
	if got := mails.Recipients(); !slices.Equal(got, want) {
		t.Errorf("sent to %v, want %v", got, want)
	}
}
