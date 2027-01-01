// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

// The whole app: an add-on that closes new accounts gives the welcome email a
// sentence, and a person signing up is sent it.
func TestTheWelcomeSaysWhatAClosingAddOnGives(t *testing.T) {
	var host addon.Host
	withAddOns(t, addon.AddOn{Name: "closer", Block: "closer", SignsIn: true, Build: func(h addon.Host) (addon.Parts, error) {
		host = h
		return addon.Parts{
			Authn: &addon.Authn{
				Routes:       func(fiber.Router) {},
				Authenticate: h.SignIn.Authenticate,
				LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
			},
			ClosedAccounts: &addon.ClosedAccounts{
				List:    func(context.Context) ([]int64, error) { return nil, nil },
				Pages:   []string{"/billing"},
				Message: "closed",
				Welcome: "Your account opens once you finish setting it up.",
			},
		}, nil
	}})
	mails := smtptest.New(t)
	newTestApp(t, keepingAccounts(t), overlaid(t, map[string]string{"closer": "enabled: true\n"}), func(cfg *Config) {
		cfg.SMTP = smtp.Config{Enabled: true, Host: "127.0.0.1", Port: mails.Port(), Username: "u", Password: "p", From: "noreply@example.com"}
	})

	if _, err := host.SignIn.Account(context.Background(), addon.Person{Email: "new@example.com", Name: "Ada"}); err != nil {
		t.Fatal(err)
	}

	for deadline := time.Now().Add(30 * time.Second); len(mails.Messages()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no welcome email after 30 seconds")
		}
	}
	got := strings.ReplaceAll(mails.Messages()[0].Data, "=\r\n", "")
	if !strings.Contains(got, "Welcome to AgentRQ! Your account opens once you finish setting it up.") || strings.Contains(got, "Your account is ready") {
		t.Errorf("sent %s", got)
	}
}
