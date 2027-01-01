// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	machinerules "github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// MachineController is enrolment: handing out a code, and trading it for a
// machine identity.
type MachineController interface {
	CreateEnrolmentCode(ctx context.Context, req entity.CreateEnrolmentCodeRequest) (*entity.CreateEnrolmentCodeResponse, error)
	EnrolMachine(ctx context.Context, req entity.EnrolMachineRequest) (*entity.EnrolMachineResponse, error)
}

// ErrEnrolmentRejected covers every reason an enrolment did not happen.
//
// Deliberately one error. "Unknown code", "expired code" and "already used"
// are different facts, and telling them apart lets someone with a stolen code
// learn whether it was ever real. The person who just typed it does not need
// the distinction either: in all three cases they fetch a new code.
const ErrEnrolmentRejected err = "enrolment rejected"

// CreateEnrolmentCode issues a short-lived, single-use code.
//
// Returned in plain text exactly once, because only its hash is stored. That is
// the same reason a password reset link cannot be shown twice.
func (c *controller) CreateEnrolmentCode(ctx context.Context, req entity.CreateEnrolmentCodeRequest) (*entity.CreateEnrolmentCodeResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	code, err := machinerules.NewEnrolmentCode()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	stored := model.EnrolmentCode{
		ID:        c.idgen.NextID(),
		CreatedAt: now,
		UserID:    uid,
		CodeHash:  machinerules.HashSecret(code),
		ExpiresAt: now.Add(machinerules.CodeTTL),
	}
	if _, err := c.repository.CreateEnrolmentCode(ctx, stored); err != nil {
		return nil, err
	}

	// The start of adding a machine. Paired with ActionMachineAdd, which is
	// the other end: a code with no enrolment behind it is somebody who could
	// not finish installing the daemon.
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMachineEnrolCodeCreate,
		UserID:       uid,
		ResourceType: entity.ResourceMachine,
		ResourceID:   stored.ID,
		Actor:        entity.ActorHuman,
	})

	return &entity.CreateEnrolmentCodeResponse{Code: code, ExpiresAt: stored.ExpiresAt}, nil
}

// EnrolMachine trades a code for a machine identity.
//
// The caller is not authenticated: the code decides whose machine this becomes.
// That is what makes enrolment a local act — somebody has to have read the code
// off the control panel and typed it on the machine.
func (c *controller) EnrolMachine(ctx context.Context, req entity.EnrolMachineRequest) (*entity.EnrolMachineResponse, error) {
	normalised := machinerules.NormalizeCode(req.Code)
	if normalised == "" {
		return nil, ErrEnrolmentRejected
	}

	stored, err := c.repository.GetEnrolmentCode(ctx, machinerules.HashSecret(normalised))
	if err != nil {
		// Including "not found". The caller learns only that it was rejected.
		return nil, ErrEnrolmentRejected
	}
	if stored.UsedAt != nil || time.Now().After(stored.ExpiresAt) {
		return nil, ErrEnrolmentRejected
	}

	token, tokenHash, err := machinerules.NewMachineToken()
	if err != nil {
		return nil, err
	}

	number, err := c.repository.AgentTokenNumber(ctx, stored.UserID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	m := model.Machine{
		ID:        c.idgen.NextID(),
		CreatedAt: now,
		UpdatedAt: now,
		UserID:    stored.UserID,
		Name:      firstNonEmpty(trim(req.Name, 128), trim(req.Hostname, 128), "machine"),
		Hostname:  trim(req.Hostname, 255),
		OS:        trim(req.OS, 32),
		Arch:      trim(req.Arch, 32),
		Version:   trim(req.Version, 64),
		TokenHash: tokenHash,
		Enabled:   true,

		TokenNumber: number,
	}

	// The machine is created before the code is consumed, so that a failure
	// between the two leaves an unused code and an orphan machine row that
	// nothing can authenticate as — rather than a spent code and no machine,
	// which would strand the person with nothing to retry.
	created, err := c.repository.CreateMachine(ctx, m)
	if err != nil {
		return nil, err
	}

	// Single-use is enforced here, in the database, not by the check above.
	// Two requests arriving together would both pass that check; only one can
	// win this conditional update.
	won, err := c.repository.ConsumeEnrolmentCode(ctx, stored.ID, created.ID, now)
	if err != nil {
		return nil, err
	}
	if !won {
		// Somebody else used the code first. Undo the machine we just made,
		// so a losing race does not leave a machine nobody asked for. If the
		// cleanup fails the row is harmless — its token was never returned to
		// anyone and cannot be presented.
		_ = c.repository.DeleteMachine(ctx, created.ID, created.UserID)
		return nil, ErrEnrolmentRejected
	}

	// Counted only once the code is actually consumed. Emitting before that
	// would count the loser of a race as an enrolment, and the machine it
	// made has just been deleted.
	//
	// Workspace 0: a machine belongs to an account and runs agents for many
	// workspaces, so there is no workspace to attribute this to.
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMachineAdd,
		UserID:       created.UserID,
		ResourceType: entity.ResourceMachine,
		ResourceID:   created.ID,
		Actor:        entity.ActorHuman,
	})

	return &entity.EnrolMachineResponse{
		MachineID:    monoflake.ID(created.ID).String(),
		UserID:       c.AccountName(created.UserID),
		MachineToken: token,
	}, nil
}

// MachineCredential says whether a connected machine is held until it is
// confirmed, and otherwise hands it a new token when its own was made before
// somebody left the account. The old one stays until the new one is used.
func (c *controller) MachineCredential(ctx context.Context, req entity.MachineCredentialRequest) (*entity.MachineCredentialResponse, error) {
	rs := &entity.MachineCredentialResponse{}
	number, err := c.repository.AgentTokenNumber(ctx, req.UserID)
	if err != nil {
		return rs, err
	}
	m, err := c.repository.GetMachine(ctx, req.MachineID, req.UserID)
	if err != nil {
		return nil, err
	}
	if !m.Enabled {
		return nil, machinerules.ErrMachineDisabled
	}
	rs.Stale = machinerules.Stale(req.TokenHash, m.TokenHash, m.NextTokenHash)
	rs.Held = rs.Stale || machinerules.Held(standing(m), number, req.From)
	if rs.Held || m.TokenNumber >= number || !req.CanKeep {
		return rs, nil
	}
	token, tokenHash, err := machinerules.NewMachineToken()
	if err != nil {
		return nil, err
	}
	renewal := base.MachineRenewal{MachineID: m.ID, TokenHash: m.TokenHash, Number: number, From: req.From, ConfirmedAt: m.ConfirmedAt}
	kept, err := c.repository.SetNextMachineToken(ctx, renewal, tokenHash)
	if err != nil {
		return nil, err
	}
	if !kept {
		// One token is made for a renewal. Somebody else asking for it gets
		// none, and the machine waits for the account's person again.
		if rs.Held, err = c.repository.EndMachineRenewal(ctx, renewal); err != nil || rs.Held {
			return rs, err
		}
		// Or the row moved on since it was read: say what holds now.
		req.CanKeep = false
		return c.MachineCredential(ctx, req)
	}
	auditedFor(ctx, audit.MachineCredentialSend, req.UserID).
		Str("machine_id", monoflake.ID(m.ID).String()).Msg("made a new credential for a machine")
	rs.Token = token
	return rs, nil
}

// MachineTokenNotKept takes back a token the machine could not store: it keeps
// the one it has and waits to be confirmed again, which makes another. It says
// whether one was taken back.
func (c *controller) MachineTokenNotKept(ctx context.Context, req entity.MachineTokenNotKeptRequest) (bool, error) {
	given, err := c.repository.MachineTokenNotKept(ctx, req.MachineID, req.UserID, req.TokenHash)
	if err != nil || !given {
		return false, err
	}
	auditedFor(ctx, audit.MachineCredentialRevoke, req.UserID).
		Str("machine_id", monoflake.ID(req.MachineID).String()).Msg("machine could not store its new credential")
	return true, nil
}

// ConfirmMachine lets a held machine in again: the account's person says the
// connection from the address they were shown is theirs.
func (c *controller) ConfirmMachine(ctx context.Context, req entity.ConfirmMachineRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return entity.ErrNotFound
	}
	number, err := c.repository.AgentTokenNumber(ctx, uid)
	if err != nil {
		return err
	}
	ok, err := c.repository.ConfirmMachine(ctx, id, uid, req.ConnectedFrom, number,
		time.Now().UTC().Add(-machinerules.ConfirmedFor))
	if err != nil {
		return err
	}
	if !ok {
		return entity.ErrNotFound
	}
	if c.machines != nil {
		c.machines.Recheck(id)
	}
	auditedFor(ctx, audit.MachineAccept, uid).
		Str("machine_id", monoflake.ID(id).String()).Msg("machine confirmed")
	return nil
}

// standing is what m's row says of its token.
func standing(m model.Machine) machinerules.Standing {
	return machinerules.Standing{TokenNumber: m.TokenNumber, RenewNumber: m.RenewNumber, RenewFrom: m.RenewFrom}
}

// trim bounds a reported string to what its column holds.
//
// The daemon sends these, and a daemon is not necessarily one of ours. A
// hostname of a megabyte should be cut here rather than rejected by the
// database as a server error.
func trim(s string, max int) string {
	return column.Fit(strings.TrimSpace(s), max)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
