// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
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

// gated is a session's connection as the registry hands it out: every send is
// checked, however long ago the connection was taken from it.
type gated struct {
	Conn
	session *Session
}

func (g *gated) Send(f wire.Frame) error {
	if err := g.session.maySend(); err != nil {
		return err
	}
	return g.Conn.Send(f)
}

// sendEnding is Send for what ends something, which a held machine is sent too.
func (g *gated) sendEnding(f wire.Frame) error { return g.Conn.Send(f) }

// Ping is the connection's, where it has one.
func (g *gated) Ping() {
	if p, ok := g.Conn.(interface{ Ping() }); ok {
		p.Ping()
	}
}

// maySend asks whether the machine is one to send to, and again once the last
// answer is checkedFor old. Not knowing is not sending.
func (s *Session) maySend() error {
	s.checking.Lock()
	defer s.checking.Unlock()
	if time.Since(s.checked) < checkedFor && !s.registry.isHeld(s.Identity.MachineID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	holds := s.Holds()
	held, err := s.auth.Held(ctx, s.Identity)
	if errors.Is(err, ErrUnknownToken) {
		held, err = true, nil
	}
	if err != nil {
		return err
	}
	s.SetHeld(held, holds)
	if held {
		s.checked = time.Time{}
		return ErrNotConnected
	}
	s.checked = time.Now()
	return nil
}
