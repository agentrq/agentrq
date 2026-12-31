// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import (
	"bytes"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestTheCommandSaysWhatItSees(t *testing.T) {
	on := entity.Maintenance{Phase: entity.MaintenanceOn}
	for want, s := range map[string]entity.MaintenanceStatus{
		"Tables with no guard: a, b.":         {Maintenance: on, Unguarded: []string{"a", "b"}},
		"servers still finish what they were": {Maintenance: entity.Maintenance{Phase: entity.MaintenanceClosing}},
	} {
		var out bytes.Buffer
		if describe(&out, s); !strings.Contains(out.String(), want) {
			t.Errorf("%q, want %q", out.String(), want)
		}
	}
}
