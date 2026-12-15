// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"image/png"
	"os"
	"testing"
)

// TestLogoIsFullBleed keeps the logo every MCP server advertises opaque to its
// corners. Clients such as Claude round an icon themselves, on a white tile, so
// a logo with rounded, transparent corners shows white wedges in them.
func TestLogoIsFullBleed(t *testing.T) {
	f, err := os.Open("../../../../frontend/public/agentrq.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != 512 || b.Dy() != 512 {
		t.Errorf("logo is %dx%d, advertised as 512x512", b.Dx(), b.Dy())
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				t.Fatalf("logo pixel (%d,%d) is not opaque: alpha %d", x, y, a>>8)
			}
		}
	}
}
