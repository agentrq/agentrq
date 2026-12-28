// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strings"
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

// The supervisor's short list reads it beside the agent's state, and a page
// reads which tasks are the quiet agent's.
func TestNoAnswerReachesTheAgentStateAndItsTasks(t *testing.T) {
	since := time.Now()
	v := fromEntityWorkspaceToView(entity.Workspace{ID: 7, NoAnswerTaskIDs: []int64{5}, Agent: &entity.AgentState{NoAnswerSince: &since}}, "")
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"noAnswerTaskIds":["` + monoflake.ID(5).String() + `"]`, `"noAnswerSince":`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("%s not in %s", want, body)
		}
	}
}
