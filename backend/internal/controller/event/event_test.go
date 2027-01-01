// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

func newTestController(t *testing.T) (*controller, *mock_repo.MockRepository, *mock_pubsub.MockService, *mock_idgen.MockService) {
	t.Helper()
	ctrl := gomock.NewController(t)
	mockRepo := mock_repo.NewMockRepository(ctrl)
	mockPubSub := mock_pubsub.NewMockService(ctrl)
	mockIDGen := mock_idgen.NewMockService(ctrl)
	c := &controller{
		repo:   mockRepo,
		pubsub: mockPubSub,
		ids:    mockIDGen,
	}
	return c, mockRepo, mockPubSub, mockIDGen
}

// ── renderTemplate ────────────────────────────────────────────────────────────

// publish publishes ev, which has to be taken.
func publish(t *testing.T, c *controller, ev entity.EventPublishedPayload) {
	t.Helper()
	if err := c.Publish(ev); err != nil {
		t.Fatalf("Publish: %v", err)
	}
}

// each is a CreateTasks that stores all it is given, showing f each task.
func each(f func(context.Context, model.Task)) func(context.Context, []model.Task) error {
	return func(ctx context.Context, tasks []model.Task) error {
		for _, task := range tasks {
			f(ctx, task)
		}
		return nil
	}
}

func TestRenderTemplate_PayloadSubstitution(t *testing.T) {
	result := renderTemplate("Deploy: {{EVENT_PAYLOAD}}", "v1.2.3", "")
	if result != "Deploy: v1.2.3" {
		t.Errorf("unexpected result: %q", result)
	}
}

func TestRenderTemplate_FAQSubstitution(t *testing.T) {
	result := renderTemplate("Context:\n{{EVENT_FAQ}}", "", "Q: What?\nA: Nothing.")
	if result != "Context:\nQ: What?\nA: Nothing." {
		t.Errorf("unexpected result: %q", result)
	}
}

func TestRenderTemplate_BothVars(t *testing.T) {
	result := renderTemplate("{{EVENT_PAYLOAD}}\n{{EVENT_FAQ}}", "deployed", "Q: Why?\nA: Because.")
	want := "deployed\nQ: Why?\nA: Because."
	if result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestRenderTemplate_NoVars(t *testing.T) {
	result := renderTemplate("Fixed title", "payload", "faq")
	if result != "Fixed title" {
		t.Errorf("unexpected result: %q", result)
	}
}

func TestRenderTemplate_EmptyAfterSubstitution(t *testing.T) {
	result := renderTemplate("  {{EVENT_PAYLOAD}}  ", "", "")
	if result != "" {
		t.Errorf("expected empty after trim, got %q", result)
	}
}

func TestRenderTemplate_MissingVarSafe(t *testing.T) {
	// Template with only one var — the other substitution is a no-op
	result := renderTemplate("Payload: {{EVENT_PAYLOAD}}", "hello", "")
	if result != "Payload: hello" {
		t.Errorf("unexpected result: %q", result)
	}
}

// ── renderFAQ ─────────────────────────────────────────────────────────────────

func TestRenderFAQ_Empty(t *testing.T) {
	result := renderFAQ(nil)
	if result != "" {
		t.Errorf("expected empty, got %q", result)
	}
}

func TestRenderFAQ_SingleItem(t *testing.T) {
	faq := []entity.EventFAQ{{Q: "What happened?", A: "Deploy succeeded."}}
	result := renderFAQ(faq)
	want := "Q: What happened?\nA: Deploy succeeded."
	if result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestRenderFAQ_MultipleItems(t *testing.T) {
	faq := []entity.EventFAQ{
		{Q: "What?", A: "Deployment."},
		{Q: "Where?", A: "Production."},
	}
	result := renderFAQ(faq)
	want := "Q: What?\nA: Deployment.\n\nQ: Where?\nA: Production."
	if result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

// ── processEvent ──────────────────────────────────────────────────────────────

func TestProcessEvent_NoTriggers(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return(nil, nil)

	// No other repo calls expected
	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
		Payload: "v1",
	})
}

func TestProcessEvent_SingleTrigger(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	trigger := model.EventTrigger{
		ID:          1,
		UserID:      100,
		EventID:     42,
		WorkspaceID: 10,
		Title:       "Fix {{EVENT_SUBJECT}} ({{EVENT_PAYLOAD}})",
		Body:        "Details: {{EVENT_PAYLOAD}}",
		Assignee:    "agent",
	}

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{trigger}, nil)

	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 100}, nil)

	mockIDGen.EXPECT().NextID().Return(int64(999))

	var created model.Task
	mockRepo.EXPECT().
		CreateTasks(gomock.Any(), gomock.Any()).
		DoAndReturn(each(func(_ context.Context, task model.Task) {
			created = task
		}))

	mockPubSub.EXPECT().
		Publish(gomock.Any(), gomock.Any()).
		Return(&pubsub.PublishResponse{}, nil)

	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
		Subject: "Jira issue ABC-1234",
		Payload: "v1.2.3",
	})

	// The title takes the subject, never the payload; the body takes the payload.
	if want := "Fix Jira issue ABC-1234 ({{EVENT_PAYLOAD}})"; created.Title != want {
		t.Errorf("the task was created with the title %q, want %q", created.Title, want)
	}
	if created.Body != "Details: v1.2.3" || created.TriggerID != 42 || created.WorkspaceID != 10 {
		t.Errorf("the task was created with body %q, trigger %d and workspace %d, want %q, 42 and 10", created.Body, created.TriggerID, created.WorkspaceID, "Details: v1.2.3")
	}
}

func TestRenderTitle(t *testing.T) {
	long := strings.Repeat("é", maxTitleLength+5)
	for _, tc := range []struct {
		name, title string
		ev          entity.EventPublishedPayload
		want        string
	}{
		{"a static title is kept", " Review the deploy ", entity.EventPublishedPayload{Name: "deploy_done", Subject: "x"}, "Review the deploy"},
		{"the subject placeholder becomes the subject", "Work on {{EVENT_SUBJECT}}", entity.EventPublishedPayload{Subject: "Jira issue ABC-1234"}, "Work on Jira issue ABC-1234"},
		{"an event without a subject leaves the rest of the title", "{{EVENT_SUBJECT}} triaged", entity.EventPublishedPayload{Name: "jira"}, "triaged"},
		{"a title that comes out empty is the event's name", "{{EVENT_SUBJECT}}", entity.EventPublishedPayload{Name: "jira_issue"}, "jira_issue"},
		{"a blank title stays blank, so the task is skipped", "  ", entity.EventPublishedPayload{Name: "jira_issue"}, ""},
		{"a missing subject mid-title leaves no double space", "Triage {{EVENT_SUBJECT}}  now", entity.EventPublishedPayload{Name: "jira"}, "Triage now"},
		{"a title over the column's size is cut and marked", "{{EVENT_SUBJECT}}", entity.EventPublishedPayload{Subject: long}, strings.Repeat("é", maxTitleLength-1) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderTitle(tc.title, tc.ev); got != tc.want {
				t.Errorf("renderTitle(%q) returned %q, want %q", tc.title, got, tc.want)
			}
		})
	}
}

func TestProcessEvent_MultipleWorkspaces(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	triggers := []model.EventTrigger{
		{ID: 1, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "Task in ws10", Assignee: "agent"},
		{ID: 2, UserID: 100, EventID: 42, WorkspaceID: 20, Title: "Task in ws20", Assignee: "human"},
	}

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return(triggers, nil)

	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 100}, nil)
	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(20)).
		Return(model.Workspace{ID: 20, UserID: 100}, nil)

	mockIDGen.EXPECT().NextID().Return(int64(111)).Times(1)
	mockIDGen.EXPECT().NextID().Return(int64(222)).Times(1)

	// Both in one call, so a stop leaves both or neither.
	mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Len(2)).Return(nil)

	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).Times(2)

	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
		Payload: "v1.2.3",
	})
}

func TestProcessEvent_EmptyTitleSkipped(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)

	trigger := model.EventTrigger{
		ID:          1,
		UserID:      100,
		EventID:     42,
		WorkspaceID: 10,
		Title:       "  ", // whitespace-only title is treated as empty
		Assignee:    "agent",
	}

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{trigger}, nil)

	// SystemGetWorkspace and CreateTask must NOT be called — empty title guard fires first
	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
		Payload: "some payload",
	})
}

func TestProcessEvent_WorkspaceNotFound(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)

	trigger := model.EventTrigger{
		ID: 1, UserID: 100, EventID: 42, WorkspaceID: 99, Title: "My task", Assignee: "agent",
	}

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{trigger}, nil)

	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(99)).
		Return(model.Workspace{}, base.ErrNotFound)

	// No CreateTask call expected
	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
	})
}

func TestProcessEvent_WithCronSchedule(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	trigger := model.EventTrigger{
		ID:           1,
		UserID:       100,
		EventID:      42,
		WorkspaceID:  10,
		Title:        "Recurring check",
		Assignee:     "agent",
		CronSchedule: "0 * * * *",
	}

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{trigger}, nil)

	mockRepo.EXPECT().
		SystemGetWorkspace(gomock.Any(), int64(10)).
		Return(model.Workspace{ID: 10, UserID: 100}, nil)

	mockIDGen.EXPECT().NextID().Return(int64(500))

	mockRepo.EXPECT().
		CreateTasks(gomock.Any(), gomock.Any()).
		DoAndReturn(each(func(_ context.Context, task model.Task) {
			if task.Status != "notstarted" || task.CronSchedule != "" {
				t.Errorf("status %q, schedule %q: a triggered task is not scheduled", task.Status, task.CronSchedule)
			}
		}))

	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	publish(t, c, entity.EventPublishedPayload{
		EventID: 42,
		Name:    "deploy_done",
	})
}

// ── Workflow runs ─────────────────────────────────────────────────────────────

// A workflow publish runs the workflow's own steps AND the event's global
// subscribers. The event was genuinely published, so anything subscribed to it
// hears about it; a workflow adds routing on top of an event, it does not
// replace it.
func TestProcessEvent_WorkflowRunsStepsAndGlobalTriggers(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	mockRepo.EXPECT().
		SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{
			{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "workflow step", Assignee: "agent", MadeForUserID: 5, ChangedForUserID: 6},
		}, nil)

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{
			{ID: 2, UserID: 100, EventID: 42, WorkspaceID: 20, Title: "global subscriber", Assignee: "agent", MadeForUserID: 7, ChangedForUserID: 8},
		}, nil)

	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{ID: 20, UserID: 100}, nil)
	mockIDGen.EXPECT().NextID().Return(int64(111))
	mockIDGen.EXPECT().NextID().Return(int64(222))

	created := make(map[string]model.Task)
	mockRepo.EXPECT().
		CreateTasks(gomock.Any(), gomock.Any()).
		DoAndReturn(each(func(_ context.Context, task model.Task) {
			created[task.Title] = task
		}))

	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).Times(2)

	publish(t, c, entity.EventPublishedPayload{
		EventID:    42,
		Name:       "code_changed",
		Payload:    "v1",
		WorkflowID: 7,
	})

	if len(created) != 2 {
		t.Fatalf("expected both a workflow step task and a global trigger task, got %d: %v", len(created), created)
	}

	// The workflow task carries the run forward so the chain continues.
	step := created["workflow step"]
	if step.WorkflowID != 7 {
		t.Errorf("workflow step task WorkflowID = %d, want 7", step.WorkflowID)
	}
	if step.WorkflowDepth != 1 {
		t.Errorf("workflow step task WorkflowDepth = %d, want 1", step.WorkflowDepth)
	}

	// The global subscriber sits outside the workflow, so it must NOT inherit
	// it — otherwise an unrelated pipeline gets dragged into a graph that never
	// declared it.
	global := created["global subscriber"]
	if global.WorkflowID != 0 {
		t.Errorf("global trigger task WorkflowID = %d, want 0 (must not inherit the workflow)", global.WorkflowID)
	}

	// Each is work of whose step or trigger made it.
	if step.MadeForUserID != 5 || step.ChangedForUserID != 6 || global.MadeForUserID != 7 || global.ChangedForUserID != 8 {
		t.Errorf("the step's task is %d's and %d's, the trigger's %d's and %d's", step.MadeForUserID, step.ChangedForUserID, global.MadeForUserID, global.ChangedForUserID)
	}
}

// A publish with no workflow keeps the original behavior exactly.
func TestProcessEvent_NoWorkflowSkipsWorkflowLookup(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	// SystemListWorkflowStepsByEvent must not be called at all.
	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{
			{ID: 1, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "global only", Assignee: "agent"},
		}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
	mockIDGen.EXPECT().NextID().Return(int64(1))
	mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).Return(nil)
	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	publish(t, c, entity.EventPublishedPayload{EventID: 42, Name: "deploy_done"})
}

// The hop cap stops a runaway run. Cycles are refused at setup, so this only
// fires for rows that reached storage another way — but it must still stop, and
// it must not suppress the event's global subscribers, which are not part of
// the loop.
func TestProcessEvent_WorkflowDepthLimit(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{
			{ID: 1, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "global still runs", Assignee: "agent"},
		}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100}, nil)
	mockIDGen.EXPECT().NextID().Return(int64(1))
	mockRepo.EXPECT().CreateTasks(gomock.Any(), gomock.Any()).Return(nil)
	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	publish(t, c, entity.EventPublishedPayload{
		EventID:    42,
		Name:       "looped",
		WorkflowID: 7,
		Depth:      maxWorkflowDepth,
	})
}

// Tasks an event or workflow creates are agent-created, so they start with the
// workspace's clear-context default, like every other agent-created task.
func TestProcessEvent_TasksInheritWorkspaceClearContextDefault(t *testing.T) {
	for _, want := range []bool{true, false} {
		t.Run(fmt.Sprintf("default=%v", want), func(t *testing.T) {
			c, mockRepo, mockPubSub, mockIDGen := newTestController(t)

			mockRepo.EXPECT().
				SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
				Return([]model.WorkflowStep{
					{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "workflow step", Assignee: "agent"},
				}, nil)
			mockRepo.EXPECT().
				SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
				Return([]model.EventTrigger{
					{ID: 2, UserID: 100, EventID: 42, WorkspaceID: 20, Title: "global subscriber", Assignee: "agent"},
				}, nil)

			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).
				Return(model.Workspace{ID: 10, UserID: 100, ClearContextDefault: want}, nil)
			mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).
				Return(model.Workspace{ID: 20, UserID: 100, ClearContextDefault: want}, nil)
			mockIDGen.EXPECT().NextID().Return(int64(111))
			mockIDGen.EXPECT().NextID().Return(int64(222))

			created := make(map[string]model.Task)
			mockRepo.EXPECT().
				CreateTasks(gomock.Any(), gomock.Any()).
				DoAndReturn(each(func(_ context.Context, task model.Task) {
					created[task.Title] = task
				}))
			mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).Times(2)

			publish(t, c, entity.EventPublishedPayload{
				EventID:    42,
				Name:       "code_changed",
				WorkflowID: 7,
			})

			for _, title := range []string{"workflow step", "global subscriber"} {
				if got := created[title].ClearContext; got != want {
					t.Errorf("%s task ClearContext = %v, want %v", title, got, want)
				}
			}
		})
	}
}

// ── archived and deleted target workspaces ────────────────────────────────────

// SystemGetWorkspace returns archived workspaces too, and a task created in one
// is seen by nobody, so an archived target must be skipped on both paths.
func TestProcessEvent_ArchivedTargetsAreSkipped(t *testing.T) {
	c, mockRepo, mockPubSub, mockIDGen := newTestController(t)
	archived := time.Now()

	mockRepo.EXPECT().
		SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{
			{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "archived step", Assignee: "agent"},
			{ID: 2, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 30, Title: "live step", Assignee: "agent"},
		}, nil)
	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{
			{ID: 3, UserID: 100, EventID: 42, WorkspaceID: 20, Title: "archived trigger", Assignee: "agent"},
		}, nil)

	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100, ArchivedAt: &archived}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{ID: 20, UserID: 100, ArchivedAt: &archived}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(30)).Return(model.Workspace{ID: 30, UserID: 100}, nil)

	// Only the live step gets an ID, a task and a publish.
	mockIDGen.EXPECT().NextID().Return(int64(111))
	var created []model.Task
	mockRepo.EXPECT().
		CreateTasks(gomock.Any(), gomock.Any()).
		DoAndReturn(each(func(_ context.Context, task model.Task) {
			created = append(created, task)
		}))
	mockPubSub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil)

	publish(t, c, entity.EventPublishedPayload{
		EventID: 42, Name: "code_changed", WorkflowID: 7,
	})

	if len(created) != 1 || created[0].WorkspaceID != 30 {
		t.Fatalf("expected one task, in the live workspace 30; got %+v", created)
	}
}

// No trigger or step may target a fork, but one saved before that rule may
// still name one: it is skipped on both paths, like an archived workspace.
func TestProcessEvent_ForkTargetsAreSkipped(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)

	mockRepo.EXPECT().
		SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "fork step", Assignee: "agent"}}, nil)
	mockRepo.EXPECT().
		SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{{ID: 3, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "fork trigger", Assignee: "agent"}}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 100, ForkOfID: 9}, nil).Times(2)

	// No CreateTask call expected.
	publish(t, c, entity.EventPublishedPayload{EventID: 42, Name: "code_changed", WorkflowID: 7})
}

// One read as its workspace was moved to another account makes no task there.
func TestProcessEvent_AnotherAccountsTargetsAreSkipped(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)
	mockRepo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "step", Assignee: "agent"}}, nil)
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).
		Return([]model.EventTrigger{{ID: 3, UserID: 100, EventID: 42, WorkspaceID: 10, Title: "trigger", Assignee: "agent"}}, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(10)).Return(model.Workspace{ID: 10, UserID: 200}, nil).Times(2)

	// No CreateTask call expected.
	publish(t, c, entity.EventPublishedPayload{EventID: 42, Name: "code_changed", WorkflowID: 7})
}

func TestProcessEvent_WorkflowStepWorkspaceNotFound(t *testing.T) {
	c, mockRepo, _, _ := newTestController(t)

	mockRepo.EXPECT().
		SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
		Return([]model.WorkflowStep{{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 99, Title: "step"}}, nil)
	mockRepo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return(nil, nil)
	mockRepo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(99)).Return(model.Workspace{}, base.ErrNotFound)

	// No CreateTask call expected
	publish(t, c, entity.EventPublishedPayload{EventID: 42, WorkflowID: 7})
}

// ── Start ─────────────────────────────────────────────────────────────────────

// Start sweeps triggers and steps orphaned by workspaces deleted before
// DeleteWorkspace removed them; a failed sweep is only logged.
func TestStart_DeletesOrphanedEventRouting(t *testing.T) {
	for name, tc := range map[string]struct {
		n   int64
		err error
	}{
		"some deleted":      {n: 3},
		"nothing to delete": {},
		"sweep fails":       {err: errRead},
	} {
		t.Run(name, func(t *testing.T) {
			c, mockRepo, _, _ := newTestController(t)
			mockRepo.EXPECT().SystemDeleteOrphanedEventRouting(gomock.Any()).Return(tc.n, tc.err)
			c.Start(context.Background())
		})
	}
}
