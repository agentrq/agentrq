// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"context"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/internal/handler/api"
)

// Extension is the projects and issues routes, and an event's issues on its
// page.
func Extension(projects project.Controller, issues issue.Controller) api.Extension {
	return api.Extension{
		Routes: Routes(projects, issues),
		EventIssues: func(ctx context.Context, userID, eventID int64) (any, error) {
			rows, err := issues.ListEventIssues(ctx, userID, eventID)
			if err != nil {
				return nil, err
			}
			return projectmapper.FromEventIssueEntitiesToViews(rows), nil
		},
	}
}
