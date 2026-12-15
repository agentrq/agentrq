// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

type err string

func (e err) Error() string { return string(e) }

// effortErr is a type of its own, so ErrEffortSetNotDelivered stays a
// different error from the mode's and the model's of the same text.
type effortErr string

func (e effortErr) Error() string { return string(e) }

// modelErr is a type of its own, so ErrModelSetNotDelivered stays a
// different error from the mode's and the effort's of the same text.
type modelErr string

func (e modelErr) Error() string { return string(e) }
