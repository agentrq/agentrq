// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// ServerVersion is the build the server runs, as its log's service.version.
type ServerVersion struct {
	Version string `json:"version"`
}
