// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/daemon/internal/update"
)

// ErrOffline means a link was asked to update with no connection to the backend.
var ErrOffline = errors.New("not connected to the backend")

// ErrCannotUpdate means this build has no updater.
var ErrCannotUpdate = errors.New("this build cannot update itself")

// liveConn is a connection and its context, for as long as it is up.
type liveConn struct {
	ctx  context.Context
	conn *Conn
	// waiting is a connection the server has not said it takes the machine on.
	waiting bool
}

// accepted records that the server takes the machine on the live connection,
// and reports whether it did not before.
func (l *Link) accepted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.live == nil || !l.live.waiting {
		return false
	}
	l.live = &liveConn{ctx: l.live.ctx, conn: l.live.conn}
	return true
}

// waiting reports whether the server has yet to take the machine.
func (l *Link) waiting() bool {
	live := l.current()
	return live == nil || live.waiting
}

func (l *Link) setLive(c *liveConn) {
	l.mu.Lock()
	l.live = c
	l.mu.Unlock()
}

func (l *Link) current() *liveConn {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.live
}

// Connected reports whether the link holds a connection now.
func (l *Link) Connected() bool { return l.current() != nil }

// UpdateLocally is the panel's Update daemon, asked for on the machine by
// `agentrqd update`: version, or the newest release when empty. It returns
// only on failure.
//
// A connection is required because agents a failed handover stopped are
// started again over it, as after the panel's button.
func (l *Link) UpdateLocally(version string) error {
	live := l.current()
	if live == nil {
		return ErrOffline
	}
	if l.Updater == nil {
		return ErrCannotUpdate
	}
	feed := l.Updater.ManifestURL
	if version != "" {
		var err error
		if feed, err = update.ReleaseFeed(feed, version); err != nil {
			return err
		}
	}
	err := l.Updater.applyFrom(live.ctx, feed, version)
	l.recoverFrom(err)
	return err
}
