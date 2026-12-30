// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"strings"
	"testing"
)

func TestAccountImportTooLarge(t *testing.T) {
	const mb = 1 << 20
	for _, tc := range []struct {
		size, unpacked int
		want           string
	}{
		{32 * mb, 128 * mb, ""},
		{37 * mb, 135 * mb, "to 37 or more"},
		{20 * mb, 135 * mb, "to 34 or more"},
		{32*mb + 1, 1, "to 33 or more"},
		{1, 128*mb + 1, "to 33 or more"},
		{256 * mb, 1024 * mb, "to 256 or more"},
		{1, 1024*mb + 1, "larger than any server takes"},
	} {
		if got := AccountImportTooLarge(tc.size, tc.unpacked); (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%d and %d: %q, want %q", tc.size, tc.unpacked, got, tc.want)
		}
	}
	if AccountImportMaxUpload() != 32*mb || AccountImportMaxUnpacked() != 128*mb {
		t.Errorf("a server takes %d and %d", AccountImportMaxUpload(), AccountImportMaxUnpacked())
	}
}
