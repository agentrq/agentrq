// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromRegionEntitiesToViews(t *testing.T) {
	for want, es := range map[string][]entity.Region{
		`[]`: nil,
		`[{"id":"us","name":"States","appUrl":"https://us.test"}]`: {{ID: "us", Name: "States"}},
	} {
		if got, _ := json.Marshal(FromRegionEntitiesToViews(es, func(id string) string { return "https://" + id + ".test" })); string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
