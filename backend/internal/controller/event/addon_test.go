// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A trigger into an add-on's target has the add-on make its work, its title
// and body filled in; one into a target no add-on has, or with no title
// left, makes nothing, and neither makes a task.
func TestProcessEvent_FiresATarget(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)
	type fired struct {
		t           addon.Trigger
		title, body string
	}
	var got []fired
	c.targets = []*addon.TriggerTarget{{Kind: "box", Fire: func(_ context.Context, t addon.Trigger, title, body string) error {
		got = append(got, fired{t, title, body})
		if t.TargetID == 8 {
			return errors.New("that box is gone")
		}
		return nil
	}}}
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 1, EventID: 42, UserID: 5, TargetKind: "box", TargetID: 7, Title: "Fix {{EVENT_SUBJECT}}", Body: "Details: {{EVENT_PAYLOAD}}"},
		{ID: 2, EventID: 42, UserID: 5, TargetKind: "box", TargetID: 8, Title: "Again"},
		{ID: 3, EventID: 42, UserID: 5, TargetKind: "crate", TargetID: 7, Title: "Nobody's"},
		{ID: 4, EventID: 42, UserID: 5, TargetKind: "box", TargetID: 7, Title: "{{EVENT_SUBJECT}}"},
	}, nil)
	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, Subject: "ABC-1", Payload: "v1"})
	want := fired{addon.Trigger{ID: 1, UserID: 5, EventID: 42, TargetID: 7, Title: "Fix {{EVENT_SUBJECT}}", Body: "Details: {{EVENT_PAYLOAD}}"}, "Fix ABC-1", "Details: v1"}
	if len(got) != 3 || got[0] != want || got[1].t.ID != 2 || got[2].t.ID != 4 || got[2].title != "ABC-1" {
		t.Errorf("fired %+v", got)
	}
	got = nil
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(43)).Return([]model.EventTrigger{
		{ID: 5, EventID: 43, TargetKind: "box", TargetID: 7, Title: "{{EVENT_SUBJECT}}"},
	}, nil)
	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 43})
	if len(got) != 0 {
		t.Errorf("a trigger with no title left fired %+v", got)
	}
}

func TestNew_KeepsTheTargets(t *testing.T) {
	targets := []*addon.TriggerTarget{{Kind: "box"}}
	if c := New(Params{Targets: targets}).(*controller); len(c.targets) != 1 || c.targets[0] != targets[0] {
		t.Errorf("targets %v", c.targets)
	}
}
