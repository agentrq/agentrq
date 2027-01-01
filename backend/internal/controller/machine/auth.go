// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"fmt"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
)

// Store is the slice of the repository this package needs.
//
// Narrow on purpose: it is what lets the socket's rules be tested against a
// fake rather than a database, and it documents exactly how much of the
// persistence layer a daemon connection can reach.
type Store interface {
	GetMachineByTokenHash(ctx context.Context, tokenHash string) (model.Machine, error)
	PromoteMachineToken(ctx context.Context, id int64, current, next string) (bool, error)
	GetMachine(ctx context.Context, id, userID int64) (model.Machine, error)
	AgentTokenNumber(ctx context.Context, userID int64) (int64, error)
	RecordMachineConnection(ctx context.Context, id int64, from, instanceID string, at, heardSince, confirmedSince time.Time) error
	RecordMachineContested(ctx context.Context, id int64, at time.Time) error
	TouchMachine(ctx context.Context, id int64, from string, since time.Time, held bool, at, heardSince time.Time, instanceID string) error
	ReleaseMachine(ctx context.Context, id int64, instanceID string, since time.Time) error
}

// StoreAuthenticator resolves machine tokens against the database.
type StoreAuthenticator struct {
	Store Store
}

// AuthenticateMachine turns a presented token into the machine that holds it.
//
// The lookup is by hash because that is all that is stored — the token itself
// was returned once, at enrolment, and never kept.
func (a StoreAuthenticator) AuthenticateMachine(ctx context.Context, token string) (Identity, error) {
	if token == "" {
		return Identity{}, ErrNoToken
	}

	m, err := a.Store.GetMachineByTokenHash(ctx, HashSecret(token))
	if dberr.Away(err) {
		return Identity{}, err
	}
	if err != nil {
		return Identity{}, ErrUnknownToken
	}

	// Belt and braces against a hash collision or a malformed stored row: the
	// lookup already matched on the hash, and this confirms it in constant
	// time rather than trusting the query alone.
	renewed := !SecretMatches(m.TokenHash, token)
	if renewed && !SecretMatches(m.NextTokenHash, token) {
		return Identity{}, ErrUnknownToken
	}

	// Disabled is reported separately, and that difference is deliberate. It
	// is the kill switch, and somebody who has just disabled a machine and is
	// watching it disconnect deserves to see why. An unknown token gets no
	// such explanation, because it would confirm something.
	if !m.Enabled {
		return Identity{}, fmt.Errorf("%w: machine %d", ErrMachineDisabled, m.ID)
	}

	// The token it was sent has arrived: the one before it ends here.
	if renewed {
		done, err := a.Store.PromoteMachineToken(ctx, m.ID, m.TokenHash, HashSecret(token))
		if err != nil {
			return Identity{}, err
		}
		if done {
			audit.SuccessFromContext(ctx, audit.MachineCredentialReplace).Str("user_id", monoflake.ID(m.UserID).String()).
				Str("machine_id", monoflake.ID(m.ID).String()).Msg("machine credential replaced")
		} else {
			// Another connection with it may have got there first.
			now, err := a.Store.GetMachineByTokenHash(ctx, HashSecret(token))
			if dberr.Away(err) {
				return Identity{}, err
			}
			if err != nil || !SecretMatches(now.TokenHash, token) {
				return Identity{}, ErrUnknownToken
			}
		}
	}

	return Identity{MachineID: m.ID, UserID: m.UserID, FormerUserID: m.FormerUserID, TokenHash: HashSecret(token)}, nil
}

// Connect is Authenticator.Connect.
func (a StoreAuthenticator) Connect(ctx context.Context, id Identity, instanceID string) (bool, error) {
	if err := a.Store.RecordMachineConnection(ctx, id.MachineID, id.From, instanceID, id.Since,
		time.Now().Add(-OnlineThreshold), time.Now().UTC().Add(-ConfirmedFor)); err != nil {
		return false, err
	}
	return a.Held(ctx, id)
}

// Held is Authenticator.Held.
func (a StoreAuthenticator) Held(ctx context.Context, id Identity) (bool, error) {
	number, err := a.Store.AgentTokenNumber(ctx, id.UserID)
	if err != nil {
		return false, err
	}
	m, err := a.Store.GetMachine(ctx, id.MachineID, id.UserID)
	if err != nil {
		return false, err
	}
	if !m.Enabled {
		return true, ErrMachineDisabled
	}
	if Stale(id.TokenHash, m.TokenHash, m.NextTokenHash) {
		return true, ErrUnknownToken
	}
	return Held(Standing{m.TokenNumber, m.RenewNumber, m.RenewFrom}, number, id.From), nil
}

// Contest is Authenticator.Contest.
func (a StoreAuthenticator) Contest(ctx context.Context, machineID int64) error {
	return a.Store.RecordMachineContested(ctx, machineID, time.Now())
}

// Touch records a heartbeat and which instance holds the socket.
func (a StoreAuthenticator) Touch(ctx context.Context, id Identity, held bool, at time.Time, instanceID string) error {
	return a.Store.TouchMachine(ctx, id.MachineID, id.From, id.Since, held, at, at.Add(-OnlineThreshold), instanceID)
}

// Release clears the pairing, conditional on it still being that connection's.
func (a StoreAuthenticator) Release(ctx context.Context, machineID int64, instanceID string, since time.Time) error {
	return a.Store.ReleaseMachine(ctx, machineID, instanceID, since)
}
