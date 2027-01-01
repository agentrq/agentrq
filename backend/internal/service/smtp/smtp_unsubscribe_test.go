// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

func TestAnUnsubscribeAddressIsSaidInBothHeaders(t *testing.T) {
	catcher := smtptest.New(t)
	s := smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: catcher.Port(), Username: "u", Password: "p", From: "a@example.com"})
	rq := smtp.SendRequest{To: []string{"b@example.com"}, Subject: "s", Body: "b", HTML: "<p>b</p>", Unsubscribe: "https://example.com/u?token=1.x"}
	if err := s.Send(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(catcher.Messages()[0].Data, "\n\n")
	for _, want := range []string{"List-Unsubscribe: <https://example.com/u?token=1.x>", "List-Unsubscribe-Post: List-Unsubscribe=One-Click"} {
		if !strings.Contains(head, want+"\n") {
			t.Errorf("no %q in\n%s", want, head)
		}
	}

	// It cannot end the header and start another.
	rq.Unsubscribe = "https://example.com/u\r\nBcc: c@example.com"
	if err := s.Send(context.Background(), rq); err == nil || len(catcher.Messages()) != 1 {
		t.Fatal(err, len(catcher.Messages()))
	}
}

func TestAnAnswerGoesToTheReplyAddress(t *testing.T) {
	catcher := smtptest.New(t)
	s := smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: catcher.Port(), Username: "u", Password: "p", From: "a@example.com"})
	rq := smtp.SendRequest{To: []string{"b@example.com"}, Subject: "s", Body: "b", ReplyTo: "Help Desk <help@example.com>"}
	if err := s.Send(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(catcher.Messages()[0].Data, "\n\n")
	if want := "Reply-To: \"Help Desk\" <help@example.com>"; !strings.Contains(head+"\n", want+"\n") {
		t.Errorf("no %q in\n%s", want, head)
	}

	// It cannot end the header and start another, and nothing is sent.
	for _, bad := range []string{"help@example.com\r\nBcc: c@example.com", "help", "a@example.com, b@example.com"} {
		rq.ReplyTo = bad
		if err := s.Send(context.Background(), rq); err == nil || strings.Contains(err.Error(), "example.com") || len(catcher.Messages()) != 1 {
			t.Errorf("%q: %v, %d sent", bad, err, len(catcher.Messages()))
		}
	}
}

func TestACopyGoesToOneAddressAndNamesAnother(t *testing.T) {
	catcher := smtptest.New(t)
	s := smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: catcher.Port(), Username: "u", Password: "p", From: "a@example.com"})
	rq := smtp.SendRequest{To: []string{"b@example.com"}, DeliverTo: "Copies <copies@example.com>", Subject: "s", Body: "b", HTML: "<p>b</p>"}
	if err := s.Send(context.Background(), rq); err != nil {
		t.Fatal(err)
	}
	got := catcher.Messages()
	if len(got) != 1 || !strings.Contains(got[0].To, "copies@example.com") || strings.Contains(got[0].To, "b@example.com") {
		t.Fatalf("sent %+v", got)
	}
	if !strings.Contains(got[0].Data, "\nTo: b@example.com\n") || strings.Contains(got[0].Data, "copies") || strings.Contains(got[0].Data, "List-Unsubscribe") {
		t.Errorf("the copy is\n%s", got[0].Data)
	}

	// More than one address, or none, and nothing is sent.
	for _, bad := range []string{"copies@example.com\r\nRCPT TO:<c@example.com>", "copies", "c@example.com, d@example.com"} {
		rq.DeliverTo = bad
		if err := s.Send(context.Background(), rq); err == nil || strings.Contains(err.Error(), "example.com") || len(catcher.Messages()) != 1 {
			t.Errorf("%q: %v, %d sent", bad, err, len(catcher.Messages()))
		}
	}
}
