// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import "testing"

// A link saved under a moved prefix reads at the server's; any other link,
// a sibling bucket's or another namespace's included, is left as it is.
func TestStoredLink(t *testing.T) {
	t.Cleanup(func() { MoveStoredLinks() })
	const old = "https://s3.example/b/artifacts/w-00000000001/00000000002/00000000003"

	if got := StoredLink(old); got != old {
		t.Fatalf("moved with nothing set: %q", got)
	}

	MoveStoredLinks(
		LinkMove{From: "https://s3.example/b/artifacts/", To: "https://app.example/storage/artifacts/"},
		LinkMove{From: "https://b.s3.amazonaws.com/avatars", To: "https://app.example/storage/avatars"},
		LinkMove{From: "", To: "https://app.example/storage/pano"},
	)
	for in, want := range map[string]string{
		old: "https://app.example/storage/artifacts/w-00000000001/00000000002/00000000003",
		"https://b.s3.amazonaws.com/avatars/u-1/a.png": "https://app.example/storage/avatars/u-1/a.png",
		"https://s3.example/b/skills/u-1/skill-2/3":    "https://s3.example/b/skills/u-1/skill-2/3",
		"https://s3.example/b2/artifacts/x":            "https://s3.example/b2/artifacts/x",
		"https://app.example/storage/artifacts/x":      "https://app.example/storage/artifacts/x",
		"": "",
	} {
		if got := StoredLink(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}

	// In JSON, only a string that starts with a moved prefix moves.
	raw := `{"url":"https://s3.example/b/artifacts/k","posterUrl":"https://b.s3.amazonaws.com/avatars/p.png","text":"see https://s3.example/b/artifacts/k"}`
	want := `{"url":"https://app.example/storage/artifacts/k","posterUrl":"https://app.example/storage/avatars/p.png","text":"see https://s3.example/b/artifacts/k"}`
	if got := string(StoredLinksIn([]byte(raw))); got != want {
		t.Errorf("json: %s", got)
	}

	// A move with a side missing, or both the same, is no move.
	for _, m := range []LinkMove{{From: "https://s3.example/b/artifacts", To: ""}, {From: "https://h/x/", To: "https://h/x"}} {
		MoveStoredLinks(m)
		if got := StoredLink(old); got != old {
			t.Errorf("%+v: moved to %q", m, got)
		}
		if got := string(StoredLinksIn([]byte(raw))); got != raw {
			t.Errorf("%+v: json moved to %s", m, got)
		}
	}
}
