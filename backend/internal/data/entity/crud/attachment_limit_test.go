// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestARequestHasRoomForTheLargestFile(t *testing.T) {
	defer func() { AttachmentMaxMB = DefaultAttachmentMaxMB }()
	for _, mb := range []int{1, DefaultAttachmentMaxMB, MostAttachmentMaxMB} {
		AttachmentMaxMB = mb
		if room := AttachmentRequestMaxBytes() - base64.StdEncoding.EncodedLen(mb<<20); room < 1<<20 {
			t.Errorf("at %d MB, the text has %d bytes", mb, room)
		}
		if AttachmentRequestMaxBytes() < RequestMaxBytes {
			t.Errorf("at %d MB, a request may be only %d bytes", mb, AttachmentRequestMaxBytes())
		}
	}
}

func TestAttachmentTooLargeSaysTheFileAndTheLimit(t *testing.T) {
	for size, want := range map[int64]string{4<<20 + 1: `"a.pdf" is 4.1 MB, and a file may be at most 4 MB`, 10 << 20: `"a.pdf" is 10.0 MB`} {
		if got := (&AttachmentTooLargeError{Name: "a.pdf", Size: size}).Error(); !strings.HasPrefix(got, want) {
			t.Errorf("%d bytes: %s", size, got)
		}
	}
	if got := (&AttachmentTooLargeError{Size: 5 << 20}).Error(); !strings.HasPrefix(got, "the file is 5.0 MB") {
		t.Error(got)
	}
}
