// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"testing"
	"time"
)

// A redirect is kept to the end of the slot its link was signed in, never
// so late that the link it leads to has under a slot left.
func TestRedirectCacheFor(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 20, 0, 0, time.UTC)
	link := func(expires string) string {
		return "https://b.s3.amazonaws.com/artifacts/k?X-Amz-Date=20260102T101500Z&X-Amz-Expires=" + expires + "&X-Amz-Signature=s"
	}
	// Signed at 10:15, read at 10:20.
	for _, tc := range []struct {
		link string
		want time.Duration
	}{
		{link("3600"), 10 * time.Minute}, // to the slot's end, 10:30
		{link("1500"), 5 * time.Minute},  // expires 10:40: kept to a slot before, 10:25
		{link("1200"), 0},                // expires 10:35: a slot before is now
		{link("60"), 0},                  // long expired
		{link("x"), 0},
		{"https://b.s3.amazonaws.com/k?X-Amz-Date=bad&X-Amz-Expires=60", 0},
		{"%zz", 0},
	} {
		if got := RedirectCacheFor(tc.link, at); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.link, got, tc.want)
		}
	}
}
