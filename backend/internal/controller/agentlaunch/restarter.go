// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/daemon/wire"
)

type (
	// StoredConfig is the part of appconfig.Controller that reads what is
	// stored.
	StoredConfig interface {
		Stored(ctx context.Context) (config.Service, error)
	}

	// RestartSessions is the part of the CRUD controller a Restarter needs.
	RestartSessions interface {
		StaleSession(ctx context.Context, req entity.StaleSessionRequest) (*entity.SessionView, error)
		StartedAgain(ctx context.Context, sessionID string) error
	}

	// RestarterParams are what a Restarter is built from.
	RestarterParams struct {
		// Config reads the stored secret; nil on a server without a stored
		// config.
		Config StoredConfig
		// Secret is the one this process signs agents' tokens with.
		Secret string
		// Fingerprint is a secret's, under the key the server encrypts with.
		Fingerprint func(secret string) string
		// Number is Launcher.Number.
		Number   func(ctx context.Context, userID string) (int64, error)
		Sessions RestartSessions
		// Launch is Launcher.StartAgain.
		Launch func(ctx context.Context, userID string, s entity.SessionView) error
		// Closed is whether an account is closed, whose agents are not started;
		// nil, none is.
		Closed func(userID int64) bool
	}

	// Restarter starts the agents on a machine again whose token this server
	// refuses since: signed with a secret that was replaced, or made before
	// its account's number was raised. A new session gets a new token. Nil
	// starts none.
	Restarter struct {
		p RestarterParams
		// tokenKey is the fingerprint of the secret this process signs with.
		tokenKey string
		// stopped are the sessions whose stop is in the audit log, by id:
		// each report names them until they end.
		stopped sync.Map
	}

	// Announce tells the browser the state of a session of the machine at
	// hand.
	Announce func(sessionID string, st wire.SessionState)
)

// NewRestarter is nil on a server without a stored config.
func NewRestarter(p RestarterParams) *Restarter {
	if p.Config == nil {
		return nil
	}
	return &Restarter{p: p, tokenKey: p.Fingerprint(p.Secret)}
}

// agentSecret is the stored secret, read as the server's own is at its start.
func agentSecret(ctx context.Context, c StoredConfig) (string, error) {
	stored, err := c.Stored(ctx)
	if err != nil {
		return "", err
	}
	var auth struct {
		MCPJWTSecret string `yaml:"mcpJwtSecret"`
	}
	err = stored.Populate("auth", &auth)
	return auth.MCPJWTSecret, err
}

// KeepTokenKeys notes which secret the sessions with no note of it were
// signed with: the stored one, so before appconfig's Load replaces that. keys
// are those the config is read with.
func KeepTokenKeys(ctx context.Context, c StoredConfig, keys security.Keys, repo interface {
	FillSessionTokenKeys(ctx context.Context, tokenKey, otherKey string) error
}) error {
	secret, err := agentSecret(ctx, c)
	if err != nil {
		return err
	}
	other := ""
	if keys.Other != "" {
		other = security.SecretFingerprint(keys.Other, secret)
	}
	return repo.FillSessionTokenKeys(ctx, security.SecretFingerprint(keys.Current, secret), other)
}

// TokenKey is what a session of userID keeps when its agent's token still
// holds, blank on a server that starts none again.
func (a *Restarter) TokenKey(ctx context.Context, userID string) (string, error) {
	if a == nil {
		return "", nil
	}
	var number int64
	if a.p.Number != nil {
		var err error
		if number, err = a.p.Number(ctx, userID); err != nil {
			return "", err
		}
	}
	return sessionTokenKey(a.tokenKey, number), nil
}

// stoppedFor is why the agent of a session made under made was stopped, by a
// server whose secret's key is tokenKey: made with that one, only the account's
// number can have ended its token.
func stoppedFor(made, tokenKey string) (cause, why string) {
	if tokenKey != "" && strings.HasPrefix(made, tokenKey) {
		return "member_removed", "somebody left its account"
	}
	return "secret_replaced", "the secret of its token was replaced"
}

// sessionTokenKey is what a session keeps of the token its agent got: the
// secret it was signed with and, once somebody has left the account, the
// account's number.
func sessionTokenKey(key string, number int64) string {
	if key == "" || number == 0 {
		return key
	}
	return key + "." + strconv.FormatInt(number, 10)
}

// InUse reports whether this process signs with the stored secret. One that
// has yet to restart does not, and would take the agents of those that have
// for the former ones.
func (a *Restarter) InUse(ctx context.Context) (bool, error) {
	secret, err := agentSecret(ctx, a.p.Config)
	if err != nil {
		return false, fmt.Errorf("read whether the agents' secret is the stored one: %w", err)
	}
	return a.p.Fingerprint(secret) == a.tokenKey, nil
}

// RecordState records, with record, what a machine said of a session. One that
// has ended and is to start again keeps its row, and is returned for Start,
// once its end is announced. Nothing is recorded while that cannot be read:
// recording the end deletes the row, and the next heartbeat ends it either way.
func (a *Restarter) RecordState(ctx context.Context, id machinectrl.Identity, sessionID int64, req entity.UpdateSessionStateRequest,
	record func(context.Context, entity.UpdateSessionStateRequest) error) *entity.SessionView {
	var ended *entity.SessionView
	if a != nil && req.EndedAt != nil {
		key, err := a.TokenKey(ctx, monoflake.ID(id.UserID).String())
		if err == nil {
			ended, err = a.p.Sessions.StaleSession(ctx, entity.StaleSessionRequest{MachineID: id.MachineID, UserID: id.UserID, SessionID: sessionID, TokenKey: key, InUse: a.InUse})
		}
		if err != nil {
			zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not read whether the session starts again")
			return nil
		}
		req.Again = ended != nil
	}
	if err := record(ctx, req); err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not record session state")
	}
	return ended
}

// Reconciled acts on what reconciling a machine's sessions found of those with
// a refused token: the running ones are stopped, through send, which writes to
// the machine's socket, and the ended ones start again.
func (a *Restarter) Reconciled(ctx context.Context, id machinectrl.Identity, res *entity.ReconcileSessionsResponse,
	send func(wire.Frame) error, announce Announce) {
	if a == nil {
		return
	}
	for _, v := range res.Stale {
		if !machinectrl.StopSession(id.MachineID, monoflake.IDFromBase62(v.ID).Int64(), send) {
			continue
		}
		cause, why := stoppedFor(v.TokenKey, a.tokenKey)
		if _, said := a.stopped.LoadOrStore(v.ID, true); !said {
			audit.SuccessFromContext(ctx, audit.MachineTerminalStop).Str("user_id", monoflake.ID(id.UserID).String()).
				Str("workspace_id", v.WorkspaceID).Str("machine_id", v.MachineID).Str("session_id", v.ID).
				Str("cause", cause).Msg("terminal stopped, " + why)
		}
	}
	for _, v := range res.Ended {
		a.Start(id, v, announce)
	}
}

// Start launches an ended session's agent again, without holding up the
// machine's socket. A failure is said where a failed launch is. The session's
// row goes only once it is started or cannot be, so a server stopped in between
// does it later. Called again at each heartbeat until then: Launch lets one
// call through.
func (a *Restarter) Start(id machinectrl.Identity, s entity.SessionView, announce Announce) {
	// Its row stays, so a heartbeat after the account opens starts it.
	if a.p.Closed != nil && a.p.Closed(id.UserID) {
		return
	}
	go func() {
		defer recovery.Log("[machine] starting an agent again")
		line := zlog.With().Int64("machine_id", id.MachineID).Str("session", s.ID).Str("workspace_id", s.WorkspaceID).Logger()
		err := a.p.Launch(context.Background(), monoflake.ID(id.UserID).String(), s)
		switch {
		case err == entity.ErrStartLater: // another has it, or the machine has gone
			return
		case errors.Is(err, entity.ErrStartLater):
			line.Warn().Err(err).Msg("[machine] could not start an agent again yet")
			return
		case err != nil:
			line.Error().Err(err).Msg("[machine] could not start an agent again with a new token: start it from its workspace")
			announce(s.ID, wire.SessionState{State: machinectrl.SessionFailed, Kind: s.Kind, Error: "the agent could not be started again: " + err.Error()})
		default:
			line.Info().Msg("[machine] started an agent again, with a new token")
		}
		if err := a.p.Sessions.StartedAgain(context.Background(), s.ID); err != nil {
			zlog.Warn().Err(err).Str("session", s.ID).Msg("[machine] could not forget a session that was started again")
		}
	}()
}
