// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"encoding/json"

	"github.com/agentrq/agentrq/daemon/wire"
)

// SessionLimitFrame tells a daemon the most agents its account may run there,
// 0 for no cap. Sent with no version check: an agentrqd too old to know the
// op ignores it and keeps its own caps.
func SessionLimitFrame(limit int) wire.Frame {
	// Neither can fail: a plain struct, and a control message with its op.
	body, _ := json.Marshal(wire.SessionLimit{Limit: limit})
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpSessionLimit, Body: body})
	return frame
}

// SendSessionLimit sends a machine's daemon its limit when this instance
// holds its socket. Another instance's daemon hears it at its next heartbeat,
// which reports the limit it has. r may be nil.
func SendSessionLimit(r *Registry, machineID int64, limit int) error {
	if r == nil {
		return ErrNoConnections
	}
	return r.Send(machineID, SessionLimitFrame(limit))
}

// AccountMovedFrame tells the daemon the account its machine is in now, by its
// base62 id.
func AccountMovedFrame(userID string) wire.Frame {
	body, _ := json.Marshal(wire.AccountMoved{UserID: userID})
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpAccountMoved, Body: body})
	return frame
}

// RenewTokenFrame hands the daemon its new token.
func RenewTokenFrame(token string) wire.Frame {
	body, _ := json.Marshal(wire.RenewToken{Token: token})
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpRenewToken, Body: body})
	return frame
}
