// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// ClosedAccount is a closed account's notice, on the signed-in user.
type ClosedAccount struct {
	Message string   `json:"message"`
	Pages   []string `json:"pages"`
}

// ClosedAccountError is the body a closed account is refused with.
type ClosedAccountError struct {
	Error ClosedAccountRefusal `json:"error"`
}

// ClosedAccountRefusal is why, and the page that says what to do.
type ClosedAccountRefusal struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Page    string `json:"page"`
	Reason  string `json:"reason"`
}
