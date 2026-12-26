// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// CheckKeyLost refuses to start a server without a key of its own on values
// that need one: its key no longer reaches it. A stored config says so itself
// by not opening. A server from before v0.16.0 has none, and would store it
// under the built-in key beside values only its own key opens.
func CheckKeyLost(ctx context.Context, values sealed.Repository) error {
	if stored, err := values.Holds(ctx); err != nil || stored {
		return err
	}
	c := &controller{keys: security.Keys{Current: security.BuiltInKey}, columns: CoreColumns()}
	var w walk
	err := values.Read(ctx, func(tx sealed.Tx) error {
		w = walk{}
		return c.each(tx, &w, false)
	})
	if err != nil {
		return err
	}
	opened := 0
	for _, t := range w.tables {
		opened += t.Current
	}
	// One value alone may be damaged: the key is lost when it opens nothing.
	if opened == 0 && len(w.unreadable) > 0 {
		return ErrKeyLost
	}
	return nil
}
