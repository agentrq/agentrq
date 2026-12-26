// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"encoding/json"
	"time"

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
)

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

// StopSession asks a daemon to kill one of its sessions, through send, which
// writes to the socket it is on, and says whether it was asked.
func StopSession(machineID, sessionID int64, send func(wire.Frame) error) bool {
	if err := send(killFrame(sessionID)); err != nil {
		zlog.Warn().Err(err).Int64("machine_id", machineID).Msg("[machine] could not stop a session; asked again at the next heartbeat")
		return false
	}
	return true
}

func killFrame(sessionID int64) wire.Frame {
	// Neither can fail: a plain struct, and a control message with its op.
	body, _ := json.Marshal(wire.KillSession{SessionID: uint64(sessionID)})
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpKillSession, Body: body})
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
