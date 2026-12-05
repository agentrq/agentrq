// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentworkspace

import (
	"context"
	"reflect"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// An event is the owner's, found by name, and fires on the events topic with
// what the agent sent and the run its task belongs to; one the owner has not
// got fires nothing.
func TestPublishEvent(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	ps := mock_pubsub.NewMockService(ctrl)
	c := New(Deps{Repo: repo, PubSub: ps}, memParent, memParent, monoflake.ID(memUser).String(), model.Workspace{})
	ctx := context.Background()
	faq := []entity.EventFAQ{{Q: "Which build?", A: "The nightly."}}

	repo.EXPECT().GetEventByName(ctx, "build.done", memUser).Return(model.Event{ID: 9, Name: "build.done"}, nil)
	ps.EXPECT().Publish(ctx, pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicEvents,
		Event:    entity.EventPublishedPayload{EventID: 9, Name: "build.done", Payload: "green", FAQ: faq, WorkflowID: 4, Depth: 2},
	}).Return(&pubsub.PublishResponse{}, nil)
	if err := c.PublishEvent(ctx, "build.done", "green", faq, entity.WorkflowRun{WorkflowID: 4, Depth: 2}); err != nil {
		t.Fatal(err)
	}

	repo.EXPECT().GetEventByName(ctx, "nope", memUser).Return(model.Event{}, errRepo)
	err := c.PublishEvent(ctx, "nope", "", nil, entity.WorkflowRun{})
	if want := `event "nope" not found`; err == nil || !reflect.DeepEqual(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
}
