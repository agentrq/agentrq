// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/claudeterminal"
)

// launchOptions reads the launch through l once it is built, and nil until
// then: a nil *Launcher in the interface would not compare as nil.
func launchOptions(l **agentlaunch.Launcher) func() claudeterminal.Options {
	return func() claudeterminal.Options {
		if *l == nil {
			return nil
		}
		return *l
	}
}
