// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestAPreviewSaysItsVersionWithoutANameOnlyWhereItHasOne(t *testing.T) {
	without := &entity.MailingPreview{Subject: "Hi", Text: "t", HTML: "h"}
	for want, p := range map[string]entity.MailingPreview{
		`{"subject":"Hi","text":"t","html":"h"}`: *without,
		`{"subject":"Hi Ada","text":"","html":"","withoutName":{"subject":"Hi","text":"t","html":"h"},"name":"Ada"}`: {Subject: "Hi Ada", Name: "Ada", WithoutName: without},
	} {
		if got := string(FromMailingPreviewEntityToHTTPResponse(p)); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
