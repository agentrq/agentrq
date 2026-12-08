// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build commercial

package main

// The commercial edition: built with -tags commercial, and the only file
// outside backend/commercial/ that imports it.

import (
	"github.com/agentrq/agentrq/backend/commercial"
	"github.com/agentrq/agentrq/backend/internal/extension"
)

func init() {
	commercial.Register(extension.Default())
}
