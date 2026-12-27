// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package recovery keeps a panic in one request or one run from ending the
// server. It is for work that can be given up on its own: where a panic may
// leave state half changed that others act on, such as which accounts this
// instance serves, stopping is better, and nothing recovers there. The test
// here fails on a new goroutine that says neither.
package recovery

import (
	"fmt"
	"runtime/debug"

	"github.com/getsentry/sentry-go"
	zlog "github.com/rs/zerolog/log"

	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

type err string

func (e err) Error() string { return string(e) }

// ErrPanicked is the error of work a panic cut short. Whoever asked for it
// reads it, so it names nothing of the server's.
const ErrPanicked err = "the server failed while doing this; it may have been done only in part, so check before trying again"

// Log, deferred itself, ends a panic here with one error line holding the
// stack, then runs then: what gives up the work, such as closing its
// connection. what names the work.
func Log(what string, then ...func()) {
	if v := recover(); v != nil {
		Report(what, v)
		for _, f := range then {
			f()
		}
	}
}

// Into is Log for a function that returns an error: a panic in it makes that
// error ErrPanicked, so half-done work is not taken for finished.
func Into(into *error, what string) {
	if v := recover(); v != nil {
		Report(what, v)
		*into = ErrPanicked
	}
}

// Go runs f on a goroutine of its own, under Log.
func Go(what string, f func()) {
	go func() {
		defer Log(what)
		f()
	}()
}

// Write is Report without Sentry, for a panic Sentry has already been told of.
func Write(what string, v any) {
	zlog.Error().Str("in", what).Str("panic", svclog.Scrub(fmt.Sprint(v))).Bytes("stack", debug.Stack()).Msg("recovered from a panic")
}

// Report writes the error line of v, a panic recovered elsewhere. Call it
// while that panic is being recovered, for the stack to be its own.
func Report(what string, v any) {
	Write(what, v)
	// Does nothing unless Sentry is set up.
	sentry.CurrentHub().Clone().Recover(v)
}
