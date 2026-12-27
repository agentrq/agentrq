// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"errors"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type err string

func (e err) Error() string { return string(e) }

// What Slack is told of an error that is the server's own. Such an error is
// never posted, as others read the channel: it goes to the log.
const (
	answerNotSaved = "⚠️ Your answer could not be saved. Please try again, or answer in AgentRQ."
	taskNotCreated = "⚠️ Your task could not be created. Please try again, or create it in AgentRQ."
)

// taskRefusals are the refusals of a task or of an answer to one that are
// written for the person.
var taskRefusals = []error{
	entity.ErrAnotherTaskOngoing, entity.ErrPersonSetsAllowAll,
	entity.ErrWorkspaceArchived, entity.ErrRateLimited, entity.ErrNotFound,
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
