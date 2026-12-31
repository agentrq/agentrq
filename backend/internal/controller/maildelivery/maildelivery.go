// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package maildelivery sends the server's email and keeps how that goes, for
// the admin pages: an email nobody received is otherwise a line in the log.
package maildelivery

import (
	"context"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/repository/mailfailures"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	zlog "github.com/rs/zerolog/log"
)

const (
	// _keepTimeout bounds the write that keeps how a send went.
	_keepTimeout = 10 * time.Second
	_maxReason   = 500
	_testSubject = "[AgentRQ] Test email"
	_testBody    = "This is a test email from your AgentRQ server. It was sent from the admin pages."
)

// addresses is anything that reads as an email address: a mail server's reply
// often repeats the recipient's.
// The part before the @ may hold ' { and }, and the part after it may be an
// address in brackets.
var addresses = regexp.MustCompile(`[^\s<>()\[\],;:"]+@(\[[^\[\]\s]*\]|[^\s<>()\[\]{},;:"']+)`)

// Controller is the server's mail sender. Everything that sends goes through
// its Send, which keeps the outcome and returns an error without addresses.
type Controller interface {
	smtp.Service
	// Status is how sending stands, as the admin adminID is shown it.
	Status(ctx context.Context, adminID int64) (entity.MailStatus, error)
	// SendTest sends a test email to the asking admin's own address, or for
	// one with none to rq.To, and returns where it went.
	SendTest(ctx context.Context, rq entity.SendTestEmailRequest) (string, error)
}

// Params are the controller's dependencies.
type Params struct {
	SMTP smtp.Service
	// SetUp is whether a mail server is set: with none, nothing is kept.
	SetUp    bool
	Failures mailfailures.Repository
	Admins   appadmins.Repository
	// BaseURL is the app's own address: a link to it is an email's button.
	BaseURL string
}

type controller struct {
	smtp     smtp.Service
	baseURL  string
	setUp    bool
	failures mailfailures.Repository
	admins   appadmins.Repository
}

// New returns the controller.
func New(p Params) Controller {
	return &controller{smtp: p.SMTP, baseURL: p.BaseURL, setUp: p.SetUp, failures: p.Failures, admins: p.Admins}
}

// sendError is a send's failure with its addresses blanked. It unwraps to the
// failure itself, which says whether sending again may work.
type sendError struct {
	text  string
	cause error
}

func (e *sendError) Error() string { return e.text }
func (e *sendError) Unwrap() error { return e.cause }

// redact is err as it may be logged and shown.
func redact(err error) error {
	text := []rune(addresses.ReplaceAllString(err.Error(), "<address>"))
	if len(text) > _maxReason {
		text = append(text[:_maxReason], '…')
	}
	// A reply can hold bytes a text column refuses.
	return &sendError{text: strings.ToValidUTF8(string(text), "�"), cause: err}
}

func (c *controller) Send(ctx context.Context, req smtp.SendRequest) error {
	if req.HTML == "" {
		// Its text stays as it is, for a reader that shows no HTML.
		req.HTML = mailhtml.OfText(req.Subject, req.Body, c.baseURL)
	}
	if req.HTML != "" {
		req.Images = []smtp.Image{{ID: mailhtml.IconID, Name: "agentrq.png", Kind: "image/png", Data: mailhtml.Icon}}
	}
	err := c.smtp.Send(ctx, req)
	if err != nil {
		err = redact(err)
	}
	if !c.setUp {
		return err
	}
	// Kept though the request that sent has ended.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), _keepTimeout)
	defer cancel()
	var kept error
	if err == nil {
		kept = c.failures.Clear(ctx)
	} else {
		kept = c.failures.Record(ctx, time.Now().UTC(), err.Error())
	}
	if kept != nil {
		zlog.Error().Err(kept).Msg("[mail] failed to keep how sending went")
	}
	return err
}

func (c *controller) Status(ctx context.Context, adminID int64) (entity.MailStatus, error) {
	address, err := c.ownAddress(ctx, adminID)
	if err != nil {
		return entity.MailStatus{}, err
	}
	status := entity.MailStatus{SetUp: c.setUp, TestAddress: address}
	if !c.setUp {
		return status, nil
	}
	failure, err := c.failures.Get(ctx)
	if err != nil {
		return entity.MailStatus{}, err
	}
	status.FailingSince, status.LastFailedAt, status.Reason = failure.Since, failure.LastAt, failure.Reason
	return status, nil
}

func (c *controller) SendTest(ctx context.Context, rq entity.SendTestEmailRequest) (string, error) {
	if !c.setUp {
		return "", &entity.TestEmailError{Message: "Email is not set up. Turn it on and set an SMTP host, then restart the server."}
	}
	to, err := c.ownAddress(ctx, rq.AdminID)
	if err != nil {
		return "", err
	}
	if to == "" {
		// The superadmin signs in with a token, which names no address.
		parsed, err := mail.ParseAddress(strings.TrimSpace(rq.To))
		if err != nil {
			return "", &entity.TestEmailError{Message: "Enter a valid email address."}
		}
		to = parsed.Address
	}
	if err := c.Send(ctx, smtp.SendRequest{To: []string{to}, Subject: _testSubject, Body: _testBody}); err != nil {
		return "", &entity.TestEmailError{Message: err.Error()}
	}
	audit.SuccessFromContext(ctx, audit.AdminTestEmailSend).Msg("test email sent")
	return to, nil
}

// ownAddress is the admin's email, "" for the superadmin, who has none.
func (c *controller) ownAddress(ctx context.Context, adminID int64) (string, error) {
	if adminID == entity.SuperAdminID {
		return "", nil
	}
	admins, err := c.admins.List(ctx)
	if err != nil {
		return "", err
	}
	for _, a := range admins {
		if a.ID == adminID && a.DeletedAt == nil {
			return a.Email, nil
		}
	}
	return "", entity.ErrNotFound
}
