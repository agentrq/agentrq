// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"slices"
	"testing"
)

// The names are stored by add-ons, so they never change.
func TestObjectTypes(t *testing.T) {
	want := []ObjectType{"workspace", "machine", "pano", "skill", "event", "workflow", "hook", "hookRegistration"}
	if got := ObjectTypes(); !slices.Equal(got, want) {
		t.Errorf("object types = %q, want %q", got, want)
	}
}
