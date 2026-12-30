// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"slices"
	"testing"
)

func TestAccountImportFilesInWords(t *testing.T) {
	if n := (AccountImportFiles{Fetch: 2, Hosts: []AccountImportFileHost{{Name: "a.example", Files: 2, Allowed: true}}}); !slices.Equal(n.From(), []string{"a.example"}) || len(n.Left()) != 0 {
		t.Errorf("all fetched: from %q, left %q", n.From(), n.Left())
	}
	n := AccountImportFiles{Hosts: []AccountImportFileHost{{Name: "a.example", Files: 1}, {Name: "b.example", Files: 3}}, OtherHosts: 2, NoLink: 1, TooMany: 4}
	want := []string{
		"1 file at a.example, which this server may not fetch files from",
		"3 files at b.example, which this server may not fetch files from",
		"2 files at other hosts, which this server may not fetch files from",
		"To get the files at these hosts, ask the people who run this server to allow them. Then import this file once more: only what is missing comes in",
		"1 file without a link this server can follow: download it from the old server",
		"4 files more than the 20000 this server fetches for one import: download them from the old server",
	}
	if got := n.Left(); !slices.Equal(got, want) || n.From() != nil {
		t.Errorf("left %q", got)
	}
}
