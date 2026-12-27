// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

type offerLink struct {
	*fakeLink
	offers []bool
}

func (l *offerLink) DeliverTask(ctx context.Context, taskID int64, content string, attachments ...agentlink.Attachment) {
	_, offer := agentlink.TaskOfferOf(ctx)
	l.offers = append(l.offers, offer)
	l.fakeLink.DeliverTask(ctx, taskID, content, attachments...)
}

// The offer may be the one the agent keeps, so it names the event too.
func TestAnOfferedTaskSaysSoAndNamesTheEventToPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		err  error
		want int
	}{
		"added":      {body: "do it", want: 1},
		"once":       {body: "do it" + eventinstruction.Build(eventinstruction.Params{EventName: "built"}), want: 1},
		"unreadable": {body: "do it", err: errors.New("down")},
	} {
		t.Run(name, func(t *testing.T) {
			ps := pushServer(t)
			link := &offerLink{fakeLink: &fakeLink{id: "native"}}
			ps.AttachAgentLink(link)
			ps.SetEvents(func(context.Context, entity.GetEventRequest) (*entity.GetEventResponse, error) {
				return &entity.GetEventResponse{Event: entity.Event{Name: "built"}}, tc.err
			})

			ps.pollOnce(pendingTaskRepo(entity.Task{ID: 7, Status: "notstarted", Assignee: "agent", Body: tc.body, EventID: 9, CreatedAt: time.Now()}))

			if got := strings.Count(strings.Join(link.got(), ""), "publishEvent"); got != tc.want {
				t.Errorf("named %d times, want %d: %v", got, tc.want, link.got())
			}
			if len(link.offers) != 1 || !link.offers[0] {
				t.Errorf("marked as an offer: %v", link.offers)
			}
		})
	}
}
