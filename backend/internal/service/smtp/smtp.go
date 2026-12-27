// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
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
		return fmt.Errorf("smtp service is disabled")
	}
	if s.cfg.Host == "" {
		return fmt.Errorf("smtp host is not configured")
	}

	to := strings.Join(req.To, ", ")
	// The subject is often someone's text, a team or task name: encoded, a
	// line break in it cannot end the header and start headers or a body of
	// its own, and a non-ASCII one reaches the reader as written.
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		s.cfg.From, to, mime.QEncoding.Encode("utf-8", req.Subject), req.Body)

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

	return s.deliver(ctx, addr, s.cfg.Port == 465, auth, fromAddr, toAddrs, []byte(msg))
}

// deliver hands msg to the server at addr, over TLS from the start where
// implicit, as on port 465, else with STARTTLS where it is offered. It returns nil once the
// server has taken the message, whatever happens after: a caller may send
// again on an error, and must not send one twice.
func (s *service) deliver(ctx context.Context, addr string, implicit bool, auth smtp.Auth, from string, to []string, msg []byte) error {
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
			return errors.New("smtp: server doesn't support AUTH")
		}
	}
	if err := client.Auth(auth); err != nil {
		return err
	}
	if err := client.Mail(from); err != nil {
		return err
	}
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
	if err := w.Close(); err != nil {
		return err
	}
	// The message is the server's now: a failed goodbye is not a failed send.
	_ = client.Quit()
	return nil
}
