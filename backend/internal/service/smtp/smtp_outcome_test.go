// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestSend_TextAndHTML(t *testing.T) {
	srv := newFakeServer(t, listenPlain(t))
	srv.start()
	text := "Grüße,\nread https://example.com/terms?a=1&b=2\n.\n" + strings.Repeat("long ", 300)
	err := New(Config{Enabled: true, Host: "127.0.0.1", Port: srv.port(), Username: "u", Password: "p", From: "AgentRQ <noreply@example.com>"}).
		Send(context.Background(), SendRequest{To: []string{"a@example.com"}, Subject: "Ünicode\r\nBcc: x@example.com", Body: text, HTML: "<p>Grüße</p>"})
	if err != nil {
		t.Fatal(err)
	}
	srv.wait()
	msg, err := mail.ReadMessage(strings.NewReader(srv.data))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" || msg.Header.Get("MIME-Version") != "1.0" || msg.Header.Get("Date") == "" || msg.Header.Get("To") != "a@example.com" {
		t.Errorf("headers: %v", msg.Header)
	}
	kind, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("content type %q, %v", kind, err)
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	for _, want := range []struct{ kind, body string }{{"text/plain; charset=UTF-8", text}, {"text/html; charset=UTF-8", "<p>Grüße</p>"}} {
		part, err := parts.NextPart() // decodes quoted-printable
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(part)
		// The fake server reads lines as "\n", as a mail server stores them.
		if err != nil || part.Header.Get("Content-Type") != want.kind || strings.ReplaceAll(string(got), "\r\n", "\n") != want.body {
			t.Errorf("part %q: %q, %v", part.Header.Get("Content-Type"), got, err)
		}
	}
	for _, line := range strings.Split(srv.data, "\n") {
		if len(line) > 998 {
			t.Errorf("a line of %d characters, more than a mail server takes", len(line))
		}
	}
}

func refuse(verb, reply string) func(s *fakeServer) {
	return func(s *fakeServer) { s.failOn, s.failCode = verb, reply }
}

func TestOutcomeOf(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(s *fakeServer)
		want  Outcome
	}{
		"no greeting":          {func(s *fakeServer) { s.greeting = "554 go away" }, NoServer},
		"sign-in refused":      {func(s *fakeServer) { s.failOn, s.failCode = "AUTH", "535" }, NoServer},
		"sender refused":       {func(s *fakeServer) { s.failOn, s.failCode = "MAIL", "550" }, NoServer},
		"too many for now":     {func(s *fakeServer) { s.failOn, s.failCode = "MAIL", "451" }, NoServer},
		"recipient refused":    {func(s *fakeServer) { s.failOn, s.failCode = "RCPT", "550" }, Refused},
		"recipient for later":  {func(s *fakeServer) { s.failOn, s.failCode = "RCPT", "450" }, Later},
		"data refused":         {func(s *fakeServer) { s.failOn, s.failCode = "DATA", "554" }, Refused},
		"message refused":      {func(s *fakeServer) { s.failOn, s.failCode = ".", "554" }, Refused},
		"message for later":    {func(s *fakeServer) { s.failOn, s.failCode = ".", "452" }, Later},
		"gone before the body": {func(s *fakeServer) { s.hangUp = "DATA" }, Dropped},
		// What a mail server says of the sender, not of who it is for.
		"relaying refused":   {refuse("RCPT", "554 5.7.1 <a@example.com>: Relay access denied,"), Held},
		"unable to relay":    {refuse("RCPT", "550 5.7.1 Unable to relay,"), Held},
		"a quota by code":    {refuse(".", "454 Throttling failure: Daily message quota exceeded."), Held},
		"a quota by status":  {refuse(".", "550 5.4.5 Daily user sending limit exceeded."), Held},
		"a quota in words":   {refuse(".", "554 5.2.0 STOREDRV.Submission.Exception:SubmissionQuotaExceededException"), Held},
		"a rate limit":       {refuse("RCPT", "450 Rate limit exceeded, slow down:"), Held},
		"closing for now":    {refuse("RCPT", "421 try again later:"), Held},
		"the system is full": {refuse(".", "452 4.3.1 Insufficient system storage:"), Held},
		"a policy for now":   {refuse("RCPT", "450 4.7.1 Try again in a while:"), Held},
		// And what it says of the recipient, "relay" in it or not.
		"a relayed address":       {refuse("RCPT", "550 <x9@privaterelay.appleid.com>: no such user,"), Refused},
		"a relay recipient table": {refuse("RCPT", "550 5.1.1 <a@example.com>: Recipient address rejected: User unknown in relay recipient table,"), Refused},
		"an address with words":   {refuse("RCPT", "550 no user throttle.sending-limit@example.com here,"), Refused},
		"exchange's rejection":    {refuse("RCPT", "550 5.4.1 Recipient address rejected: Access denied."), Refused},
		"a policy for good":       {refuse("RCPT", "550 5.7.1 Message rejected by the recipient's policy,"), Refused},
		"a system for good":       {refuse(".", "554 5.3.0 Error:"), Refused},
		"a full mailbox":          {refuse("RCPT", "552 5.2.2 Mailbox over quota:"), Refused},
		"an unknown address":      {refuse("RCPT", "550 5.1.1 No such user:"), Refused},
		"a busy mailbox":          {refuse("RCPT", "450 4.2.1 Mailbox busy:"), Later},
		"no status, no words":     {refuse("RCPT", "550 no thanks:"), Refused},
	} {
		srv := newFakeServer(t, listenPlain(t))
		tc.setup(srv)
		srv.start()
		// A body larger than the buffer, so writing it meets the reset.
		body := "b"
		if srv.hangUp != "" {
			body = strings.Repeat("b\n", 1<<20)
		}
		err := New(Config{Enabled: true, Host: "127.0.0.1", Port: srv.port(), Username: "u", Password: "p", From: "noreply@example.com"}).
			Send(context.Background(), SendRequest{To: []string{"a@example.com"}, Subject: "s", Body: body})
		if err == nil {
			t.Fatalf("%s: sent", name)
		}
		if got := OutcomeOf(fmt.Errorf("wrapped: %w", err)); got != tc.want {
			t.Errorf("%s: outcome %v (%v), want %v", name, got, err, tc.want)
		}
		srv.wait()
	}
	// The body went, and no answer came back: it may have arrived.
	if got := OutcomeOf(&stageError{stage: stageSent, err: io.ErrUnexpectedEOF}); got != Unclear {
		t.Errorf("no answer to the message: %v", got)
	}
	if got := OutcomeOf(errors.New("anything else")); got != Unclear {
		t.Errorf("an unknown failure: %v", got)
	}
	for _, off := range []Config{{}, {Enabled: true}, {Enabled: true, Host: "127.0.0.1", Port: 1}} {
		if got := OutcomeOf(New(off).Send(context.Background(), SendRequest{To: []string{"a@example.com"}})); got != NoServer {
			t.Errorf("%+v: %v", off, got)
		}
	}
}

// A header line may have 998 characters: a long subject that needs encoding is
// folded between its words.
func TestSend_ALongSubjectIsFolded(t *testing.T) {
	subject := strings.Repeat("利用規約の変更 ", 25)
	for _, html := range []string{"", "<p>b</p>"} {
		srv := newFakeServer(t, listenPlain(t))
		srv.start()
		err := New(Config{Enabled: true, Host: "127.0.0.1", Port: srv.port(), Username: "u", Password: "p", From: "noreply@example.com"}).
			Send(context.Background(), SendRequest{To: []string{"a@example.com"}, Subject: subject, Body: "b", HTML: html})
		if err != nil {
			t.Fatal(err)
		}
		srv.wait()
		head, _, _ := strings.Cut(srv.data, "\n\n")
		for _, line := range strings.Split(head, "\n") {
			if len(line) > 998 || strings.HasPrefix(line, "Subject:") && len(line) > 90 {
				t.Errorf("a header line of %d characters", len(line))
			}
		}
		msg, err := mail.ReadMessage(strings.NewReader(srv.data))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); err != nil || got != subject {
			t.Errorf("subject %q, %v", got, err)
		}
	}
}
