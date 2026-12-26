// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/controller/event"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"

	zlog "github.com/rs/zerolog/log"
)

// PublishEvent fires the owner's event of that name. run scopes the
// consumer's fan-out to a single workflow's steps instead of the global
// triggers. Without an error, every task it sets off is stored.
func (c Controller) PublishEvent(ctx context.Context, eventName string, payload string, faq []entity.EventFAQ, run entity.WorkflowRun) error {
	ev, err := c.Repo.GetEventByName(ctx, eventName, c.uid())
	if errors.Is(err, base.ErrNotFound) {
		return fmt.Errorf("event %q not found", eventName)
	}
	if err != nil {
		return notPublished(eventName, err)
	}

	// The run comes from the publishing task and nowhere else: the agent
	// identifies its task, and the task row carries both the workflow and the
	// hop count. A workflow is never named by the caller, so there is no
	// second source to reconcile against.
	if err := c.Events.Publish(entity.EventPublishedPayload{
		EventID:    ev.ID,
		Name:       ev.Name,
		Payload:    payload,
		FAQ:        faq,
		WorkflowID: run.WorkflowID,
		Depth:      run.Depth,
	}); err != nil {
		return notPublished(eventName, err)
	}
	// A run, not audited (the event and its triggers are); logged so a
	// workflow can be followed.
	e := zlog.Debug().Str("user_id", c.owner).Str("event_id", monoflake.ID(ev.ID).String()).Str("workspace_id", monoflake.ID(c.workspaceID).String())
	if run.WorkflowID != 0 {
		e = e.Str("workflow_id", monoflake.ID(run.WorkflowID).String())
	}
	e.Msg("[events] event published")
	return nil
}

// notPublished is what the agent is told when an event could not be published.
// The cause, which may name the server's insides, goes only to its log.
func notPublished(eventName string, cause error) error {
	zlog.Error().Err(cause).Msg("[events] event not published")
	if errors.Is(cause, event.ErrUnknown) {
		return fmt.Errorf("event %q may have been published, but the database gave no answer: do not publish it again, ask the human to check whether its tasks are there", eventName)
	}
	return fmt.Errorf("event %q could not be published and nothing was made of it; publish it again", eventName)
}
