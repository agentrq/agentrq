// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

type (
	// MailStatus is how sending the server's email stands.
	MailStatus struct {
		// SetUp is false where no mail server is set, so none is sent.
		SetUp bool
		// FailingSince is the first failure since the last email that went
		// out, zero while they go out.
		FailingSince time.Time
		LastFailedAt time.Time
		Reason       string
		// TestAddress is where the asking admin's test email goes, "" for one
		// with no address of their own.
		TestAddress string
	}

	// SendTestEmailRequest asks for a test email. To is used only for an
	// admin with no address of their own.
	SendTestEmailRequest struct {
		AdminID int64
		To      string
	}

	// TestEmailError is why a test email did not go out, to show the admin.
	TestEmailError struct{ Message string }
)

func (e *TestEmailError) Error() string { return e.Message }
