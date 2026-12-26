// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon_test

import (
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

// An add-on may store these names, so each keeps its meaning.
func TestObjectTypes(t *testing.T) {
	want := []addon.ObjectType{"workspace", "machine", "pano", "skill", "event", "workflow", "hook", "hookRegistration"}
	if got := addon.ObjectTypes(); !slices.Equal(got, want) {
		t.Errorf("ObjectTypes = %v, want %v", got, want)
	}
}
