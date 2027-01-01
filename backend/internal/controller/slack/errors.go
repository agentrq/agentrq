// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
)

type err string

func (e err) Error() string { return string(e) }

// What Slack is told of an error that is the server's own. Such an error is
// never posted, as others read the channel: it goes to the log.
const (
	taskGone       = "⚠️ This task was deleted or moved, so nothing was changed."
	answerNotSaved = "⚠️ Your answer could not be saved. Please try again, or answer in AgentRQ."
	askAgain       = "⚠️ Your answer was not used: this message did not show what will run. Please read it and answer again."
	askInTask      = "⚠️ Your answer was not used: this message does not show what will run. Open the task to answer: "
	taskNotCreated = "⚠️ Your task could not be created. Please try again, or create it in AgentRQ."
)

// taskRefusals are the refusals of a task or of an answer to one that are
// written for the person.
var taskRefusals = []error{
	entity.ErrAnotherTaskOngoing, entity.ErrPersonSetsAllowAll,
	entity.ErrWorkspaceArchived, entity.ErrRateLimited, entity.ErrNotFound,
}

// refusal is refusalText, with a task in the way named and linked.
func (c *controller) refusal(err error) (string, bool) {
	var ongoing *entity.OngoingTaskError
	if errors.As(err, &ongoing) {
		link := slacksvc.Link(c.taskURL(ongoing.WorkspaceID, ongoing.TaskID), ongoing.Name())
		return ongoing.Sentence(link), true
	}
	return refusalText(err)
}

// pressRefusal is refusal for a press in channelID. A card stays in its
// channel after the workspace is linked to another, so another task is named
// only in the channel linked now.
func (c *controller) pressRefusal(ctx context.Context, workspaceID int64, channelID string, err error) (string, bool) {
	var ongoing *entity.OngoingTaskError
	if errors.As(err, &ongoing) {
		if link, linkErr := c.repo.GetSlackWorkspaceLink(ctx, workspaceID); linkErr != nil || link.SlackChannelID != channelID {
			return refusalText(err)
		}
	}
	return c.refusal(err)
}

// finalRefusal is what replaces a task's buttons when no later press of them
// can work, and false for a refusal that may pass, or an error of the server's
// own: the buttons then stay.
func finalRefusal(err error) (string, bool) {
	var closed *entity.TaskClosedError
	if errors.As(err, &closed) {
		return "⚠️ This task is already " + closed.Status + ", so nothing was changed. To work on it again, reopen it in AgentRQ.", true
	}
	if errors.Is(err, entity.ErrNotFound) {
		return taskGone, true
	}
	return "", false
}

// refusalText is what err says to the person, and false for an error of the
// server's own. It never answers what an error was wrapped in.
func refusalText(err error) (string, bool) {
	var addOns *addon.Refusal
	if errors.As(err, &addOns) {
		return addOns.Message, true
	}
	for _, r := range taskRefusals {
		if errors.Is(err, r) {
			return r.Error(), true
		}
	}
	return "", false
}
