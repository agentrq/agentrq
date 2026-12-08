// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package commercial is the commercial edition of the server.
//
// It is the only package that code outside backend/commercial/ may import,
// and only the server's tagged entry file (cmd/server/commercial.go) does: the
// open-source binary never links it. The feature code lives under
// commercial/internal/, which Go lets nothing outside this folder import.
package commercial

import (
	"github.com/agentrq/agentrq/backend/commercial/internal/projects"
	"github.com/agentrq/agentrq/backend/internal/extension"
)

// Edition is the commercial edition's name.
const Edition = "commercial"

// Register adds the commercial edition to the core server's registry.
func Register(r *extension.Registry) {
	r.Register(projects.Edition(Edition))
}
