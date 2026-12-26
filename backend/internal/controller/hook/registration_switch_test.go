// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// turnedOffMeanwhile turns a registration off right after it is read: what
// another request does while this one is still working.
type turnedOffMeanwhile struct{ Repository }

func (r turnedOffMeanwhile) GetHookRegistration(ctx context.Context, id, userID int64) (model.HookRegistration, error) {
	reg, err := r.Repository.GetHookRegistration(ctx, id, userID)
	if err == nil {
		off := reg
		off.Enabled = false
		_, err = r.Repository.UpdateHookRegistration(ctx, off, "Enabled")
	}
	return reg, err
}

func TestUpdatingARegistrationDoesNotTurnItBackOn(t *testing.T) {
	ctx := context.Background()
	f := regSetup(t, false)
	reg := f.create(t)
	c := f.c.(*controller)
	stored := c.repo
	c.repo = turnedOffMeanwhile{stored}

	for name, req := range map[string]entity.HookRegistrationRequest{
		"a rename":     {Name: ptr("renamed")},
		"new routes":   {Routes: map[string]int64{"push": pushed}},
		"new settings": {Inputs: map[string]any{"branches": []any{"dev"}}},
	} {
		on := mustGet(t, f, reg.ID)
		on.Enabled = true
		if _, err := stored.UpdateHookRegistration(ctx, on, "Enabled"); err != nil {
			t.Fatal(err)
		}
		got, err := c.UpdateRegistration(ctx, user, reg.ID, req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The answer is the registration as stored, not as first read.
		if got.Enabled {
			t.Errorf("%s answered that it is on", name)
		}
		if mustGet(t, f, reg.ID).Enabled {
			t.Errorf("%s turned it back on", name)
		}
	}
}
