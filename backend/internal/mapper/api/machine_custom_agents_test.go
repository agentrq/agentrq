// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"reflect"
	"testing"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/daemon/wire"
)

func TestFromCustomAgentWiresToMachineCustomAgentViews(t *testing.T) {
	if got := FromCustomAgentWiresToMachineCustomAgentViews(nil); got == nil || len(got) != 0 {
		t.Errorf("none = %#v, want an empty list", got)
	}
	got := FromCustomAgentWiresToMachineCustomAgentViews([]wire.CustomAgent{{ID: "bub", Name: "Bub", Command: []string{"/opt/bub", "--acp"}}})
	want := []view.MachineCustomAgent{{ID: "bub", Name: "Bub", Command: []string{"/opt/bub", "--acp"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
