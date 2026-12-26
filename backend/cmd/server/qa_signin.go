// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build agentrq_qa

package main

import (
	"os"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
)

// The browser checks' stand-in for a sign-in add-on and the accounts it keeps,
// for what only a person who is not root does, such as deleting their account.
// Only a QA build has it, and only where a check asks.
func init() {
	const env = "AGENTRQ_QA_SIGNIN"
	if os.Getenv(env) == "" {
		return
	}
	for _, a := range []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn()} {
		a.EnabledEnv = env
		addon.Register(a)
	}
}
