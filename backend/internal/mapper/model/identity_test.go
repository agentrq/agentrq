// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

func TestIdentityMappers(t *testing.T) {
	theirs := addon.Identity{UserID: 3, OrganizationID: 7, OrganizationName: "Northwind", Email: "a@example.com", Name: "A", Picture: "p"}
	if got := FromIdentityToAddOnIdentity(FromAddOnIdentityToIdentity(theirs)); got != theirs {
		t.Errorf("there and back: %+v", got)
	}
	selected := FromIdentityToAddOnIdentity(auth.Identity{PersonID: "00000000003", Account: "00000000009"})
	if selected.UserID != 3 || selected.AccountID != 9 || FromAddOnIdentityToIdentity(selected).Account != "" {
		t.Errorf("only the session selects the account: %+v", selected)
	}
	want := auth.Identity{PersonID: "00000000003", Email: "a@example.com", Name: "A", Picture: "p"}
	if got := FromUserEntityToIdentity(3, entity.User{Email: "a@example.com", Name: "A", Picture: "p"}); got != want {
		t.Errorf("from an entity: %+v", got)
	}
	if got := FromUserModelToIdentity(3, model.User{Email: "a@example.com", Name: "A", Picture: "p"}); got != want {
		t.Errorf("from a model: %+v", got)
	}
}

func TestRecordMappers(t *testing.T) {
	at := time.Unix(100, 0)
	reset := model.AccountIDReset{OldID: 9, NewID: 1, ResetAt: at}
	if got := FromAccountIDResetModelToAddOnAccountIDReset(reset); got != (addon.AccountIDReset{OldID: 9, NewID: 1, At: at}) {
		t.Errorf("for an add-on: %+v", got)
	}
	if got := FromAccountIDResetModelToFormerAccountEntity(reset); got != (entity.FormerAccount{Former: 9, Account: 1}) {
		t.Errorf("former: %+v", got)
	}
	by := entity.SiteBrowser{UserID: 3, BrowserID: "b", ConnectionID: 5}
	if got := FromSiteBrowserEntityToSiteBrowserModel(by); got != (model.SiteBrowser{UserID: 3, BrowserID: "b", ConnectionID: 5}) {
		t.Errorf("browser: %+v", got)
	}
	got := FromStorageFlatFilesToModels([]storage.FlatFile{{ID: "a", Saved: at}})
	if len(got) != 1 || got[0] != (model.FlatFile{ID: "a", Saved: at}) {
		t.Errorf("flat files: %+v", got)
	}
}
