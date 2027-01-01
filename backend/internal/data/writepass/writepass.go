// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package writepass carries down to the database whose write a context is, so
// maintenance mode can let an admin's through, refuse a request's and hold a
// job's. It imports nothing of ours, so every layer can read it.
package writepass

import (
	"context"
	"sync/atomic"
)

type key int

const (
	ownerKey key = iota
	roundsKey
)

type owner int

const (
	admin owner = iota + 1
	server
)

// running is a request, until it is over.
type running struct{ over atomic.Bool }

// Rounds holds the work a server does on its own while maintenance lasts.
type Rounds interface {
	// Begin waits until work may start, and is false once ctx or the server
	// ends first. end says the work is done.
	Begin(ctx context.Context) (end func(), ok bool)
}

// WithAdmin marks what an admin asked for: written in maintenance too.
func WithAdmin(ctx context.Context) context.Context { return context.WithValue(ctx, ownerKey, admin) }

// WithRequest marks a request of anybody else's: refused in maintenance,
// where a job, which carries no mark, waits. After over, what the request left
// running is a job: nobody is there to be told, and to send it again.
func WithRequest(ctx context.Context) (marked context.Context, over func()) {
	r := &running{}
	return context.WithValue(ctx, ownerKey, r), func() { r.over.Store(true) }
}

// WithServer marks the writes a cluster's servers keep each other alive by,
// in tables maintenance leaves open.
func WithServer(ctx context.Context) context.Context { return context.WithValue(ctx, ownerKey, server) }

// Admin is whether ctx is an admin's.
func Admin(ctx context.Context) bool { return ctx.Value(ownerKey) == admin }

// Request is whether ctx is a request of anybody else's, still running.
func Request(ctx context.Context) bool {
	r, ok := ctx.Value(ownerKey).(*running)
	return ok && !r.over.Load()
}

// Server is whether ctx is the cluster's own.
func Server(ctx context.Context) bool { return ctx.Value(ownerKey) == server }

// Copy gives to the mark from carries, for a context built afresh.
func Copy(to, from context.Context) context.Context {
	if o := from.Value(ownerKey); o != nil {
		return context.WithValue(to, ownerKey, o)
	}
	return to
}

// WithRounds has the jobs run under ctx ask r before each round of work.
func WithRounds(ctx context.Context, r Rounds) context.Context {
	return context.WithValue(ctx, roundsKey, r)
}

// Begin starts a round of a job's work, as Rounds.Begin does; with no Rounds
// in ctx it starts at once.
func Begin(ctx context.Context) (end func(), ok bool) {
	if r, held := ctx.Value(roundsKey).(Rounds); held {
		return r.Begin(ctx)
	}
	return func() {}, true
}
