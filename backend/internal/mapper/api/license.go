// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

// FromLicenseStateToHTTPResponse renders the license's state for the admin,
// with the number of accounts where the key in force limits them.
func FromLicenseStateToHTTPResponse(s license.State, seats entity.LicenseSeats) []byte {
	out := view.LicenseStatus{
		Edition: string(s.Edition), SetupRequired: s.Edition == license.Unset,
		Status: string(s.Status), Reason: s.Reason, Locked: s.Locked,
	}
	// The seats and the state are read apart, so a key saved between the two
	// may limit only one of them.
	if seats.Max > 0 && s.Key != nil && s.Key.Limits.MaxUsers > 0 {
		out.Accounts = &seats.Accounts
	}
	if !s.Locked && !s.GraceEnds.IsZero() {
		t := s.GraceEnds.UTC()
		out.LocksAt = &t
	}
	if k := s.Key; k != nil {
		out.Key = &view.LicenseKey{
			Type: k.Type, ServerName: k.ServerName, Subject: k.Subject, AddOns: append([]string{}, k.AddOns...),
			MaxUsers: k.Limits.MaxUsers, MaxRunningAgentsPerUser: k.Limits.MaxRunningAgentsPerUser,
		}
		if !k.ExpiresAt.IsZero() {
			t := k.ExpiresAt.UTC()
			out.Key.ExpiresAt = &t
		}
	}
	b, _ := json.Marshal(out)
	return b
}
