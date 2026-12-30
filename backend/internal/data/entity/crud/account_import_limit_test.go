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
		{16 * mb, 128 * mb, ""},
		{13 * mb, 65 * mb, ""},
		{37 * mb, 135 * mb, "to 37 or more"},
		{20 * mb, 135 * mb, "to 34 or more"},
		{16*mb + 1, 1, "is larger than 16 MB, which is as much as a server takes unless its admin has raised it: ask the admin of the new server to set AGENTRQ_ACCOUNT_IMPORT_MAX_MB to 17 or more"},
		{1, 128*mb + 1, "unpacks to more than 128 MB, which is as much as a server takes unless its admin has raised it: ask the admin of the new server to set AGENTRQ_ACCOUNT_IMPORT_MAX_MB to 33 or more"},
		{256 * mb, 1024 * mb, "to 256 or more"},
		{1, 1024*mb + 1, "larger than any server takes"},
	} {
		if got := AccountImportTooLarge(tc.size, tc.unpacked); (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%d and %d: %q, want %q", tc.size, tc.unpacked, got, tc.want)
		}
	}
	t.Cleanup(func() { AccountImportMaxMB = DefaultAccountImportMaxMB })
	for set, unpacked := range map[int]int{DefaultAccountImportMaxMB: 128, 1: 8, 4: 32, 20: 128, 32: 128, 33: 132, 256: 1024} {
		AccountImportMaxMB = set
		if AccountImportMaxUpload() != set*mb || AccountImportMaxUnpacked() != unpacked*mb {
			t.Errorf("at %d MB a server takes %d and %d", set, AccountImportMaxUpload(), AccountImportMaxUnpacked())
		}
	}
}
