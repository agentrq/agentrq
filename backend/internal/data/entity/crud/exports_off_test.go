// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"slices"
	"testing"
)

func TestExportSwitches(t *testing.T) {
	for _, tc := range []struct {
		off           ExportSwitches
		files, addOns []string
	}{
		{ExportSwitches{}, []string{}, nil},
		{ExportSwitches{Accounts: true}, []string{"account"}, nil},
		{ExportSwitches{Teams: true}, []string{"team"}, []string{"teams"}},
		{ExportSwitches{Accounts: true, Teams: true, Projects: true}, []string{"account", "team", "project"}, []string{"teams", "projects"}},
	} {
		// Files is a JSON list, never null.
		if got := tc.off.Files(); got == nil || !slices.Equal(got, tc.files) || !slices.Equal(tc.off.AddOns(), tc.addOns) {
			t.Errorf("%+v: %q and %q", tc.off, got, tc.off.AddOns())
		}
	}
}
