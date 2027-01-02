// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/daemon/wire"
)

// Authenticator turns a presented machine token into the machine it belongs
// to, or refuses.
//
// An interface so the socket's rules can be tested without a database.
type Authenticator interface {
	// AuthenticateMachine resolves a bearer token. It returns ErrUnknownToken
	// for a token nobody holds and ErrMachineDisabled for a machine that has
	// been turned off — the caller tells the daemon apart only in the second
	// case, because "your machine was disabled" is actionable and "no such
	// token" must not confirm anything to whoever presented it. Any other
	// error is a token that could not be checked.
	AuthenticateMachine(ctx context.Context, token string) (Identity, error)
	// Connect records where a daemon connects from, and says whether the
	// connection is held until the account's person confirms the machine.
	Connect(ctx context.Context, id Identity, instanceID string) (held bool, err error)
	// Held asks that again of a connection that is open.
	Held(ctx context.Context, id Identity) (bool, error)
	// Contest records that one socket took a machine from another.
	Contest(ctx context.Context, machineID int64) error
	// Touch records a heartbeat and which instance holds the socket.
	Touch(ctx context.Context, id Identity, held bool, at time.Time, instanceID string) error
	// Release clears the pairing, but only if it is still the one of the
	// connection this instance made at since.
	Release(ctx context.Context, machineID int64, instanceID string, since time.Time) error
}

// Identity is the machine behind a token.
type Identity struct {
	MachineID int64
	UserID    int64
	// FormerUserID is the account the machine came from; 0 for none.
	FormerUserID int64
	// NamesFormer is whether its daemon still says that one.
	NamesFormer bool
	// From is the address the daemon connects from.
	From string
	// TokenHash is of the token it came in with.
	TokenHash string
	// Since is when this connection was made, set by [NewSession].
	Since time.Time
}

// Errors from authenticating a socket.
const (
	ErrUnknownToken    err = "machine: unknown token"
	ErrMachineDisabled err = "machine: disabled"
	ErrNoToken         err = "machine: no token presented"
	ErrHeaderMismatch  err = "machine: header does not match the token"
)

// BearerToken pulls the token out of an Authorization header.
func BearerToken(header string) (string, error) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", ErrNoToken
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return "", ErrNoToken
	}
	return token, nil
}

// CheckIdentityHeaders compares the self-declared headers against the identity
// the token actually resolved to.
//
// Identity comes from the token and never from a header. The headers are there
// for routing and correlation, and stating them a second time turns a
// redundancy into a detection signal: there is no legitimate reason for a
// mismatch, so one is worth refusing and recording rather than shrugging at.
//
// Empty headers are accepted. An older daemon that predates them is not an
// attacker, and refusing it would make adding a header a breaking change.
func CheckIdentityHeaders(id Identity, machineHeader, userHeader string, decode func(string) int64) error {
	if machineHeader != "" && decode(machineHeader) != id.MachineID {
		return fmt.Errorf("%w: machine id", ErrHeaderMismatch)
	}
	// A machine that came from another account names one it was in before, maybe
	// not the last, until it is told.
	if userHeader != "" && id.FormerUserID == 0 && decode(userHeader) != id.UserID {
		return fmt.Errorf("%w: user id", ErrHeaderMismatch)
	}
	return nil
}

// HeartbeatInterval is how often a daemon is expected to speak.
//
// Well under OnlineThreshold, so a machine has to miss several beats before it
// is called offline.
const HeartbeatInterval = 30 * time.Second

// Session is one daemon's connection, from the backend's side.
//
// It owns the socket for the life of the connection: the registry holds it,
// the reader loop drives it, and closing it is what revocation does.
type Session struct {
	Identity Identity
	conn     Conn

	registry *Registry
	auth     Authenticator
	gone     func(machineID int64)

	closeOnce sync.Once
	tokenSent atomic.Pointer[string]
	notKept   atomic.Bool
	held      atomic.Bool

	// holding orders the answers to whether it is held, and heldHere counts
	// those that held it.
	holding  sync.Mutex
	heldHere uint64

	// checked is when maySend last asked of a machine it found one to send to,
	// or last failed to ask, with checkErr.
	checking sync.Mutex
	checked  time.Time
	checkErr error

	accepted       atomic.Bool
	terminalFrames rate
}

// Accept tells a daemon that waits to hear it that its machine is one to send
// to, once a connection.
func (s *Session) Accept() error {
	if !s.HasCapability(wire.CapabilityAwaitsAccept) || s.accepted.Swap(true) {
		return nil
	}
	// Cannot fail: a control message with its op and no body.
	f, _ := wire.ControlFrame(wire.Control{Op: wire.OpAccepted})
	if err := s.Send(f); err != nil {
		s.accepted.Store(false)
		return err
	}
	return nil
}

// Held is a connection nothing is sent to, and whose daemon is not listened to,
// until the account's person confirms the machine.
func (s *Session) Held() bool { return s.held.Load() }

// Holds is how often a connection was held, by its account and by itself.
type Holds struct{ account, here uint64 }

// Holds is read before asking whether the connection is held, and given to
// SetHeld with the answer.
func (s *Session) Holds() Holds {
	s.holding.Lock()
	defer s.holding.Unlock()
	h := Holds{here: s.heldHere}
	if s.registry != nil {
		h.account = s.registry.Holds(s.Identity.UserID)
	}
	return h
}

// SetHeld records it, where senders look too, and reports whether the machine
// is let in. It is not by an answer older than one that held it.
func (s *Session) SetHeld(held bool, holds Holds) bool {
	was := s.held.Load()
	letIn := s.setHeld(held, holds)
	if held && !was {
		s.sayHeld()
	}
	return letIn
}

// HoldStale holds a connection whose token was replaced on another: it ends,
// and no page is told that the machine waits.
func (s *Session) HoldStale() { s.setHeld(true, Holds{}) }

func (s *Session) setHeld(held bool, holds Holds) bool {
	s.holding.Lock()
	defer s.holding.Unlock()
	if held {
		s.heldHere++
	} else if s.heldHere != holds.here {
		return false
	}
	if s.registry != nil && !s.registry.Hold(s.Identity.MachineID, s.conn, held, holds.account) {
		return false
	}
	s.held.Store(held)
	return !held
}

// sayHeld tells whoever wants to know that the connection became held.
func (s *Session) sayHeld() {
	if s.registry != nil && s.registry.OnHeld != nil && s.registry.current(s.Identity.MachineID, s.conn) {
		s.registry.OnHeld(s.Identity)
	}
}

// TokenSent is a connection already sent a new token: it connects again with
// that one, and another made meanwhile would end it.
func (s *Session) TokenSent() bool { return s.tokenSent.Load() != nil }

// SentTokenHash is of the token sent on this connection, "" with none.
func (s *Session) SentTokenHash() string {
	if h := s.tokenSent.Load(); h != nil {
		return *h
	}
	return ""
}

// MarkTokenSent records that token was sent.
func (s *Session) MarkTokenSent(token string) {
	hash := HashSecret(token)
	s.notKept.Store(false)
	s.tokenSent.Store(&hash)
}

// ForgetTokenSent lets the connection be sent one again: its daemon could not
// store the last.
func (s *Session) ForgetTokenSent() {
	s.tokenSent.Store(nil)
	s.notKept.Store(false)
}

// TokenNotKept is a daemon that said, once, that it could not store the token
// it was sent, which was not taken back yet.
func (s *Session) TokenNotKept() bool { return s.notKept.Load() }

// MarkTokenNotKept records that it said so.
func (s *Session) MarkTokenNotKept() { s.notKept.Store(true) }

// NewSession registers a freshly authenticated daemon.
//
// Any connection it displaces is closed **after** the registry lock is
// released, which is why Add hands it back rather than closing it itself.
func NewSession(ctx context.Context, r *Registry, auth Authenticator, id Identity, c Conn) (*Session, error) {
	// As a database keeps it, so a release finds its own.
	id.Since = time.Now().UTC().Truncate(time.Microsecond)
	s := &Session{Identity: id, registry: r, auth: auth}
	gate := &gated{Conn: c, session: s}
	s.conn = gate

	// Asked before it is registered: a held connection is never one to send to.
	holds, asked := r.Holds(id.UserID), time.Now()
	// The row may be written though something after it failed. Taken back, or
	// it names a server with no socket.
	fail := func(err error) (*Session, error) {
		release := auth.Release(context.WithoutCancel(ctx), id.MachineID, r.InstanceID(), id.Since)
		return nil, fmt.Errorf("machine: record connection: %w", errors.Join(err, release))
	}
	held, err := auth.Connect(ctx, id, r.InstanceID())
	if err != nil {
		return fail(err)
	}
	s.held.Store(held)
	if !held {
		s.checked = asked
	}

	// Register for revocation before the final check, but keep senders out until it passes.
	if displaced := r.add(id.MachineID, id.UserID, s.conn, true, holds); displaced != nil {
		// The daemon reconnected while we still held a socket we thought was
		// live. The old one is almost always a dead TCP connection nobody has
		// noticed; closing it here is what stops it lingering.
		_ = displaced.Close()
		if err := auth.Contest(ctx, id.MachineID); err != nil {
			r.Remove(id.MachineID, s.conn)
			return fail(err)
		}
	}

	if err := s.touch(ctx, held); err != nil {
		// Registered but unrecorded: another instance would not find us. Undo
		// rather than serve a machine nothing can route to.
		r.Remove(id.MachineID, s.conn)
		return fail(err)
	}
	gate.ready.Store(true)
	if held {
		s.sayHeld()
	} else {
		r.Hold(id.MachineID, s.conn, false, holds)
	}
	return s, nil
}

// Revoked is whether err says that a connection's machine may no longer be
// here: removed, disabled or on an old token. Any other error is a question
// that could not be asked, which ends no connection: a database away for a
// moment would otherwise disconnect every machine.
func Revoked(err error) bool {
	return errors.Is(err, ErrUnknownToken) || errors.Is(err, ErrMachineDisabled) || errors.Is(err, dataerr.ErrNotFound)
}

// Heartbeat records that the daemon is still there, and asks again whether it
// is one to send to: a client says nothing but its pongs if it likes.
func (s *Session) Heartbeat(ctx context.Context) error {
	holds := s.Holds()
	held, heldErr := s.auth.Held(ctx, s.Identity)
	if errors.Is(heldErr, ErrUnknownToken) {
		// Its token was renewed on another connection: this one ends, and is
		// not recorded as there.
		s.HoldStale()
	}
	if Revoked(heldErr) {
		return errors.Join(heldErr, s.conn.Close())
	}
	if heldErr == nil {
		s.SetHeld(held, holds)
	}
	// Its row may have gone or been disabled since the question.
	touchErr := s.touch(ctx, s.Held())
	if Revoked(touchErr) {
		touchErr = errors.Join(touchErr, s.conn.Close())
	}
	return errors.Join(heldErr, touchErr)
}

// touch records that this connection was heard from. Not one displaced here:
// the row would name a closed connection over the one that replaced it.
func (s *Session) touch(ctx context.Context, held bool) error {
	if !s.registry.current(s.Identity.MachineID, s.conn) {
		return ErrNotConnected
	}
	return s.auth.Touch(ctx, s.Identity, held, time.Now(), s.registry.InstanceID())
}

// Send writes a frame to this daemon.
func (s *Session) Send(f wire.Frame) error { return s.conn.Send(f) }

// HasCapability reports whether this daemon's hello listed capability.
func (s *Session) HasCapability(capability string) bool {
	return s.registry != nil && s.registry.HasCapability(s.Identity.MachineID, capability)
}

// SetCapabilities records what this daemon's hello said it can do.
func (s *Session) SetCapabilities(caps []string) {
	if s.registry != nil {
		s.registry.SetCapabilities(s.Identity.MachineID, s.conn, caps)
	}
}

// Close ends the connection and clears the pairing.
//
// Idempotent, because it is called from the reader loop ending, from a
// deferred cleanup, and from revocation — all three can happen at once.
//
// The pairing is cleared **conditionally**: if the daemon has already
// reconnected elsewhere, another instance owns the pairing now and clearing it
// would unroute a live machine.
func (s *Session) Close(ctx context.Context) error {
	var err error
	s.closeOnce.Do(func() {
		// Only if we are still the holder. A reconnect to this same instance
		// will have replaced the entry, and removing it would strand the new
		// connection.
		removed := s.registry.Remove(s.Identity.MachineID, s.conn)
		closeErr := s.conn.Close()

		var releaseErr error
		if removed && s.gone != nil {
			s.gone(s.Identity.MachineID)
		}
		if removed {
			releaseErr = s.auth.Release(ctx, s.Identity.MachineID, s.registry.InstanceID(), s.Identity.Since)
		}
		err = errors.Join(closeErr, releaseErr)
	})
	return err
}
