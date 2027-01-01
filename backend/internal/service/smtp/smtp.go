// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// sendTimeout bounds one send, from dialling to the server's goodbye.
const sendTimeout = time.Minute

type (
	Service interface {
		Send(ctx context.Context, req SendRequest) error
	}

	Config struct {
		Enabled  bool   `yaml:"enabled"`
		Host     string `yaml:"host"`
		Port     int    `yaml:"port"`
		Username string `yaml:"username"`
		Password string `yaml:"password"`
		From     string `yaml:"from"`
	}

	SendRequest struct {
		To      []string
		Subject string
		Body    string
		// HTML, when set, goes beside Body as the same message in HTML.
		HTML string
		// Images go inside the message, for HTML to show.
		Images []Image
		// Unsubscribe, when set, is the address that takes the recipient off
		// what this was sent to them by, with one POST and no sign-in.
		Unsubscribe string
		// DeliverTo, when set, is the one address it goes to in To's place,
		// which its header still names.
		DeliverTo string
		// ReplyTo, when set, is the address an answer goes to.
		ReplyTo string
	}

	// Image is shown by an HTML message at cid:ID.
	Image struct {
		ID, Name, Kind string
		Data           []byte
	}

	service struct {
		cfg Config
	}
)

func New(cfg Config) Service {
	return &service{cfg: cfg}
}

func (s *service) Send(ctx context.Context, req SendRequest) error {
	if !s.cfg.Enabled {
		return &stageError{err: fmt.Errorf("smtp service is disabled")}
	}
	if s.cfg.Host == "" {
		return &stageError{err: fmt.Errorf("smtp host is not configured")}
	}

	to := strings.Join(req.To, ", ")
	// The subject is often someone's text, a team or task name: encoded, a
	// line break in it cannot end the header and start headers or a body of
	// its own, and a non-ASCII one reaches the reader as written.
	head := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n", s.cfg.From, to, subjectHeader(req.Subject))
	if req.Unsubscribe != "" {
		if strings.ContainsAny(req.Unsubscribe, "\r\n<>") {
			return &stageError{err: fmt.Errorf("unsubscribe address has characters a header cannot hold")}
		}
		// Both, or a mail program offers no button of its own (RFC 8058).
		head += fmt.Sprintf("List-Unsubscribe: <%s>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n", req.Unsubscribe)
	}
	if req.ReplyTo != "" {
		// Written anew from what was read, it cannot end the header.
		replyTo, err := mail.ParseAddress(req.ReplyTo)
		if err != nil {
			return &stageError{err: fmt.Errorf("the reply address is not an email address")}
		}
		head += fmt.Sprintf("Reply-To: %s\r\n", replyTo)
	}
	msg := []byte(head + "Content-Type: text/plain; charset=UTF-8\r\n\r\n" + req.Body)
	if req.HTML != "" {
		msg = alternative(head, req)
	}

	auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)

	fromAddr := s.cfg.From
	if parsed, err := mail.ParseAddress(fromAddr); err == nil {
		fromAddr = parsed.Address
	}

	var toAddrs []string
	for _, t := range req.To {
		if parsed, err := mail.ParseAddress(t); err == nil {
			toAddrs = append(toAddrs, parsed.Address)
		} else {
			toAddrs = append(toAddrs, t)
		}
	}

	if req.DeliverTo != "" {
		parsed, err := mail.ParseAddress(req.DeliverTo)
		if err != nil {
			return &stageError{err: fmt.Errorf("the address to deliver to is not an email address")}
		}
		toAddrs = []string{parsed.Address}
	}

	return s.deliver(ctx, addr, s.cfg.Port == 465, auth, fromAddr, toAddrs, msg)
}

// subjectHeader is subject as a header says it, folded between its encoded
// words: a line may have 998 characters.
func subjectHeader(subject string) string {
	return strings.ReplaceAll(mime.QEncoding.Encode("utf-8", subject), "?= =?", "?=\r\n =?")
}

// alternative is a message of head with req's text and, for a reader that shows
// it, its HTML in its place. Encoded, no line is longer than a mail server
// takes. The images are the HTML's own part (RFC 2387): beside the text they
// would be attachments.
func alternative(head string, req SendRequest) []byte {
	var out bytes.Buffer
	parts := multipart.NewWriter(&out)
	fmt.Fprintf(&out, "%sDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%s\r\n\r\n",
		head, time.Now().Format(time.RFC1123Z), parts.Boundary())
	// None of these fail: they write to memory.
	quoted(parts, "text/plain", req.Body)
	if len(req.Images) == 0 {
		quoted(parts, "text/html", req.HTML)
	} else {
		var related bytes.Buffer
		inner := multipart.NewWriter(&related)
		quoted(inner, "text/html", req.HTML)
		for _, image := range req.Images {
			w, _ := inner.CreatePart(textproto.MIMEHeader{
				"Content-Type":              {mime.FormatMediaType(image.Kind, map[string]string{"name": image.Name})},
				"Content-Transfer-Encoding": {"base64"},
				"Content-ID":                {"<" + image.ID + ">"},
				"Content-Disposition":       {mime.FormatMediaType("inline", map[string]string{"filename": image.Name})},
			})
			for data := base64.StdEncoding.EncodeToString(image.Data); data != ""; {
				n := min(len(data), 76)
				_, _ = io.WriteString(w, data[:n]+"\r\n")
				data = data[n:]
			}
		}
		_ = inner.Close()
		w, _ := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type": {`multipart/related; type="text/html"; boundary=` + inner.Boundary()},
		})
		_, _ = w.Write(related.Bytes())
	}
	_ = parts.Close()
	return out.Bytes()
}

// quoted adds body to parts as text of kind.
func quoted(parts *multipart.Writer, kind, body string) {
	w, _ := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {kind + "; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	out := quotedprintable.NewWriter(w)
	_, _ = io.WriteString(out, body)
	_ = out.Close()
}

// deliver hands msg to the server at addr, over TLS from the start where
// implicit, as on port 465, else with STARTTLS where it is offered. It returns nil once the
// server has taken the message, whatever happens after: a caller may send
// again on an error, and must not send one twice.
func (s *service) deliver(ctx context.Context, addr string, implicit bool, auth smtp.Auth, from string, to []string, msg []byte) (err error) {
	stage := stageServer
	defer func() {
		if err != nil {
			err = &stageError{stage: stage, err: err}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Or a server that stops answering holds the sender for good.
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline) // fails only on a closed connection

	tlsConfig := &tls.Config{ServerName: s.cfg.Host}
	if implicit {
		conn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	// Or Extension below swallows a refused greeting, and a refusal for a
	// while reads as a server without AUTH, which is not tried again.
	if err := client.Hello("localhost"); err != nil {
		return err
	}

	if !implicit {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
		if ok, _ := client.Extension("AUTH"); !ok {
			return errNoAuth
		}
	}
	if err := client.Auth(auth); err != nil {
		return err
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	stage = stageMessage
	for _, t := range to {
		if err := client.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	stage = stageSent
	if err := w.Close(); err != nil {
		return err
	}
	// The message is the server's now: a failed goodbye is not a failed send.
	_ = client.Quit()
	return nil
}
