// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/storedlink"
	zlog "github.com/rs/zerolog/log"
)

type (
	Params struct {
		Repository base.Repository
		PubSub     pubsub.Service
		MemQ       memq.Service
		SMTP       smtp.Service
		BaseURL    string
		// SMTPEnabled sends the welcome email at sign-up; off, none is sent.
		SMTPEnabled bool
		// KeptOut is whether an account is kept from signing in, which is then
		// sent nothing; nil keeps nobody out.
		KeptOut func(ctx context.Context, userID int64) bool
		// ClosedWelcome is what the welcome email says in place of the account
		// being ready, of an add-on that closes new accounts; empty without one.
		ClosedWelcome string
	}

	Controller interface {
		Start(ctx context.Context) error
		EmailAccount(ctx context.Context, userID int64, subject, body string) error
	}

	controller struct {
		repo    base.Repository
		pubsub  pubsub.Service
		memq    memq.Service
		smtp    smtp.Service
		baseURL string
		queueID uint32

		smtpEnabled bool
		keptOut     func(ctx context.Context, userID int64) bool

		closedWelcome string
		retryDelays   []time.Duration
		// waiting is the emails held to be sent again.
		waiting atomic.Int64
	}
)

func New(p Params) (Controller, error) {
	// Create email queue
	res, err := p.MemQ.Create(context.Background(), memq.CreateRequest{
		Name: "email_notifications",
		Size: 1000,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create email queue: %w", err)
	}

	c := &controller{
		repo:    p.Repository,
		pubsub:  p.PubSub,
		memq:    p.MemQ,
		smtp:    p.SMTP,
		baseURL: p.BaseURL,
		queueID: res.ID,

		smtpEnabled: p.SMTPEnabled,
		keptOut:     p.KeptOut,

		closedWelcome: p.ClosedWelcome,
		retryDelays:   retryDelays,
	}

	// Add workers for email queue
	err = p.MemQ.AddWorkers(context.Background(), memq.AddWorkersRequest{
		QueueID: res.ID,
		Count:   2,
		Handle:  c.handleEmailTask,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to add email workers: %w", err)
	}

	return c, nil
}

func (c *controller) Start(ctx context.Context) error {
	res, err := c.pubsub.Subscribe(ctx, pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD, Buffer: noticerepo.Buffer})
	if err != nil {
		return fmt.Errorf("failed to subscribe to global topic: %w", err)
	}

	zlog.Info().Msg("[notification] started controller")

	go func() {
		defer res.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-res.Events:
				if !ok {
					zlog.Info().Msg("[notification] pubsub channel closed")
					return
				}

				event, ok := msg.(entity.CRUDEvent)
				if !ok {
					zlog.Error().Msg("[notification] received invalid event type")
					continue
				}

				c.processEvent(ctx, event)
			}
		}
	}()

	return nil
}

func (c *controller) processEvent(ctx context.Context, event entity.CRUDEvent) {
	defer recovery.Log("[notification] handling an event")
	ctx = noticerepo.Event(ctx)
	switch event.ResourceType {
	case entity.ResourceTask:
		c.handleTaskEvent(ctx, event)
	case entity.ResourceWorkspace:
		c.handleWorkspaceEvent(ctx, event)
	case entity.ResourceMessage:
		c.handleMessageEvent(ctx, event)
	case entity.ResourceUser:
		c.handleUserEvent(ctx, event)
	case entity.ResourceSession:
		if event.Action == entity.ActionSessionAsking {
			c.handleAgentAsking(ctx, event)
		}
	}
}

// handleAgentAsking emails that a workspace's agent has a question waiting on
// its terminal, linking to the task it works on when it has one.
func (c *controller) handleAgentAsking(ctx context.Context, event entity.CRUDEvent) {
	w, err := c.repo.SystemGetWorkspace(ctx, event.WorkspaceID)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", event.WorkspaceID).Msg("[notification] failed to get workspace")
		return
	}
	workspace := c.fromModelWorkspaceToEntity(w)
	if !c.emailsAgentNeedsInput(workspace.NotificationSettings) {
		return
	}
	var task *entity.Task
	if tasks, err := c.repo.LatestOngoingAgentTasks(ctx, w.UserID); err == nil && tasks[w.ID] != 0 {
		task = &entity.Task{ID: tasks[w.ID]}
	}
	c.NotifyAgentAsking(workspace, task)
}

func (c *controller) handleTaskEvent(ctx context.Context, event entity.CRUDEvent) {
	// Nobody is told of a deletion, and its task is not there to read.
	if event.Action == entity.ActionTaskDelete {
		return
	}
	t, err := c.repo.SystemGetTask(ctx, event.ResourceID)
	if err != nil {
		zlog.Error().Err(err).Int64("taskID", event.ResourceID).Msg("[notification] failed to get task")
		return
	}
	w, err := c.repo.SystemGetWorkspace(ctx, t.WorkspaceID)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", t.WorkspaceID).Msg("[notification] failed to get workspace")
		return
	}

	workspace := c.fromModelWorkspaceToEntity(w)
	task := c.fromModelTaskToEntity(t)

	switch event.Action {
	case entity.ActionTaskCreate:
		c.NotifyTaskCreated(workspace, task)
	// Not ActionTaskComplete: a completion raises ActionTaskUpdate too, and
	// would email twice.
	case entity.ActionTaskUpdate:
		// An edit, a move or a reply is an update too, and no status update.
		if event.StatusChanged {
			c.NotifyTaskStatusUpdated(workspace, task)
		}
	case entity.ActionTaskAllowAllCommandsToggle:
		c.NotifyTaskAllowAllCommandsToggled(workspace, task)
	}
}

func (c *controller) handleWorkspaceEvent(ctx context.Context, event entity.CRUDEvent) {
	w, err := c.repo.SystemGetWorkspace(ctx, event.ResourceID)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", event.ResourceID).Msg("[notification] failed to get workspace")
		return
	}

	workspace := c.fromModelWorkspaceToEntity(w)

	switch event.Action {
	case entity.ActionWorkspaceCreate:
		// No-op for direct notifications
	case entity.ActionWorkspaceUpdate:
		if workspace.ArchivedAt != nil {
			c.NotifyWorkspaceArchived(workspace)
		} else {
			c.NotifyWorkspaceUnarchived(workspace)
		}
	}
}

func (c *controller) handleMessageEvent(ctx context.Context, event entity.CRUDEvent) {
	m, err := c.repo.SystemGetMessage(ctx, event.ResourceID)
	if err != nil {
		zlog.Error().Err(err).Int64("messageID", event.ResourceID).Msg("[notification] failed to get message")
		return
	}
	t, err := c.repo.SystemGetTask(ctx, m.TaskID)
	if err != nil {
		zlog.Error().Err(err).Int64("taskID", m.TaskID).Msg("[notification] failed to get task")
		return
	}
	w, err := c.repo.SystemGetWorkspace(ctx, t.WorkspaceID)
	if err != nil {
		zlog.Error().Err(err).Int64("workspaceID", t.WorkspaceID).Msg("[notification] failed to get workspace")
		return
	}

	workspace := c.fromModelWorkspaceToEntity(w)
	task := c.fromModelTaskToEntity(t)
	message := c.fromModelMessageToEntity(m)

	switch event.Action {
	case entity.ActionMessageCreate:
		c.NotifyTaskReceivedMessage(workspace, task, message)
	}
}

// Mappers (Internal)

func (c *controller) fromModelWorkspaceToEntity(m model.Workspace) entity.Workspace {
	res := entity.Workspace{
		ID:               m.ID,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
		UserID:           m.UserID,
		Name:             m.Name,
		Description:      m.Description,
		Icon:             m.Icon,
		ArchivedAt:       m.ArchivedAt,
		AutoAllowedTools: make([]string, 0),
	}
	if len(m.AutoAllowedTools) > 0 {
		_ = json.Unmarshal(m.AutoAllowedTools, &res.AutoAllowedTools)
	}
	if len(m.NotificationSettings) > 0 {
		var ns entity.NotificationSettings
		if err := json.Unmarshal(m.NotificationSettings, &ns); err == nil {
			res.NotificationSettings = &ns
		}
	}
	return res
}

func (c *controller) fromModelTaskToEntity(m model.Task) entity.Task {
	var atts []entity.Attachment
	if len(m.Attachments) > 0 {
		_ = json.Unmarshal(m.Attachments, &atts)
		for i := range atts {
			atts[i].URL = storedlink.Read(atts[i].URL)
		}
	}

	return entity.Task{
		ID:               m.ID,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
		WorkspaceID:      m.WorkspaceID,
		UserID:           m.UserID,
		CreatedBy:        m.CreatedBy,
		Assignee:         m.Assignee,
		Status:           m.Status,
		Title:            m.Title,
		Body:             m.Body,
		Response:         m.Response,
		ReplyText:        m.ReplyText,
		Attachments:      atts,
		CronSchedule:     m.CronSchedule,
		ParentID:         m.ParentID,
		SortOrder:        m.SortOrder,
		AllowAllCommands: m.AllowAllCommands,
	}
}

func (c *controller) fromModelMessageToEntity(m model.Message) entity.Message {
	var atts []entity.Attachment
	if len(m.Attachments) > 0 {
		_ = json.Unmarshal(m.Attachments, &atts)
		for i := range atts {
			atts[i].URL = storedlink.Read(atts[i].URL)
		}
	}
	var metadata any
	if raw := storedlink.ReadIn(m.Metadata); len(raw) > 0 {
		_ = json.Unmarshal(raw, &metadata)
	}
	return entity.Message{
		ID:          m.ID,
		CreatedAt:   m.CreatedAt,
		TaskID:      m.TaskID,
		UserID:      m.UserID,
		Sender:      m.Sender,
		Text:        m.Text,
		Attachments: atts,
		Metadata:    metadata,
	}
}
