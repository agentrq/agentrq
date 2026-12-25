// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"

	machinerules "github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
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
		UserID:       monoflake.ID(c.enrolledAccount(created.UserID)).String(),
		MachineToken: token,
	}, nil
}

// enrolledAccount is the id agentrqd is told the account has: its first one,
// always. agentrqd deletes a profile's custom agents, gateway and agent keys
// when the id it is told is not the one it has saved, so an account whose id
// changed keeps the first here, on every machine and agentrqd version. The id
// comes back only in the connect header, which is read as the account's id now.
func (c *controller) enrolledAccount(userID int64) int64 {
	if c.accountIDs != nil {
		if former := c.accountIDs.Former(userID); len(former) > 0 {
			return former[0]
		}
	}
	return userID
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
