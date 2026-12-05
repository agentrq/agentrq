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

func TestFromSessionActivityEntitiesToSessionActivityModels(t *testing.T) {
	resets := at.Add(5)
	got := FromSessionActivityEntitiesToSessionActivityModels([]entity.SessionActivity{
		{SessionID: 1, LastOutputAt: at, UsageLimited: true, UsageResetsAt: &resets},
		{SessionID: 2},
	})
	want := []model.SessionActivity{
		{SessionID: 1, LastOutputAt: at, UsageLimited: true, UsageResetsAt: &resets},
		{SessionID: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the heartbeat came out as %+v, want %+v", got, want)
	}
}
