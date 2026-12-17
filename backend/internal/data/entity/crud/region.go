// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ErrNoAccountInRegion is a sign-in by someone with no account on this
// region's server, who did not choose to sign up in it.
const ErrNoAccountInRegion err = "there is no account for you in this region"

type (
	// Region is one a person can choose, by the id in its host names.
	Region struct {
		ID   string
		Name string
	}

	// Regions are the regions there are, and the one this server runs in:
	// both empty without regions.
	Regions struct {
		Current string
		List    []Region
	}
)
