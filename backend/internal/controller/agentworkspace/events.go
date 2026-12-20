// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
)

// PublishEvent fires the owner's event of that name. run scopes the
// consumer's fan-out to a single workflow's steps instead of the global
// triggers.
func (c Controller) PublishEvent(ctx context.Context, eventName string, payload string, faq []entity.EventFAQ, run entity.WorkflowRun) error {
	ev, err := c.Repo.GetEventByName(ctx, eventName, c.uid())
	if err != nil {
		return fmt.Errorf("event %q not found", eventName)
	}

	// The run comes from the publishing task and nowhere else: the agent
	// identifies its task, and the task row carries both the workflow and the
	// hop count. A workflow is never named by the caller, so there is no
	// second source to reconcile against.
	c.PubSub.Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicEvents,
		Event: entity.EventPublishedPayload{
			EventID:    ev.ID,
			Name:       ev.Name,
			Payload:    payload,
			FAQ:        faq,
			WorkflowID: run.WorkflowID,
			Depth:      run.Depth,
		},
	})
	e := audit.SuccessFromContext(ctx, audit.EventPublish)
	if client, ok := audit.ClientFromContext(ctx); !ok || client.UserID == "" {
		e = e.Str("user_id", c.owner)
	}
	e = e.Str("event_id", monoflake.ID(ev.ID).String()).Str("workspace_id", monoflake.ID(c.workspaceID).String())
	if run.WorkflowID != 0 {
		e = e.Str("workflow_id", monoflake.ID(run.WorkflowID).String())
	}
	e.Msg("event published")
	return nil
}
