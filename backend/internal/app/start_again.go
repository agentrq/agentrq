// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/daemon/wire"
)

// startAgain starts the agents on a machine again whose token is signed with
// a secret that was replaced since: this server refuses them, and a new
// session gets a new token. Nil starts none.
type startAgain struct {
	// key is the fingerprint of the secret this process signs with.
	key string
	// fingerprint and secret give the stored one's.
	fingerprint func(secret string) string
	secret      func(ctx context.Context) (string, error)
	launch      func(ctx context.Context, userID string, s entity.SessionView) error
	// stopped are the sessions whose stop is in the audit log, by id: each
	// report names them until they end.
	stopped sync.Map
}

// storedConfig is the part of appconfig.Controller that reads what is stored.
type storedConfig interface {
	Stored(ctx context.Context) (config.Service, error)
}

// agentSecret is the stored secret, read as the server's own is at its start.
func agentSecret(ctx context.Context, c storedConfig) (string, error) {
	stored, err := c.Stored(ctx)
	if err != nil {
		return "", err
	}
	var cfg Config
	err = stored.Populate("auth", &cfg.Auth)
	return cfg.Auth.MCPJWTSecret, err
}

// keepTokenKeys notes which secret the sessions with no note of it were
// signed with: the stored one, so before Load replaces that. keys are those
// the config is read with.
func keepTokenKeys(ctx context.Context, c storedConfig, keys security.Keys, repo interface {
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

// newStartAgain is nil on a server without a stored config.
func newStartAgain(cfg Config, launch func(context.Context, string, entity.SessionView) error) *startAgain {
	if cfg.AppConfig == nil {
		return nil
	}
	fingerprint := func(secret string) string {
		return security.SecretFingerprint(cfg.Auth.SecretsEncryptionKey, secret)
	}
	return &startAgain{
		key:         fingerprint(cfg.Auth.MCPJWTSecret),
		fingerprint: fingerprint,
		secret:      func(ctx context.Context) (string, error) { return agentSecret(ctx, cfg.AppConfig) },
		launch:      launch,
	}
}

func (a *startAgain) tokenKey() string {
	if a == nil {
		return ""
	}
	return a.key
}

// inUse reports whether this process signs with the stored secret. One that
// has yet to restart does not, and would take the agents of those that have
// for the former ones.
func (a *startAgain) inUse(ctx context.Context) (bool, error) {
	secret, err := a.secret(ctx)
	if err != nil {
		return false, fmt.Errorf("read whether the agents' secret is the stored one: %w", err)
	}
	return a.fingerprint(secret) == a.key, nil
}

// ended is the session, about to be recorded as ended, if its row is to be
// kept to start it again.
func (a *startAgain) ended(ctx context.Context, rec daemonRecorder, id machine.Identity, sessionID int64) (*entity.SessionView, error) {
	if a == nil {
		return nil, nil
	}
	return rec.StaleSession(ctx, entity.StaleSessionRequest{MachineID: id.MachineID, UserID: id.UserID, SessionID: sessionID, TokenKey: a.key, InUse: a.inUse})
}

// start launches an ended session's agent again, without holding up the
// machine's socket. A failure is said where a failed launch is. The session's
// row goes only once it is started or cannot be, so a server stopped in between
// does it later. Called again at each heartbeat until then: launch lets one
// call through.
func (a *startAgain) start(rec daemonRecorder, id machine.Identity, s entity.SessionView, notify notifier) {
	go func() {
		line := zlog.With().Int64("machine_id", id.MachineID).Str("session", s.ID).Str("workspace_id", s.WorkspaceID).Logger()
		err := a.launch(context.Background(), monoflake.ID(id.UserID).String(), s)
		switch {
		case err == entity.ErrStartLater: // another has it, or the machine has gone
			return
		case errors.Is(err, entity.ErrStartLater):
			line.Warn().Err(err).Msg("[machine] could not start an agent again yet")
			return
		case err != nil:
			line.Error().Err(err).Msg("[machine] could not start an agent again after the secret was replaced: start it from its workspace")
			announceSession(notify, id, entity.UpdateSessionStateRequest{SessionID: s.ID},
				wire.SessionState{State: machine.SessionFailed, Kind: s.Kind, Error: "the agent could not be started again: " + err.Error()})
		default:
			line.Info().Msg("[machine] started an agent again, with a token signed with the new secret")
		}
		if err := rec.StartedAgain(context.Background(), s.ID); err != nil {
			zlog.Warn().Err(err).Str("session", s.ID).Msg("[machine] could not forget a session that was started again")
		}
	}()
}
