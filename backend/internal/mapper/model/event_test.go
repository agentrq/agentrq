// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestFromEventModelToEventEntity(t *testing.T) {
	got := FromEventModelToEventEntity(model.Event{ID: 10, CreatedAt: at, UpdatedAt: at.Add(1), UserID: 9, Name: "n", PayloadGuidelines: "g"})
	want := entity.Event{ID: 10, CreatedAt: at, UpdatedAt: at.Add(1), UserID: 9, Name: "n", PayloadGuidelines: "g"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the event came out as %+v, want %+v", got, want)
	}
}

func TestFromEventTriggerModelToEventTriggerEntity(t *testing.T) {
	got := FromEventTriggerModelToEventTriggerEntity(model.EventTrigger{ID: 30, CreatedAt: at, UpdatedAt: at.Add(1), EventID: 10, WorkspaceID: 20,
		UserID: 9, Title: "t", Body: "b", Assignee: "human", CronSchedule: "@daily", AllowAllCommands: true, EmitEventID: 11, TargetKind: "box", TargetID: 7})
	want := entity.EventTrigger{ID: 30, CreatedAt: at, UpdatedAt: at.Add(1), EventID: 10, WorkspaceID: 20,
		UserID: 9, Title: "t", Body: "b", Assignee: "human", CronSchedule: "@daily", AllowAllCommands: true, EmitEventID: 11, TargetKind: "box", TargetID: 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the trigger came out as %+v, want %+v", got, want)
	}
}
