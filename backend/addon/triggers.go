// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"sync"

	"gorm.io/gorm"
)

// TriggerTarget lets an event trigger make the add-on's work, in place of a
// task in a workspace: such a trigger names Kind and one of the add-on's
// ids. It takes no assignee, schedule, command rule or event to emit, which
// only a task has.
type TriggerTarget struct {
	// Kind names the target, as a trigger's targetKind gives it: lower case
	// letters, such as project. No two add-ons have the same.
	Kind string
	// Check refuses a trigger before it is saved; its error is the answer.
	Check func(ctx context.Context, t Trigger) error
	// Fire makes the trigger's work, as its event fires, with the title and
	// body filled in from the event. The agent that published it is answered
	// only once Fire returns, so it waits on nothing outside the server; ctx
	// ends after some seconds.
	Fire func(ctx context.Context, t Trigger, title, body string) error
	// Made is what an event's triggers made in the add-on, which listing
	// the event's tasks adds under Key; nil lists nothing.
	Made func(ctx context.Context, userID, eventID int64) (any, error)
	Key  string
}

// Trigger is an event trigger into an add-on's target.
type Trigger struct {
	ID      int64
	UserID  int64
	EventID int64
	// TargetID is the add-on's id the trigger names.
	TargetID int64
	Title    string
	Body     string
}

// TriggersTable is the table the server keeps every event trigger in. An
// add-on whose target goes deletes the triggers into it in the same
// transaction, rows whose target_kind is its Kind and target_id the
// target's; the server's own sweep never deletes them.
const TriggersTable = "event_triggers"

type afterCommitKey struct{}

// afterCommit is what runs once a change commits, and the change it is in,
// if any.
type afterCommit struct {
	mu    sync.Mutex
	fns   []func(context.Context)
	done  bool
	outer *afterCommit
}

// queue adds fns to the first of a and the changes around it that is still
// open, and reports whether one was.
func (a *afterCommit) queue(fns ...func(context.Context)) bool {
	for ; a != nil; a = a.outer {
		a.mu.Lock()
		open := !a.done
		if open {
			a.fns = append(a.fns, fns...)
		}
		a.mu.Unlock()
		if open {
			return true
		}
	}
	return false
}

// AfterCommit runs f once the change tx is in commits, and never if it rolls
// back: how a hook tells of what it changed, as Hooks may not. Outside a
// change made in a context from WithAfterCommit, or once that change and
// every change around it are done, it runs f at once.
func AfterCommit(tx *gorm.DB, f func(ctx context.Context)) {
	ctx := context.Background()
	if tx != nil && tx.Statement != nil && tx.Statement.Context != nil {
		ctx = tx.Statement.Context
	}
	if a, ok := ctx.Value(afterCommitKey{}).(*afterCommit); ok && a.queue(f) {
		return
	}
	f(context.WithoutCancel(ctx))
}

// WithAfterCommit is ctx collecting what AfterCommit is given, for a change
// made in it, and done, which runs it all when err is nil and drops it
// otherwise. The server makes every change that runs Hooks in one; an
// add-on may make its own transactions in one too. Inside another change
// still open, done(nil) hands what it collected to that one, which runs it
// once it commits; a change rolled back to its savepoint drops its own.
func WithAfterCommit(ctx context.Context) (context.Context, func(err error)) {
	outer, _ := ctx.Value(afterCommitKey{}).(*afterCommit)
	a := &afterCommit{outer: outer}
	ctx = context.WithValue(ctx, afterCommitKey{}, a)
	return ctx, func(err error) {
		a.mu.Lock()
		fns := a.fns
		a.fns, a.done = nil, true
		a.mu.Unlock()
		if err != nil || outer.queue(fns...) {
			return
		}
		for _, f := range fns {
			f(context.WithoutCancel(ctx))
		}
	}
}
