// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package cleanup

import (
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicCleaningUpIsRecovered(t *testing.T) {
	recoverytest.Want(t, "cleanup: deleting old attachments", func() {
		// Nothing the cleanup reads can be made to panic, so its first log
		// line does. Run puts the logger back.
		var done bool
		zlog.Logger = zlog.Logger.Hook(zerolog.HookFunc(func(*zerolog.Event, zerolog.Level, string) {
			if !done {
				done = true
				panic("boom")
			}
		}))
		(&service{}).daily(t.Context())
	})
}
