// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

// ErrWorkspaceRefused is what Issue returns for a workspace the person may no
// longer grant.
const ErrWorkspaceRefused err = "you no longer have access to that workspace"

// ErrAccountUnnamed is an account with no address to name it by.
const ErrAccountUnnamed err = "the account has no address to show"

type err string

func (e err) Error() string { return string(e) }
