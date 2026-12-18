// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromAgentSignInEntityToHTTPResponse is how an agent signs in on a machine,
// as the page reads it; ways is never null.
func FromAgentSignInEntityToHTTPResponse(e *entity.AgentSignIn) []byte {
	out := view.AgentSignIn{Ways: []view.AgentSignInWay{}}
	if e != nil {
		out.Agent = e.Agent
		for _, w := range e.Ways {
			out.Ways = append(out.Ways, view.AgentSignInWay{
				ID: w.ID, Kind: w.Kind, Name: w.Name, KeyLabel: w.KeyLabel, KeyLink: w.KeyLink, Saved: w.Saved,
			})
		}
	}
	body, _ := json.Marshal(out)
	return body
}
