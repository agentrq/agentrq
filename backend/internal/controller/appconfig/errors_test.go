// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import "testing"

func TestAnErrorReadsAsItsText(t *testing.T) {
	if got := errNotJSONObject.Error(); got != "not a JSON object" {
		t.Fatalf("errNotJSONObject.Error() = %q", got)
	}
}
