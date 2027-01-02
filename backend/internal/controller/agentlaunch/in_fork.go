// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// CheckInFork refuses what LaunchInFork would, before the fork of parentID it
// is for is made. IDs are base62.
func (l *Launcher) CheckInFork(ctx context.Context, userID, parentID string, s entity.SessionView) error {
	rq := requestOf(userID, s)
	rq.WorkspaceID, rq.checkFork = parentID, true
	_, err := l.launch(ctx, rq, nil, nil)
	return err
}

// LaunchInFork starts the agent of s in a fork, on the machine s runs on and
// with what s was launched with.
func (l *Launcher) LaunchInFork(ctx context.Context, userID, forkID string, s entity.SessionView) (*entity.CreateSessionResponse, error) {
	rq := requestOf(userID, s)
	rq.WorkspaceID = forkID
	return l.Launch(ctx, rq)
}
