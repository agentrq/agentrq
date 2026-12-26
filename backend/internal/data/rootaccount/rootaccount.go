// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package rootaccount names the server's root account, for every layer. It
// imports nothing of the server's.
package rootaccount

import "strings"

const (
	// ID is root's account id, on every server. A generated id is far
	// larger, so no other account ever has it.
	ID int64 = 1
	// Email is the address root's row has; no email is sent to it.
	Email = "root@agentrq.local"
	// Name is what root is called where it has no row to say so.
	Name = "Root Administrator"
)

// IsEmail is whether email is root's address, however it is written.
func IsEmail(email string) bool { return strings.EqualFold(strings.TrimSpace(email), Email) }
