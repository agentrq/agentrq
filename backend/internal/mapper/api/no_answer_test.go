// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestAWorkspaceViewNamesTheAgentThatDoesNotAnswer(t *testing.T) {
	since := time.Now()
	v := fromEntityWorkspaceToView(entity.Workspace{ID: 7, NoAnswerSince: &since, NoAnswerSessionID: 9}, "")
	if v.NoAnswerSince != &since || v.NoAnswerSessionID != monoflake.ID(9).String() {
		t.Errorf("view = %v %q", v.NoAnswerSince, v.NoAnswerSessionID)
	}
	if v := fromEntityWorkspaceToView(entity.Workspace{ID: 7}, ""); v.NoAnswerSessionID != "" {
		t.Errorf("a session of nobody: %q", v.NoAnswerSessionID)
	}
}
