// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// Secret is one of an account's named values, never with its value.
type Secret struct {
	ID        int64
	Name      string
	UsedBy    []SecretUse
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SecretUse is a thing that reads a secret by name: today a hook
// registration, by one of its inputs.
type SecretUse struct {
	Kind string
	ID   int64
	Name string
}

// SecretUseHookRegistration is a hook registration's input.
const SecretUseHookRegistration = "hookRegistration"

// SecretRequest is an agent's open request for a secret, as the page the
// link opens shows it.
type SecretRequest struct {
	ID            int64
	Name          string
	Message       string
	WorkspaceID   int64
	TaskID        int64
	ElicitationID string
	ExpiresAt     time.Time
	// Exists is a secret of that name already kept, whose value saving
	// replaces; UsedBy is what reads it.
	Exists bool
	UsedBy []SecretUse
}

// SecretAsk is what an agent's question for a secret needs.
type SecretAsk struct {
	UserID        int64
	WorkspaceID   int64
	TaskID        int64
	Name          string
	Message       string
	ElicitationID string
	ExpiresAt     time.Time
}

// SecretErrorKind says why a secret was refused.
type SecretErrorKind uint8

const (
	// SecretInvalid is a name or value that cannot be kept.
	SecretInvalid SecretErrorKind = iota + 1
	// SecretConflict is a name the account already has.
	SecretConflict
	// SecretLimit is an account at the most secrets it may keep.
	SecretLimit
)

// SecretError is a secret refused, with a message for the person.
type SecretError struct {
	Kind    SecretErrorKind
	Message string
}

func (e *SecretError) Error() string { return e.Message }
