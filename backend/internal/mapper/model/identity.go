// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// FromAddOnIdentityToIdentity is who an add-on answered a session stands for.
func FromAddOnIdentityToIdentity(id addon.Identity) auth.Identity {
	return auth.Identity{
		PersonID: monoflake.ID(id.UserID).String(), OrganizationID: id.OrganizationID, OrganizationName: id.OrganizationName,
		Email: id.Email, Name: id.Name, Picture: id.Picture,
	}
}

// FromIdentityToAddOnIdentity is who a session stands for, as an add-on is
// told.
func FromIdentityToAddOnIdentity(id auth.Identity) addon.Identity {
	return addon.Identity{
		UserID: monoflake.IDFromBase62(id.PersonID).Int64(), AccountID: monoflake.IDFromBase62(id.Account).Int64(),
		OrganizationID: id.OrganizationID, OrganizationName: id.OrganizationName,
		Email: id.Email, Name: id.Name, Picture: id.Picture,
	}
}

// FromUserEntityToIdentity is who the account userID is, as read into u.
func FromUserEntityToIdentity(userID int64, u entity.User) auth.Identity {
	return auth.Identity{PersonID: monoflake.ID(userID).String(), Email: u.Email, Name: u.Name, Picture: u.Picture}
}

// FromUserModelToIdentity is who the account userID is, as read into u.
func FromUserModelToIdentity(userID int64, u model.User) auth.Identity {
	return auth.Identity{PersonID: monoflake.ID(userID).String(), Email: u.Email, Name: u.Name, Picture: u.Picture}
}

// FromUserModelsToNames is the name and picture of each account of users,
// under its id, and nothing else of it.
func FromUserModelsToNames(users []model.User) map[int64]entity.User {
	named := make(map[int64]entity.User, len(users))
	for _, u := range users {
		named[u.ID] = entity.User{Name: u.Name, Picture: u.Picture}
	}
	return named
}
