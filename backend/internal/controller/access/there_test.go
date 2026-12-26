// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type objects struct {
	gone    bool
	missing error
	asked   []string
}

func (o *objects) HasObject(_ context.Context, _ addon.ObjectType, id int64, user string) (bool, error) {
	o.asked = append(o.asked, "object")
	return !o.gone && id == 50 && user == "x", o.missing
}

func (o *objects) GetEventTrigger(_ context.Context, rq entity.GetEventTriggerRequest) (*entity.GetEventTriggerResponse, error) {
	o.asked = append(o.asked, "trigger")
	return &entity.GetEventTriggerResponse{EventTrigger: entity.EventTrigger{ID: rq.ID, EventID: 50}}, o.missing
}

func (o *objects) ListWorkflowSteps(_ context.Context, rq entity.ListWorkflowStepsRequest) (*entity.ListWorkflowStepsResponse, error) {
	o.asked = append(o.asked, "steps")
	if rq.WorkflowID != 50 {
		return &entity.ListWorkflowStepsResponse{}, o.missing
	}
	return &entity.ListWorkflowStepsResponse{WorkflowSteps: []entity.WorkflowStep{{ID: 61}}}, o.missing
}

// The object is looked up first, then what is named inside it. One that is
// another's is not found, and one that cannot be looked up is not let through.
func TestPathThere(t *testing.T) {
	down := errors.New("down")
	const event = addon.ObjectEvent
	trigger := func(parent int64) entity.PathThereRequest {
		return entity.PathThereRequest{UserID: "x", Child: entity.PathChildTrigger, ParentID: parent, ChildID: 51}
	}
	step := func(parent, child int64) entity.PathThereRequest {
		return entity.PathThereRequest{UserID: "x", Child: entity.PathChildStep, ParentID: parent, ChildID: child}
	}
	whole := entity.PathThereRequest{UserID: "x", Object: event, ObjectID: 50, Child: entity.PathChildTrigger, ParentID: 50, ChildID: 51}
	with := func(f func(*entity.PathThereRequest)) entity.PathThereRequest {
		r := whole
		f(&r)
		return r
	}
	for name, tc := range map[string]struct {
		r       entity.PathThereRequest
		gone    bool
		missing error
		want    error
		asked   []string
	}{
		"nothing named":          {r: entity.PathThereRequest{UserID: "x"}, missing: down},
		"there":                  {r: whole, asked: []string{"object", "trigger"}},
		"not there":              {r: whole, gone: true, want: entity.ErrNotFound, asked: []string{"object"}},
		"not looked up":          {r: whole, missing: down, want: down, asked: []string{"object"}},
		"read already":           {r: with(func(r *entity.PathThereRequest) { r.LookedUp, r.Child = true, entity.PathChildNone }), gone: true},
		"an add-on's route":      {r: with(func(r *entity.PathThereRequest) { r.AddOnRoute = true }), gone: true},
		"the event's trigger":    {r: trigger(50), asked: []string{"trigger"}},
		"another's trigger":      {r: trigger(52), want: entity.ErrNotFound, asked: []string{"trigger"}},
		"a trigger not read":     {r: trigger(50), missing: down, want: down, asked: []string{"trigger"}},
		"the workflow's step":    {r: step(50, 61), asked: []string{"steps"}},
		"no step of it":          {r: step(50, 62), want: entity.ErrNotFound, asked: []string{"steps"}},
		"another's step":         {r: step(63, 61), want: entity.ErrNotFound, asked: []string{"steps"}},
		"steps that do not read": {r: step(50, 61), missing: down, want: down, asked: []string{"steps"}},
	} {
		o := &objects{gone: tc.gone, missing: tc.missing}
		if err := PathThere(t.Context(), o, tc.r); !errors.Is(err, tc.want) || !slices.Equal(o.asked, tc.asked) {
			t.Errorf("%s: %v asking %v, want %v asking %v", name, err, o.asked, tc.want, tc.asked)
		}
	}
}
