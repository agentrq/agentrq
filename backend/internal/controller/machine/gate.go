// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// A server sends a machine nothing it has not found allowed within checkedFor,
// whichever server took the account's removal. What it was already writing may
// finish, within writeWait.
const (
	checkedFor   = time.Second
	checkTimeout = 5 * time.Second
)

// errNotChecked is a machine it could not be asked about: nothing was sent.
const errNotChecked err = "machine: could not be checked"

// gated is a session's connection as the registry hands it out: every send is
// checked, however long ago the connection was taken from it.
type gated struct {
	Conn
	session *Session
	ready   atomic.Bool
}

// Send checks everything but two things: what ends something, an agent or a
// terminal's stream, which a held machine is sent too, as nothing else would
// end it; and a new token, stored as sent by the check made just before.
func (g *gated) Send(f wire.Frame) error {
	// Even a stop sent to a held machine must wait for registration.
	if !g.ready.Load() {
		return ErrNotConnected
	}
	if unchecked(f) {
		return g.Conn.Send(f)
	}
	if err := g.session.maySend(); err != nil {
		return err
	}
	return g.Conn.Send(f)
}

func unchecked(f wire.Frame) bool {
	if f.Type != wire.TypeControl {
		return false
	}
	c, err := wire.ParseControl(f)
	return err == nil && (c.Op == wire.OpKillSession || c.Op == wire.OpDetach || c.Op == wire.OpRenewToken)
}

// Ping is the connection's, where it has one.
func (g *gated) Ping() {
	if p, ok := g.Conn.(interface{ Ping() }); ok {
		p.Ping()
	}
}

// maySend asks whether the machine is one to send to, and again once the last
// answer is checkedFor old, counted from when it was asked. Not knowing is not
// sending, and a failure answers those who waited behind it too.
func (s *Session) maySend() error {
	s.checking.Lock()
	defer s.checking.Unlock()
	if time.Since(s.checked) < checkedFor && !s.registry.isHeld(s.Identity.MachineID) {
		return s.checkErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	holds, asked := s.Holds(), time.Now()
	held, err := s.auth.Held(ctx, s.Identity)
	if errors.Is(err, ErrUnknownToken) {
		s.HoldStale()
		s.checked, s.checkErr = time.Time{}, nil
		return ErrNotConnected
	}
	if Revoked(err) {
		// Nothing more is taken from it either: the notice may be lost.
		_ = s.conn.Close()
		s.checked, s.checkErr = time.Time{}, nil
		return ErrNotConnected
	}
	if err != nil {
		// From now, or a read that timed out is made again by each in turn.
		s.checked, s.checkErr = time.Now(), fmt.Errorf("%w: %w", errNotChecked, err)
		return s.checkErr
	}
	if !s.SetHeld(held, holds) {
		s.checked, s.checkErr = time.Time{}, nil
		return ErrNotConnected
	}
	s.checked, s.checkErr = asked, nil
	return nil
}
