// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

// open is the parts of a body of kind, a multipart one.
func open(t *testing.T, contentType, kind string, body io.Reader) *multipart.Reader {
	t.Helper()
	got, params, err := mime.ParseMediaType(contentType)
	if err != nil || got != kind {
		t.Fatalf("%q is no %s: %v", contentType, kind, err)
	}
	return multipart.NewReader(body, params["boundary"])
}

func next(t *testing.T, parts *multipart.Reader) (*multipart.Part, []byte) {
	t.Helper()
	part, err := parts.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	return part, data
}

// The text comes first, then the HTML with its image beside it: elsewhere the
// image would show as an attachment.
func TestAnImageGoesInsideTheHTMLsPart(t *testing.T) {
	catcher := smtptest.New(t)
	s := smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: catcher.Port(), Username: "u", Password: "p", From: "a@example.com"})
	image := bytes.Repeat([]byte{0, 0xff, 7, '\n', '.'}, 60)
	const html = `<p>Grüße</p><img src="cid:icon@x">`
	if err := s.Send(context.Background(), smtp.SendRequest{
		To: []string{"b@example.com"}, Subject: "s", Body: "Grüße", HTML: html, Unsubscribe: "https://example.com/u",
		Images: []smtp.Image{{ID: "icon@x", Name: "icon.png", Kind: "image/png", Data: image}},
	}); err != nil {
		t.Fatal(err)
	}
	data := catcher.Messages()[0].Data
	head, _, _ := strings.Cut(data, "\n\n")
	var names []string
	for _, line := range strings.Split(head, "\n") {
		name, _, _ := strings.Cut(line, ":")
		names = append(names, name)
	}
	if want := []string{"From", "To", "Subject", "List-Unsubscribe", "List-Unsubscribe-Post", "Date", "MIME-Version", "Content-Type"}; !slices.Equal(names, want) {
		t.Errorf("headers %q, want %q", names, want)
	}
	msg, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	parts := open(t, msg.Header.Get("Content-Type"), "multipart/alternative", msg.Body)
	if part, got := next(t, parts); part.Header.Get("Content-Type") != "text/plain; charset=UTF-8" || string(got) != "Grüße" {
		t.Errorf("first %q: %q", part.Header.Get("Content-Type"), got)
	}
	part, inside := next(t, parts)
	related := open(t, part.Header.Get("Content-Type"), "multipart/related", bytes.NewReader(inside))
	if part, got := next(t, related); part.Header.Get("Content-Type") != "text/html; charset=UTF-8" || string(got) != html {
		t.Errorf("inside, first %q: %q", part.Header.Get("Content-Type"), got)
	}
	part, encoded := next(t, related)
	for name, want := range map[string]string{
		"Content-Type": "image/png; name=icon.png", "Content-Disposition": "inline; filename=icon.png", "Content-ID": "<icon@x>", "Content-Transfer-Encoding": "base64",
	} {
		if got := part.Header.Get(name); got != want {
			t.Errorf("%s %q, want %q", name, got, want)
		}
	}
	if got, err := base64.StdEncoding.DecodeString(string(encoded)); err != nil || !bytes.Equal(got, image) {
		t.Errorf("the image came as %d bytes, %v", len(got), err)
	}
	for _, line := range strings.Split(string(encoded), "\n") {
		if len(line) > 76 {
			t.Errorf("a line of %d characters", len(line))
		}
	}
	for _, r := range []*multipart.Reader{related, parts} {
		if _, err := r.NextPart(); err != io.EOF {
			t.Errorf("more parts: %v", err)
		}
	}
}
