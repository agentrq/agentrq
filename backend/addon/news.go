// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"

	"gorm.io/gorm"
)

// News is an add-on's part in who gets the admin's emails about what is new: it
// writes to the same people, who choose once for both. Each account's choice is
// the server's setting, which the person sees.
type News struct {
	// Everybody has news go to everybody who has not said no, where without it
	// only who said yes gets any. The settings page then says so. It is read
	// as the server starts.
	Everybody bool
	// Sender is who news is from, such as a company and its postal address, in
	// one line at its end. Everybody needs it: these people never asked.
	Sender string
	// Lacks is why no news may be sent yet, such as a setting that is missing,
	// said to the admin; empty for nothing. Other emails still go.
	Lacks string
	// Refused are those of people, at most 500, who said no to the add-on, as
	// with a link of its own: no news goes to them, whatever the server knows.
	// It is asked again as each email goes out. It reads through db alone,
	// which may be a transaction.
	Refused func(db *gorm.DB, people []User) ([]int64, error)
	// Chose hears what a person chose, in their settings or, byLink, with the
	// link of a news email, before the server saves it: an error refuses the
	// choice. It may hear the same one again.
	Chose func(ctx context.Context, person User, on, byLink bool) error
}
