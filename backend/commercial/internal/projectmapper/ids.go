// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package projectmapper maps projects and issues between their models,
// entities and views.
package projectmapper

import (
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/mustafaturan/monoflake"
)

func id62(id int64) string { return monoflake.ID(id).String() }

func fromTeamOwner(userID int64, name, picture string) view.TeamOwner {
	return view.TeamOwner{UserID: id62(userID), Name: name, Picture: picture}
}
