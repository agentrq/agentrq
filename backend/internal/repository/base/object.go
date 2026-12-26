// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// HasObject is whether an account has the object of that kind now: an expired
// Pano doc is gone.
func (r *repository) HasObject(ctx context.Context, kind addon.ObjectType, id, userID int64, now time.Time) (bool, error) {
	q := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID)
	switch kind {
	case addon.ObjectWorkspace:
		q = q.Model(&model.Workspace{})
	case addon.ObjectMachine:
		q = q.Model(&model.Machine{})
	case addon.ObjectPano:
		q = q.Model(&model.PanoDoc{}).Where("expires_at > ?", now)
	case addon.ObjectEvent:
		q = q.Model(&model.Event{})
	case addon.ObjectWorkflow:
		q = q.Model(&model.Workflow{})
	case addon.ObjectHook:
		q = q.Model(&model.Hook{})
	case addon.ObjectHookRegistration:
		q = q.Model(&model.HookRegistration{})
	case addon.ObjectSkill:
		q = q.Model(&model.Skill{})
	default:
		return false, fmt.Errorf("no table of %q", kind)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}
