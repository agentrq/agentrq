// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// MailingNews is the kind of Mailing that is news of new features: it goes to
// those who said yes, where every other kind goes to every account.
const MailingNews = "news"

// NewsSettings is the group of account settings that says whether an account
// is sent news. Its stored object holds NewsWanted where the person said yes,
// NewsRefused where they said no, and neither, or is not there, where they
// never chose.
const (
	NewsSettings = "email_settings"
	NewsWanted   = `"news":"on"`
	NewsRefused  = `"news":"off"`
)

// Mailing is an email an admin writes to the accounts. Until it is started
// it is a draft, saved once its test has gone to the admin.
type Mailing struct {
	ID        int64  `gorm:"primaryKey;autoIncrement:false"`
	AdminID   int64  `gorm:"not null"`
	Kind      string `gorm:"type:varchar(16);not null"`
	Subject   string `gorm:"type:text;not null"`
	Body      string `gorm:"type:text;not null"`
	CreatedAt time.Time
	StartedAt *time.Time `gorm:"index"`
	StoppedAt *time.Time
	// Recipients is how many accounts it was started for.
	Recipients int64 `gorm:"not null"`
	// DoneAt is when nothing was left to send: it is not asked for again.
	DoneAt *time.Time
}

// TableName names the table with a leading underscore, as the server's own.
func (Mailing) TableName() string { return "_app_mailings" }

// The states of a MailingDelivery. A sending one is claimed: it is never
// claimed again, so one whose outcome was never written stays unclear.
const (
	DeliveryOpen    = "open"
	DeliverySending = "sending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
	DeliveryUnsure  = "unsure"
)

// MailingDelivery is a mailing's email to one account. It holds no address:
// that is read from the account as the email goes out.
type MailingDelivery struct {
	MailingID int64  `gorm:"primaryKey;autoIncrement:false;index:idx_app_mailing_deliveries_state,priority:2"`
	UserID    int64  `gorm:"primaryKey;autoIncrement:false;index:idx_app_mailing_deliveries_user;index:idx_app_mailing_deliveries_state,priority:4"`
	State     string `gorm:"type:varchar(8);not null;index:idx_app_mailing_deliveries_state,priority:1"`
	// Tries counts the times it was refused for a while.
	Tries int `gorm:"not null"`
	// Held counts the times the mail server refused the sender rather than it.
	Held int `gorm:"not null"`
	// NotBefore and ClaimedAt are the database's time, in microseconds.
	// The state index ends in the order claims are made in.
	NotBefore int64 `gorm:"not null;index:idx_app_mailing_deliveries_state,priority:3"`
	ClaimedAt int64 `gorm:"not null"`
}

// TableName names the table.
func (MailingDelivery) TableName() string { return "_app_mailing_deliveries" }

// MailingPace is the one row that paces the sending of every instance.
type MailingPace struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	PerMinute int   `gorm:"not null"`
	// NextAt is when the next email may go, the database's time in
	// microseconds.
	NextAt int64 `gorm:"not null"`
}

// TableName names the table.
func (MailingPace) TableName() string { return "_app_mailing_pace" }

// MailingCounts is a mailing and how its emails stand.
type MailingCounts struct {
	Mailing
	Sent, Open, Sending, Failed, Unsure int64
}

// MailingClaim is a delivery claimed to be sent now.
type MailingClaim struct {
	MailingID, UserID int64
	Tries, Held       int
}
