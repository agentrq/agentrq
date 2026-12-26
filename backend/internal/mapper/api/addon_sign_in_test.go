// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestAddOnSignInMappers(t *testing.T) {
	got := FromAddOnPersonToFindOrCreateUserRequestEntity(addon.Person{Email: "a@example.com", Name: "A", Picture: "p", SignUpRegion: "eu"})
	if got != (entity.FindOrCreateUserRequest{Email: "a@example.com", Name: "A", Picture: "p", SignUpRegion: "eu"}) {
		t.Errorf("request: %+v", got)
	}
	u := FromUserEntityToAddOnUser(entity.User{ID: 3, Name: "A", Email: "a@example.com", Picture: "p"})
	if u != (addon.User{ID: 3, Name: "A", Email: "a@example.com", Picture: "p"}) {
		t.Errorf("user: %+v", u)
	}
}
