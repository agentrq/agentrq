// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	// ErrNoConnections is KillSession's answer on a server holding no daemon sockets.
	ErrNoConnections err = "machine connections are not available on this server"
	// ErrUnreachable is KillSession's answer when the kill could not be sent.
	ErrUnreachable err = "could not reach that machine"
	// ErrStopped is an interrupt for an agent that has ended.
	ErrStopped err = "that agent has stopped"
	// ErrCannotInterrupt is a daemon too old to type Esc for anyone.
	ErrCannotInterrupt err = "the agentrqd on that machine cannot interrupt an agent; update it"
	// ErrStopUnanswered is a daemon that did not say whether the agent ended.
	ErrStopUnanswered err = "the machine did not say whether the agent stopped, so it may still be running"
)

// stopTimeout covers agentrqd's wait for the agent to leave, its wait after
// killing it, and the answer's way back.
const stopTimeout = 20 * time.Second

// maxStopReason is how much of a daemon's reason is shown.
const maxStopReason = 200

// StillRunningError is a stop the daemon could not carry out.
type StillRunningError struct{ Why string }

func (e *StillRunningError) Error() string {
	return "the agent could not be stopped and is still running: " + e.Why
}

// KillSession asks the daemon holding a session to kill it. It returns once
// the request is on its way, not once the agent is dead: the daemon reports
// that on the session row. r may be nil.
func KillSession(r *Registry, machineID int64, sessionID string) error {
	if r == nil {
		return ErrNoConnections
	}
	if _, err := r.Get(machineID); err != nil {
		return err
	}
	if err := r.Send(machineID, killFrame(monoflake.IDFromBase62(sessionID).Int64())); err != nil {
		zlog.Error().Err(err).Str("session", sessionID).Msg("[session] could not reach the machine")
		return ErrUnreachable
	}
	return nil
}

// Interrupt asks the daemon holding a session to type Esc into its terminal. r
// may be nil.
func Interrupt(r *Registry, machineID int64, sessionID, status string) error {
	if SessionTerminal(status) {
		return ErrStopped
	}
	if r == nil {
		return ErrNoConnections
	}
	if _, err := r.Get(machineID); err != nil {
		return err
	}
	if !r.HasCapability(machineID, wire.CapabilityInterrupt) {
		return ErrCannotInterrupt
	}
	// Cannot fail: a plain struct in a control message with its op.
	body, _ := json.Marshal(wire.InterruptSession{SessionID: uint64(monoflake.IDFromBase62(sessionID).Int64())})
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpInterruptSession, Body: body})
	if err := r.Send(machineID, frame); err != nil {
		zlog.Error().Err(err).Str("session", sessionID).Msg("[session] could not reach the machine")
		return ErrUnreachable
	}
	return nil
}

// Stop stops a session and answers once the daemon says its agent has ended,
// with a *StillRunningError when it could not end it. A daemon older than
// that answer is only asked, as by KillSession. r may be nil.
func Stop(ctx context.Context, r *Registry, machineID int64, sessionID string) error {
	if r == nil {
		return ErrNoConnections
	}
	if !r.HasCapability(machineID, wire.CapabilityStopResult) {
		return KillSession(r, machineID, sessionID)
	}
	ctx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	reply, err := r.Ask(ctx, machineID, killControl(monoflake.IDFromBase62(sessionID).Int64()), stopTimeout)
	switch {
	case errors.Is(err, ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return ErrStopUnanswered
	case err != nil:
		zlog.Error().Err(err).Str("session", sessionID).Msg("[session] could not reach the machine")
		return ErrUnreachable
	}
	var res wire.StopResult
	if reply.Op != wire.OpStopResult || json.Unmarshal(reply.Body, &res) != nil {
		return ErrStopUnanswered
	}
	if res.Error == "" {
		return nil
	}
	// The daemon's words, shown to a person: kept short and on one line.
	why := []rune(strings.Join(strings.FieldsFunc(res.Error, unicode.IsControl), " "))
	why = why[:min(len(why), maxStopReason)]
	zlog.Warn().Int64("machine_id", machineID).Str("session", sessionID).Str("reason", string(why)).
		Msg("[session] the machine could not stop an agent")
	return &StillRunningError{Why: string(why)}
}

// StopSession asks a daemon to kill one of its sessions, through send, which
// writes to the socket it is on, and says whether it was asked.
func StopSession(machineID, sessionID int64, send func(wire.Frame) error) bool {
	if err := send(killFrame(sessionID)); err != nil {
		zlog.Warn().Err(err).Int64("machine_id", machineID).Msg("[machine] could not stop a session; asked again at the next heartbeat")
		return false
	}
	return true
}

func killControl(sessionID int64) wire.Control {
	// Cannot fail: a plain struct.
	body, _ := json.Marshal(wire.KillSession{SessionID: uint64(sessionID)})
	return wire.Control{Op: wire.OpKillSession, Body: body}
}

func killFrame(sessionID int64) wire.Frame {
	// Cannot fail: a control message with its op.
	frame, _ := wire.ControlFrame(killControl(sessionID))
	return frame
}

// dropDelay is how long a machine keeps its socket once told to stop its
// agents: closing it at once can lose what was sent.
const dropDelay = 5 * time.Second

// StopAll stops what runs on a deleted account's machines, then closes their
// sockets. Agentrqd keeps its agents through a lost connection, so closing
// alone would leave them running with nobody able to stop them. A machine
// that is offline cannot be told. r may be nil.
func StopAll(r *Registry, sessions []model.MachineSession, machineIDs []int64) {
	if r == nil {
		return
	}
	for _, s := range sessions {
		_ = KillSession(r, s.MachineID, monoflake.ID(s.ID).String())
	}
	time.AfterFunc(dropDelay, func() {
		defer recovery.Log("[machine] dropping a connection")
		for _, id := range machineIDs {
			r.Drop(id)
		}
	})
}
