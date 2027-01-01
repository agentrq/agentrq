// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"github.com/mustafaturan/monoflake"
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

func instruction(taskID int64) string {
	return eventinstruction.Build(eventinstruction.Params{EventName: "built", TaskID: monoflake.ID(taskID).String()})
}

// The offer may be the one the agent keeps, so it names the event too.
func TestAnOfferedTaskSaysSoAndNamesTheEventToPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		body  string
		err   error
		want  int // instructions naming this task
		offer bool
	}{
		"added":      {body: "do it", want: 1, offer: true},
		"once":       {body: "do it" + instruction(7), want: 1, offer: true},
		"quoted":     {body: "do it" + instruction(8), want: 1, offer: true},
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

			own := `taskId: \"` + monoflake.ID(7).String() + `\"` // link.got is JSON
			if got := strings.Count(strings.Join(link.got(), ""), own); got != tc.want {
				t.Errorf("named %d times, want %d: %v", got, tc.want, link.got())
			}
			if len(link.offers) != 1 || link.offers[0] != tc.offer {
				t.Errorf("marked as an offer: %v", link.offers)
			}
		})
	}
}
