// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"text/template"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	mock_memq "github.com/agentrq/agentrq/backend/internal/service/mocks/memq"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

var webhookDisabled = entity.CRUDEvent{Action: entity.ActionWebhookDisable, ResourceType: entity.ResourceWebhook, ResourceID: 9, UserID: 7, WorkspaceID: 5}

var disabledHook = model.Webhook{ID: 9, WorkspaceID: 5, UserID: 7, URL: "https://hooks.example.com/in"}

func TestWebhookDisabledEmail_SentToTheOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		deliveries []model.WebhookDelivery
		err        error
		want       string
	}{
		"with the last answer":   {[]model.WebhookDelivery{{ID: 30, Status: 503}}, nil, "Last answer: HTTP 503 Service Unavailable"},
		"with no answer":         {[]model.WebhookDelivery{{ID: 30, Status: model.WebhookDeliveryNoAnswer}}, nil, "Last answer: no answer"},
		"before an attempt":      {[]model.WebhookDelivery{{ID: 30, Status: model.WebhookDeliveryNotSent}}, nil, "Last answer: none recorded"},
		"with no delivery":       {nil, nil, "Last answer: none recorded"},
		"when the log is unread": {nil, errors.New("database unavailable"), "Last answer: none recorded"},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := mock_repository.NewMockRepository(ctrl)
			mq := mock_memq.NewMockService(ctrl)
			repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
			repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{ID: 7, Email: "ada@example.com", Name: "Ada"}, nil)
			repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{ID: 5, Name: "Shop"}, nil)
			repo.EXPECT().ListWebhookDeliveries(gomock.Any(), int64(9), int64(0), 1).Return(tc.deliveries, tc.err)

			var got emailTask
			mq.EXPECT().AddTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req memq.AddTaskRequest) error {
				if req.QueueID != 3 {
					t.Errorf("QueueID = %d, want the email queue", req.QueueID)
				}
				got = req.Task.Val.(emailTask)
				return nil
			})

			c := &controller{repo: repo, memq: mq, queueID: 3, baseURL: "https://app.example.com", smtpEnabled: true}
			c.processEvent(context.Background(), webhookDisabled)

			if got.To != "ada@example.com" || got.Subject != webhookDisabledSubject {
				t.Fatalf("email = %+v", got)
			}
			link := "https://app.example.com/workspaces/" + monoflake.ID(5).String() + "/settings?tab=webhooks&webhook=" + monoflake.ID(9).String()
			for _, want := range []string{"Hi Ada,", `your workspace "Shop" was turned off`, "  https://hooks.example.com/in", tc.want, "Open its settings: " + link} {
				if !strings.Contains(got.Body, want) {
					t.Errorf("body misses %q:\n%s", want, got.Body)
				}
			}
		})
	}
}

func TestWebhookDisabledEmail_NotSent(t *testing.T) {
	ctx := context.Background()

	t.Run("for another webhook action", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		// No repository or queue call is expected.
		c := &controller{repo: mock_repository.NewMockRepository(ctrl), memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		for _, a := range []entity.Action{entity.ActionWebhookCreate, entity.ActionWebhookUpdate, entity.ActionWebhookDelete, entity.ActionWebhookDeliver} {
			ev := webhookDisabled
			ev.Action = a
			c.processEvent(ctx, ev)
		}
	})

	t.Run("when SMTP is off", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		c := &controller{repo: mock_repository.NewMockRepository(ctrl), memq: mock_memq.NewMockService(ctrl)}
		c.handleWebhookEvent(ctx, webhookDisabled)
	})

	t.Run("when the webhook cannot be read", func(t *testing.T) {
		logs := captureLogs(t)
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(model.Webhook{}, errors.New("gone"))
		c := &controller{repo: repo, memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
		logs.waitFor(t, "failed to get webhook")
	})

	t.Run("when the user cannot be read", func(t *testing.T) {
		logs := captureLogs(t)
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{}, errors.New("database unavailable"))
		c := &controller{repo: repo, memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
		logs.waitFor(t, "failed to get user")
	})

	t.Run("when the user has no email", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{ID: 7}, nil)
		c := &controller{repo: repo, memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
	})

	t.Run("when the workspace cannot be read", func(t *testing.T) {
		logs := captureLogs(t)
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{ID: 7, Email: "a@example.com"}, nil)
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{}, errors.New("gone"))
		c := &controller{repo: repo, memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
		logs.waitFor(t, "failed to get workspace")
	})

	t.Run("when the template fails", func(t *testing.T) {
		logs := captureLogs(t)
		prev := webhookDisabledTemplate
		webhookDisabledTemplate = template.Must(template.New("bad").Parse("{{.Missing}}"))
		t.Cleanup(func() { webhookDisabledTemplate = prev })

		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{ID: 7, Email: "a@example.com"}, nil)
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{ID: 5}, nil)
		repo.EXPECT().ListWebhookDeliveries(gomock.Any(), int64(9), int64(0), 1).Return(nil, nil)
		c := &controller{repo: repo, memq: mock_memq.NewMockService(ctrl), smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
		logs.waitFor(t, "failed to render the webhook email")
	})

	t.Run("when the queue refuses it", func(t *testing.T) {
		logs := captureLogs(t)
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockRepository(ctrl)
		mq := mock_memq.NewMockService(ctrl)
		repo.EXPECT().GetWebhookByID(gomock.Any(), int64(9)).Return(disabledHook, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), int64(7)).Return(model.User{ID: 7, Email: "a@example.com"}, nil)
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{ID: 5}, nil)
		repo.EXPECT().ListWebhookDeliveries(gomock.Any(), int64(9), int64(0), 1).Return(nil, nil)
		mq.EXPECT().AddTask(gomock.Any(), gomock.Any()).Return(errors.New("queue full"))
		c := &controller{repo: repo, memq: mq, smtpEnabled: true}
		c.handleWebhookEvent(ctx, webhookDisabled)
		logs.waitFor(t, "failed to enqueue the webhook email")
	})
}
