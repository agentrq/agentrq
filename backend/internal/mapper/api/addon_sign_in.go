// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// FromAddOnPersonToFindOrCreateUserRequestEntity asks for the account of a
// person an add-on signs in.
func FromAddOnPersonToFindOrCreateUserRequestEntity(p addon.Person) entity.FindOrCreateUserRequest {
	return entity.FindOrCreateUserRequest{Email: p.Email, Name: p.Name, Picture: p.Picture, SignUpRegion: p.SignUpRegion}
}

// FromUserEntityToAddOnUser is an account as an add-on is told of it.
func FromUserEntityToAddOnUser(u entity.User) addon.User {
	return addon.User{ID: u.ID, Name: u.Name, Email: u.Email, Picture: u.Picture}
}
