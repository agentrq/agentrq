// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestMailingMappers(t *testing.T) {
	at, later := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	row := model.Mailing{ID: 1, AdminID: 2, Kind: "terms", Subject: "s", Body: "b", StartedAt: &at, StoppedAt: &later, Recipients: 9}
	got := FromMailingCountsModelsToEntities([]model.MailingCounts{{Mailing: row, Sent: 1, Open: 2, Sending: 5, Failed: 3, Unsure: 4}, {Mailing: model.Mailing{ID: 5}}})
	want := []entity.Mailing{{ID: 1, Kind: "terms", Subject: "s", StartedAt: at, StoppedAt: later, Recipients: 9, Sent: 1, Open: 2, Sending: 5, Failed: 3, Unsure: 4}, {ID: 5}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	text := entity.MailingText{Kind: "terms", Subject: "s", Body: "b"}
	if got := FromMailingModelToTextEntity(row); got != text {
		t.Errorf("%+v", got)
	}
	if got := FromMailingTextEntityToDraftModel(1, 2, text); got != (model.Mailing{ID: 1, AdminID: 2, Kind: "terms", Subject: "s", Body: "b"}) {
		t.Errorf("%+v", got)
	}
	claim := model.MailingClaim{MailingID: 1, UserID: 2, Tries: 3, Held: 4}
	if FromMailingClaimModelToEntity(nil) != nil {
		t.Error("a claim of nothing")
	}
	if got := FromMailingClaimEntityToModel(*FromMailingClaimModelToEntity(&claim)); got != claim {
		t.Errorf("%+v", got)
	}
	for state, want := range map[entity.EmailState]string{
		entity.EmailOpen: model.DeliveryOpen, entity.EmailSent: model.DeliverySent,
		entity.EmailFailed: model.DeliveryFailed, entity.EmailUnsure: model.DeliveryUnsure,
	} {
		if got := FromEmailStateEntityToModel(state); got != want {
			t.Errorf("state %d: %q", state, got)
		}
	}
}
