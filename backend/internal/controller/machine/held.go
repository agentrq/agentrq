// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import "time"

// ContestedFor is how long after one socket took a machine from another the
// machine is not taken to be the one that was there when somebody left.
const ContestedFor = 2 * time.Minute

// ConfirmedFor is how long the yes of the account's person stands for the
// address it was given for, whoever else connects: a copy that keeps
// connecting would otherwise end it before the machine is back.
const ConfirmedFor = 5 * time.Minute

// Standing is what a machine's row says of its token: the account's number it
// was made under, and the number it may be renewed for, from that address.
type Standing struct {
	TokenNumber int64
	RenewNumber int64
	RenewFrom   string
}

// Held reports whether a connection from from is one the server neither sends
// to nor listens to until the account's person confirms it: somebody left the
// account since the machine's token was made, and it was not let renew by
// itself from that address. number is the account's.
func Held(m Standing, number int64, from string) bool {
	return number > 0 && m.TokenNumber < number && (m.RenewNumber != number || m.RenewFrom != from)
}

// Stale reports whether a socket came in with a token its machine no longer
// has: renewed since on another connection. An identity not made from a token
// names none.
func Stale(tokenHash, current, next string) bool {
	return tokenHash != "" && tokenHash != current && tokenHash != next
}

// Contested reports whether two sockets have presented a machine's token since
// ContestedFor before now.
func Contested(at *time.Time, now time.Time) bool {
	return at != nil && now.Sub(*at) < ContestedFor
}
