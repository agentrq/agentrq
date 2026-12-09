// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"strings"
	"text/template"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const webhookDisabledSubject = "A webhook was turned off"

//go:embed webhook_disabled.txt.tmpl
var webhookDisabledText string

var webhookDisabledTemplate = template.Must(template.New("webhookDisabled").Parse(webhookDisabledText))

type webhookDisabledData struct {
	Name      string
	Workspace string
	URL       string
	Error     string
	Link      string
}

// handleWebhookEvent emails the owner of a webhook the server turned off for
// failing, when SMTP is set up.
func (c *controller) handleWebhookEvent(ctx context.Context, event entity.CRUDEvent) {
	if event.Action != entity.ActionWebhookDisable || !c.smtpEnabled {
		return
	}
	w, err := c.repo.GetWebhookByID(ctx, event.ResourceID)
	if err != nil {
		zlog.Error().Err(err).Int64("webhookID", event.ResourceID).Msg("[notification] failed to get webhook")
		return
	}
	u, err := c.repo.SystemGetUser(ctx, w.UserID)
	if err != nil {
		zlog.Error().Err(err).Int64("userID", w.UserID).Msg("[notification] failed to get user")
		return
	}
	if u.Email == "" {
		return
	}
	ws, err := c.repo.SystemGetWorkspace(ctx, w.WorkspaceID)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", w.WorkspaceID).Msg("[notification] failed to get workspace")
		return
	}
	var lastError string
	if ds, err := c.repo.ListWebhookDeliveries(ctx, w.ID, 0, 1); err == nil && len(ds) > 0 {
		lastError = answerOf(ds[0].Status)
	}
	var body strings.Builder
	err = webhookDisabledTemplate.Execute(&body, webhookDisabledData{
		Name: u.Name, Workspace: ws.Name, URL: w.URL, Error: lastError,
		Link: c.baseURL + "/workspaces/" + monoflake.ID(ws.ID).String() + "/settings?tab=webhooks&webhook=" + monoflake.ID(w.ID).String(),
	})
	if err != nil {
		zlog.Error().Err(err).Msg("[notification] failed to render the webhook email")
		return
	}
	err = c.memq.AddTask(ctx, memq.AddTaskRequest{
		QueueID: c.queueID,
		Task:    memq.Task{Val: emailTask{To: u.Email, Subject: webhookDisabledSubject, Body: body.String()}},
	})
	if err != nil {
		zlog.Error().Err(err).Msg("[notification] failed to enqueue the webhook email")
	}
}

// answerOf says what an endpoint last answered, from a delivery's status.
func answerOf(status int16) string {
	switch status {
	case model.WebhookDeliveryNotSent:
		return ""
	case model.WebhookDeliveryNoAnswer:
		return "no answer"
	}
	return fmt.Sprintf("HTTP %d %s", status, http.StatusText(int(status)))
}
