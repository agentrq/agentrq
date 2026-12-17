// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// Region is one a person can choose on the login page.
type Region struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// AppURL is the web app's there; empty when regions have no hosts, as on
	// localhost.
	AppURL string `json:"appUrl"`
}
