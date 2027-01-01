// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

func TestNew_WiresDependencies(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
	got := New(Params{Repository: mockRepo, PubSub: mockPubSub, IDGen: mockIDGen}).(*controller)
	if got.repo != c.repo || got.pubsub != c.pubsub || got.ids != c.ids {
		t.Errorf("New did not keep its dependencies: %+v", got)
	}
}

// A trigger that chains to another event tells the agent, in the task body, to
// publish it under the task's own id; when that event cannot be resolved the
// task is still created, just without the instruction.
func TestProcessEvent_TriggerChainsToAnotherEvent(t *testing.T) {
	trigger := model.EventTrigger{
		ID: 1, UserID: 100, EventID: 42, WorkspaceID: 10, EmitEventID: 77,
		Title: "Review", Body: "Look at {{EVENT_PAYLOAD}}", Assignee: "agent",
	}

	t.Run("resolved", func(t *testing.T) {
		c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
		mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger}, nil)
		mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
		mockIDGen.EXPECT().NextID().Return(int64(999))
		mockRepo.EXPECT().GetEvent(gomock.Any(), int64(77), int64(100)).
			Return(model.Event{ID: 77, Name: "review_done", PayloadGuidelines: "say what changed"}, nil)

		var got model.Task
		mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).
			DoAndReturn(each(func(_ context.Context, task model.Task) {
				got = task
			}))
		mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

		publish(t, c, entity.EventPublishedPayload{EventID: 42, Payload: "PR 12"})

		if !strings.HasPrefix(got.Body, "Look at PR 12") {
			t.Errorf("body = %q, want the rendered template first", got.Body)
		}
		for _, want := range []string{`"publishEvent"`, `name: "review_done"`, `taskId: "` + monoflake.ID(999).String() + `"`, "say what changed"} {
			if !strings.Contains(got.Body, want) {
				t.Errorf("body is missing %q:\n%s", want, got.Body)
			}
		}
		if got.EventID != 77 {
			t.Errorf("task EventID = %d, want 77", got.EventID)
		}
	})

	t.Run("unresolved", func(t *testing.T) {
		c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
		mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger}, nil)
		mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
		mockIDGen.EXPECT().NextID().Return(int64(999))
		mockRepo.EXPECT().GetEvent(gomock.Any(), int64(77), int64(100)).Return(model.Event{}, base.ErrNotFound)

		var got model.Task
		mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).
			DoAndReturn(each(func(_ context.Context, task model.Task) {
				got = task
			}))
		mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

		publish(t, c, entity.EventPublishedPayload{EventID: 42, Payload: "PR 12"})

		if got.Body != "Look at PR 12" {
			t.Errorf("body = %q, want only the rendered template", got.Body)
		}
	})
}

func TestProcessEvent_WorkflowStepEmptyTitleSkipped(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)
	mockRepo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "   "}}, nil)
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return(nil, nil)

	// No workspace lookup or CreateTask expected.
	publish(t, c, entity.EventPublishedPayload{EventID: 42, WorkflowID: 7})
}

// A workflow step that chains onward arms its task to publish the next event,
// named for the task so the run stays identifiable.
func TestProcessEvent_WorkflowStepChainsToNextEvent(t *testing.T) {
	step := model.WorkflowStep{
		ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, EmitEventID: 88,
		Title: "Build", Body: "Build {{EVENT_PAYLOAD}}", Assignee: "agent",
	}

	t.Run("resolved", func(t *testing.T) {
		c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
		mockRepo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).Return([]model.WorkflowStep{step}, nil)
		mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return(nil, nil)
		mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
		mockIDGen.EXPECT().NextID().Return(int64(555))
		mockRepo.EXPECT().GetEvent(gomock.Any(), int64(88), int64(100)).Return(model.Event{ID: 88, Name: "built"}, nil)

		var got model.Task
		mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).
			DoAndReturn(each(func(_ context.Context, task model.Task) {
				got = task
			}))
		mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

		publish(t, c, entity.EventPublishedPayload{EventID: 42, WorkflowID: 7, Depth: 3, Payload: "main"})

		for _, want := range []string{"Build main", `name: "built"`, `taskId: "` + monoflake.ID(555).String() + `"`} {
			if !strings.Contains(got.Body, want) {
				t.Errorf("body is missing %q:\n%s", want, got.Body)
			}
		}
		if got.EventID != 88 || got.WorkflowID != 7 || got.WorkflowDepth != 4 {
			t.Errorf("task EventID/WorkflowID/WorkflowDepth = %d/%d/%d, want 88/7/4", got.EventID, got.WorkflowID, got.WorkflowDepth)
		}
	})

	t.Run("unresolved", func(t *testing.T) {
		c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
		mockRepo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).Return([]model.WorkflowStep{step}, nil)
		mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return(nil, nil)
		mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
		mockIDGen.EXPECT().NextID().Return(int64(555))
		mockRepo.EXPECT().GetEvent(gomock.Any(), int64(88), int64(100)).Return(model.Event{}, base.ErrNotFound)

		var got model.Task
		mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).
			DoAndReturn(each(func(_ context.Context, task model.Task) {
				got = task
			}))
		mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

		publish(t, c, entity.EventPublishedPayload{EventID: 42, WorkflowID: 7, Payload: "main"})

		if got.Body != "Build main" {
			t.Errorf("body = %q, want only the rendered template", got.Body)
		}
	})
}
