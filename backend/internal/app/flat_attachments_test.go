// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"os"
	"strings"
	"testing"
)

// A server that cannot check its older files against their accounts does not
// start.
func TestNewRefusesOlderAttachmentsItCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any folder")
	}
	cfg := testConfig(t)
	dir := cfg.Storage.StorageDir
	// Writable, so all else is made there, but not listable.
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := New(cfg); err == nil || !strings.HasPrefix(err.Error(), "check the older attachments") {
		t.Errorf("err = %v", err)
	}
}
