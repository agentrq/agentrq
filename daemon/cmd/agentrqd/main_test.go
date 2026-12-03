// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"testing"
)

// TestMain runs the tests as if from a terminal, whatever started them: under
// a service manager, serve would read the login shell of whoever runs them,
// which can take seconds and changes what the agents it starts are given.
func TestMain(m *testing.M) {
	for _, k := range []string{"INVOCATION_ID", "NOTIFY_SOCKET", "XPC_SERVICE_NAME"} {
		_ = os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
