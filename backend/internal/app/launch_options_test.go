// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
)

// The launch is read once it is built, never as a typed nil before.
func TestLaunchOptions(t *testing.T) {
	var l *agentlaunch.Launcher
	opts := launchOptions(&l)
	if opts() != nil {
		t.Error("no launch yet: want nil")
	}
	l = &agentlaunch.Launcher{}
	if opts() != l {
		t.Error("want the launch once built")
	}
}
