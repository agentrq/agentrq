// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"strings"
	"testing"
)

func TestAccountImported_HeldBack(t *testing.T) {
	for want, n := range map[string]AccountImported{
		"":                      {Tasks: 3},
		": 1 task. To have":     {HeldTasks: 1},
		": 1 task. Such an ac":  {HeldTasks: 1, HeldLeaving: true},
		": 2 Pano docs. ":       {HeldPanoDocs: 2},
		": 2 tasks and 1 Pano ": {HeldTasks: 2, HeldPanoDocs: 1},
	} {
		if got := n.HeldBack(); !strings.Contains(got, want) || (want == "") != (got == "") {
			t.Errorf("%+v says %q", n, got)
		}
	}
}
