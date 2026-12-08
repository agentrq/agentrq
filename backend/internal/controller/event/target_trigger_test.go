// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// created is what a trigger into the other target was created with.
type created struct {
	trigger     model.EventTrigger
	title, body string
}

// fakeTarget records what the consumer created in the edition's other
// target, refusing with err.
type fakeTarget struct {
	got []created
	err error
}

func (f *fakeTarget) CreateTriggered(_ context.Context, tr model.EventTrigger, title, body string) error {
	f.got = append(f.got, created{tr, title, body})
	return f.err
}

func TestProcessEvent_TriggerIntoTheOtherTarget(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
	issues := &fakeTarget{}
	c.targets = issues

	// One trigger into a workspace and one into the other target: the task
	// is created as before, the other through the edition, rendered, and
	// nothing of the workspace's path (the workspace read, an id, a task)
	// runs for it.
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
		{ID: 1, EventID: 42, WorkspaceID: 10, Title: "Task", Assignee: "agent"},
		{ID: 2, EventID: 42, ProjectID: 500, UserID: 7, Title: "Deploy {{EVENT_SUBJECT}}", Body: "Log:\n{{EVENT_PAYLOAD}}\n{{EVENT_FAQ}}", EmitEventID: 9},
	}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 7}, nil)
	mockIDGen.EXPECT().NextID().Return(int64(999))
	mockRepo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(model.Task{ID: 999}, nil)
	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	c.processEvent(context.Background(), entity.EventPublishedPayload{EventID: 42, Name: "deploy", Subject: "v1.2", Payload: "boom",
		FAQ: []entity.EventFAQ{{Q: "why", A: "disk"}}})

	if len(issues.got) != 1 {
		t.Fatalf("asked for %d issues", len(issues.got))
	}
	if got := issues.got[0]; got.trigger.ID != 2 || got.title != "Deploy v1.2" || got.body != "Log:\nboom\nQ: why\nA: disk" {
		t.Errorf("created %+v", got)
	}
}

func TestProcessEvent_TriggerIntoTheOtherTargetSkips(t *testing.T) {
	ev := entity.EventPublishedPayload{EventID: 42, Name: "deploy"}
	trigger := model.EventTrigger{ID: 2, EventID: 42, ProjectID: 500, UserID: 7, Title: "Deploy"}

	// A title left blank creates nothing.
	c, mockRepo, _, _ := newTestController(t)
	issues := &fakeTarget{}
	c.targets = issues
	blank := trigger
	blank.Title = "   "
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{blank}, nil)
	c.processEvent(context.Background(), ev)
	if len(issues.got) != 0 {
		t.Errorf("a blank title asked for %+v", issues.got)
	}

	// Without another target, as in the open-source edition, the trigger
	// is not fired.
	c, mockRepo, _, _ = newTestController(t)
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger}, nil)
	c.processEvent(context.Background(), ev)

	// A refusal (an archived project, an owner who left) is logged and the
	// next trigger still runs.
	c, mockRepo, _, _ = newTestController(t)
	issues = &fakeTarget{err: errors.New("the project is archived")}
	c.targets = issues
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger, trigger}, nil)
	c.processEvent(context.Background(), ev)
	if len(issues.got) != 2 {
		t.Errorf("asked for %d issues, want both triggers tried", len(issues.got))
	}
}

func TestOneLineTitle(t *testing.T) {
	long := strings.Repeat("é", maxTitleLength+5)
	for in, want := range map[string]string{
		"Deploy\tfailed":    "Deploy failed",
		"  a\nb\x1b[0m c  ": "a b [0m c",
		"plain":             "plain",
		"\x00\x07":          "",
		long:                strings.Repeat("é", maxTitleLength-1) + "…",
	} {
		if got := oneLineTitle(in); got != want {
			t.Errorf("oneLineTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNew_WiresTheOtherTarget(t *testing.T) {
	target := &fakeTarget{}
	if got := New(Params{Targets: target}).(*controller); got.targets != target {
		t.Errorf("New dropped the target: %+v", got)
	}
}
