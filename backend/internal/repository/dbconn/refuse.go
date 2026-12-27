// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// ErrRefused is a statement refused by Refuse, never sent.
const ErrRefused err = "database: statement refused, as this server's node number lease could have expired"

// refuseCallback names Refuse's callback in each of GORM's chains.
const refuseCallback = "agentrq:refuse"

// Refuse has every statement through db, and through every session of it,
// reads included, fail with ErrRefused while refused reports true, sending
// nothing. A statement already on its way is not stopped, nor is a commit.
// Calls on the pool itself (db.DB()) are not covered, which the node lease's
// renewal and the readiness ping rely on.
func Refuse(db *gorm.DB, refused func() bool) error {
	check := func(tx *gorm.DB) {
		// A dry run sends nothing, and builds the subqueries of statements
		// that are checked themselves.
		if tx.DryRun || !refused() {
			return
		}
		// Row() hands back no row at all for a statement with an error, and
		// its caller's Scan would panic: it gets a cancelled context
		// instead, which sends nothing either.
		if rows, ok := tx.Get("rows"); ok && rows == false {
			ctx, cancel := context.WithCancel(tx.Statement.Context)
			cancel()
			tx.Statement.Context = ctx
			return
		}
		_ = tx.AddError(ErrRefused)
	}
	c := db.Callback()
	return errors.Join(
		c.Create().Before("*").Register(refuseCallback, check),
		c.Query().Before("*").Register(refuseCallback, check),
		c.Update().Before("*").Register(refuseCallback, check),
		c.Delete().Before("*").Register(refuseCallback, check),
		c.Row().Before("*").Register(refuseCallback, check),
		c.Raw().Before("*").Register(refuseCallback, check),
	)
}
