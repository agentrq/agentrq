// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// EmailState is what became of one email of a mailing.
type EmailState int

const (
	// EmailOpen waits to be sent, or to be tried again.
	EmailOpen EmailState = iota
	EmailSent
	EmailFailed
	// EmailUnsure may or may not have gone out, and is not sent again.
	EmailUnsure
)

// The kinds of service email: what every account is written to about.
const (
	MailingTerms    = "terms"
	MailingSecurity = "security"
	// MailingChange is a change of the service a person must know of.
	MailingChange = "change"
)

// UnsubscribeState is what the page of an unsubscribe link says.
type UnsubscribeState int

const (
	// UnsubscribeAsk asks whether to unsubscribe.
	UnsubscribeAsk UnsubscribeState = iota
	UnsubscribeDone
	UnsubscribeFailed
	UnsubscribeBadLink
	// UnsubscribeTestLink is the link of a test email, which is nobody's.
	UnsubscribeTestLink
)

// MailingNews is news of new features: only to those who said yes to it.
const MailingNews = "news"

type (
	// MailingText is what an admin writes.
	MailingText struct {
		Kind    string
		Subject string
		Body    string
	}

	// MailingPreview is the email as it goes out.
	MailingPreview struct {
		Subject string
		Text    string
		HTML    string
		// WithoutName is it for an account without a name, nil for a text that
		// has no name in it. Name is the asking admin's, "" for none.
		WithoutName *MailingPreview
		Name        string
	}

	// TestMailingRequest sends a mailing to the asking admin alone. To is used
	// only for an admin with no address of their own.
	TestMailingRequest struct {
		AdminID int64
		To      string
		Mail    MailingText
	}

	// TestedMailing is a test that went out: ID starts sending the same text
	// to every account, Recipients of them. WithoutName of them have no name to
	// put in, nil for a text that has none in it.
	TestedMailing struct {
		ID          int64
		SentTo      string
		Recipients  int64
		WithoutName *int64
	}

	// Mailing is a started mailing and how its emails stand.
	Mailing struct {
		ID         int64
		Kind       string
		Subject    string
		StartedAt  time.Time
		StoppedAt  time.Time
		Recipients int64
		// Open wait to be sent, Sending are on their way, Unsure may or may not have gone out and are
		// not sent again.
		Sent, Open, Sending, Failed, Unsure int64
	}

	// MailingOverview is the admin page of the mailings.
	MailingOverview struct {
		// SetUp is false where no mail server is set.
		SetUp       bool
		TestAddress string
		// Recipients is how many accounts a service email started now would
		// go to, NewsRecipients how many a news one would.
		Recipients     int64
		NewsRecipients int64
		// NewsToAll is whether those are all who have not said no, in place of
		// those who said yes.
		NewsToAll bool
		// NewsLacks is why no news can be started, "" for nothing.
		NewsLacks string
		PerMinute int
		Mailings  []Mailing
	}

	// MailingClaim is an email this instance is to send now.
	MailingClaim struct {
		MailingID, UserID int64
		Tries, Held       int
	}

	// MailingError is why a mailing was refused, to show the admin.
	MailingError struct{ Message string }
)

func (e *MailingError) Error() string { return e.Message }
