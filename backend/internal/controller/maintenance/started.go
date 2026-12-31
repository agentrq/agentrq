// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// UntilStarted is c, which for what is asked of this server lasts until started
// is closed: until its add-ons listen. They would never hear of what happens
// before.
func UntilStarted(c Controller, started <-chan struct{}) Controller {
	return &untilStarted{c, started}
}

type untilStarted struct {
	Controller
	started <-chan struct{}
}

func (u *untilStarted) pending() bool {
	select {
	case <-u.started:
		return false
	default:
		return true
	}
}

func (u *untilStarted) Now() entity.Maintenance {
	m := u.Controller.Now()
	if u.pending() {
		m.Phase = entity.MaintenanceOn
	}
	return m
}

func (u *untilStarted) Admit() (leave func(), ok bool) {
	if u.pending() {
		return nil, false
	}
	return u.Controller.Admit()
}

func (u *untilStarted) Begin(ctx context.Context) (end func(), ok bool) {
	select {
	case <-u.started:
		return u.Controller.Begin(ctx)
	case <-ctx.Done():
		return nil, false
	}
}

func (u *untilStarted) Wait(ctx context.Context) {
	u.Controller.Wait(ctx)
	select {
	case <-u.started:
	case <-ctx.Done():
	}
}
