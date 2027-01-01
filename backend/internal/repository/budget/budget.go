// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package budget marks a context whose time limit is planned. It is a package
// of its own because both backend/addon and dbconn need it, and dbconn
// imports the other.
package budget

import (
	"context"
	"errors"
	"time"
)

type err string

func (e err) Error() string { return string(e) }

// errUp is why a context from With ended, if its time was up.
const errUp err = "the time planned for it is up"

// With is ctx with a limit of d that is planned: whoever sets it goes on with
// what was read by then.
func With(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, d, errUp)
}

// Stopped is whether cause is how a database driver says that the limit With
// set is what ended ctx. It is not when an earlier deadline of the context
// around it did, or one set within it. A query may also fail by itself just
// before the limit: its error is no timeout.
func Stopped(ctx context.Context, cause error) bool {
	var timed interface{ Timeout() bool }
	return errors.Is(context.Cause(ctx), errUp) && errors.As(cause, &timed) && timed.Timeout()
}
