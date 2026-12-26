// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Objects reads what an account has, for PathThere.
type Objects interface {
	HasObject(ctx context.Context, kind addon.ObjectType, id int64, userID string) (bool, error)
	ListWorkflowSteps(ctx context.Context, rq entity.ListWorkflowStepsRequest) (*entity.ListWorkflowStepsResponse, error)
	GetEventTrigger(ctx context.Context, rq entity.GetEventTriggerRequest) (*entity.GetEventTriggerResponse, error)
}

// PathThere answers entity.ErrNotFound for what a request's path names and the
// person does not have, before the request is served: some handlers answer an
// empty list, or what is wrong with the body, and one refused would stand out.
// An add-on's route may name an object that is not the person's own, so it
// answers for itself.
//
// A step and a trigger are looked up too. Their handlers find them by their
// own id alone, so one of a refused event would be changed through the path of
// another. What else a path names inside an object, its query already holds to
// that object.
func PathThere(ctx context.Context, objects Objects, r entity.PathThereRequest) error {
	if r.AddOnRoute {
		return nil
	}
	if r.Object != "" && !r.LookedUp {
		ok, err := objects.HasObject(ctx, r.Object, r.ObjectID, r.UserID)
		if err != nil {
			return err
		}
		if !ok {
			return entity.ErrNotFound
		}
	}
	switch r.Child {
	case entity.PathChildStep:
		rs, err := objects.ListWorkflowSteps(ctx, entity.ListWorkflowStepsRequest{WorkflowID: r.ParentID, UserID: r.UserID})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rs.WorkflowSteps, func(s entity.WorkflowStep) bool { return s.ID == r.ChildID }) {
			return entity.ErrNotFound
		}
	case entity.PathChildTrigger:
		rs, err := objects.GetEventTrigger(ctx, entity.GetEventTriggerRequest{ID: r.ChildID, UserID: r.UserID})
		if err != nil {
			return err
		}
		if rs.EventTrigger.EventID != r.ParentID {
			return entity.ErrNotFound
		}
	}
	return nil
}
