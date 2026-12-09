// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelmapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// webhookSnapshotRepo is what webhookSnapshots reads.
type webhookSnapshotRepo interface {
	SystemGetTask(ctx context.Context, id int64) (model.Task, error)
	SystemGetMessage(ctx context.Context, id int64) (model.Message, error)
	SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error)
	GetPanoDoc(ctx context.Context, userID, id int64, now time.Time) (model.PanoDoc, error)
	GetSession(ctx context.Context, id, userID int64) (model.Session, error)
}

// webhookSnapshots reads the resource a webhook event is about, as the REST
// API returns it.
type webhookSnapshots struct {
	repo webhookSnapshotRepo
}

func (s webhookSnapshots) Snapshot(ctx context.Context, ev entity.CRUDEvent, ws model.Workspace) (string, any, error) {
	key, v, err := s.read(ctx, ev, ws)
	if errors.Is(err, entity.ErrNotFound) {
		// Gone by now, as a deleted task is: the event names its id.
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return key, v, nil
}

func (s webhookSnapshots) read(ctx context.Context, ev entity.CRUDEvent, ws model.Workspace) (string, any, error) {
	switch ev.ResourceType {
	case entity.ResourceTask:
		t, err := s.repo.SystemGetTask(ctx, ev.ResourceID)
		if err != nil {
			return "", nil, err
		}
		return "task", mapper.FromTaskEntityToWebhookView(modelmapper.FromTaskModelToTaskEntity(t)), nil
	case entity.ResourceMessage:
		m, err := s.repo.SystemGetMessage(ctx, ev.ResourceID)
		if err != nil {
			return "", nil, err
		}
		return "message", mapper.FromMessageEntityToWebhookView(modelmapper.FromMessageModelToMessageEntity(m)), nil
	case entity.ResourceWorkspace:
		w := ws
		// A fork's events name the fork; any other, the workspace itself.
		if ev.ResourceID != ws.ID {
			var err error
			if w, err = s.repo.SystemGetWorkspace(ctx, ev.ResourceID); err != nil {
				return "", nil, err
			}
		}
		if w.UserID == 0 {
			return "", nil, entity.ErrNotFound // deleted
		}
		return "workspace", mapper.FromWorkspaceEntityToWebhookView(modelmapper.FromWorkspaceModelToWorkspaceEntity(w)), nil
	case entity.ResourcePano:
		d, err := s.repo.GetPanoDoc(ctx, ev.UserID, ev.ResourceID, time.Now())
		if err != nil {
			return "", nil, err
		}
		return "panoDoc", mapper.FromPanoDocEntityToWebhookView(crud.PanoDocEntity(d)), nil
	case entity.ResourceSession:
		sess, err := s.repo.GetSession(ctx, ev.ResourceID, ev.UserID)
		if err != nil {
			return "", nil, err
		}
		return "session", crud.SessionEntity(sess), nil
	}
	return "", nil, nil
}
