// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	_ "embed"
	"strings"
	"text/template"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	zlog "github.com/rs/zerolog/log"
)

const welcomeSubject = "Welcome to AgentRQ"

//go:embed welcome.txt.tmpl
var welcomeText string

var welcomeTemplate = template.Must(template.New("welcome").Parse(welcomeText))

type welcomeData struct {
	Name    string
	BaseURL string
	// Closed is said in place of the account being ready.
	Closed string
}

// handleUserEvent emails an account about itself, when SMTP is set up: a
// welcome when it is created, the one place a user is created at sign-up,
// and a notice each time its data is downloaded.
func (c *controller) handleUserEvent(ctx context.Context, event entity.CRUDEvent) {
	if !c.smtpEnabled {
		return
	}
	switch event.Action {
	case entity.ActionUserCreate:
		c.sendWelcome(ctx, event)
	case entity.ActionAccountExport:
		c.sendAccountExportNotice(ctx, event)
	}
}

// EmailAccount sends an account an email about itself in the background, when
// SMTP is set up and it has an address.
func (c *controller) EmailAccount(ctx context.Context, userID int64, subject, body string) error {
	if !c.smtpEnabled {
		return nil
	}
	u, err := c.repo.SystemGetUser(ctx, userID)
	if err != nil || u.Email == "" {
		return err
	}
	return c.memq.AddTask(ctx, memq.AddTaskRequest{
		QueueID: c.queueID,
		Task:    memq.Task{Val: emailTask{To: u.Email, Subject: subject, Body: body, Account: userID}},
	})
}

func (c *controller) sendWelcome(ctx context.Context, event entity.CRUDEvent) {
	u, err := c.repo.SystemGetUser(ctx, event.ResourceID)
	if err != nil {
		zlog.Error().Err(err).Int64("userID", event.ResourceID).Msg("[notification] failed to get user")
		return
	}
	if u.Email == "" {
		return
	}

	data := welcomeData{Name: u.Name, BaseURL: c.baseURL, Closed: c.closedWelcome}
	// Root is never closed.
	if event.ResourceID == addon.RootAccountID {
		data.Closed = ""
	}
	var body strings.Builder
	if err := welcomeTemplate.Execute(&body, data); err != nil {
		zlog.Error().Err(err).Msg("[notification] failed to render welcome email")
		return
	}

	err = c.memq.AddTask(ctx, memq.AddTaskRequest{
		QueueID: c.queueID,
		Task:    memq.Task{Val: emailTask{To: u.Email, Subject: welcomeSubject, Body: body.String(), Account: event.ResourceID}},
	})
	if err != nil {
		zlog.Error().Err(err).Msg("[notification] failed to enqueue welcome email")
	}
}
