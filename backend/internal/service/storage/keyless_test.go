// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"errors"
	"io/fs"
	"net/url"
	"strings"
	"testing"
)

// A removal's error names neither the key nor the disk's path to it, however
// the disk spells the path.
func TestKeyless(t *testing.T) {
	refused := errors.New("refused")
	for name, err := range map[string]error{
		"a disk":   &fs.PathError{Op: "remove", Path: `C:\srv\w-a\b\c`, Err: refused},
		"a bucket": &url.Error{Op: "Delete", URL: "https://bucket.example/w-a/b/c", Err: refused},
	} {
		got := Keyless(err, "w-a/b/c")
		if !errors.Is(got, refused) || strings.Contains(got.Error(), "w-a") {
			t.Errorf("%s: %v", name, got)
		}
	}
}
