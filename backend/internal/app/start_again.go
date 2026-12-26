// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"sync"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/daemon/wire"
)

// startAgain starts the agents on a machine again whose token is signed with
// a secret that was replaced since: this server refuses them, and a new
// session gets a new token. Nil starts none.
type startAgain struct {
	// key is the fingerprint of the secret this process signs with.
	key string
	// secret reads the stored one.
	secret func(ctx context.Context) (string, error)
	launch func(ctx context.Context, userID string, s entity.SessionView) error
	// starting are the sessions a launch is under way for, by id: each
	// heartbeat names them until it is settled.
	starting sync.Map
}

// secretReader is the part of appconfig.Controller that reads one secret.
type secretReader interface {
	Secret(ctx context.Context, block, field string) (string, error)
}

func agentSecret(ctx context.Context, c secretReader) (string, error) {
	return c.Secret(ctx, "auth", "mcpJwtSecret")
}

// keepTokenKeys notes which secret the sessions with no note of it were
// signed with: the stored one, so before Load replaces that.
func keepTokenKeys(ctx context.Context, c secretReader, repo interface {
	FillSessionTokenKeys(ctx context.Context, tokenKey string) error
}) error {
	secret, err := agentSecret(ctx, c)
	if err != nil {
		return err
	}
	return repo.FillSessionTokenKeys(ctx, security.SecretFingerprint(secret))
}

// newStartAgain is nil on a server without a stored config.
func newStartAgain(cfg Config, launch func(context.Context, string, entity.SessionView) error) *startAgain {
	if cfg.AppConfig == nil {
		return nil
	}
	return &startAgain{
		key:    security.SecretFingerprint(cfg.Auth.MCPJWTSecret),
		secret: func(ctx context.Context) (string, error) { return agentSecret(ctx, cfg.AppConfig) },
		launch: launch,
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
func (a *startAgain) inUse(ctx context.Context) bool {
	secret, err := a.secret(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("[machine] could not read whether the agents' secret is the stored one")
		return false
	}
	return security.SecretFingerprint(secret) == a.key
}

// ended is the session, about to be recorded as ended, if it is to start
// again.
func (a *startAgain) ended(ctx context.Context, rec daemonRecorder, id machine.Identity, sessionID int64) *entity.SessionView {
	if a == nil {
		return nil
	}
	s, err := rec.StaleSession(ctx, entity.StaleSessionRequest{MachineID: id.MachineID, SessionID: sessionID, TokenKey: a.key})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not read whether the session starts again")
		return nil
	}
	if s == nil || !a.inUse(ctx) {
		return nil
	}
	return s
}

// start launches an ended session's agent again, without holding up the
// machine's socket. A failure is said where a failed launch is.
// The session's row goes only after that, so a server stopped in between does
// it at its next start.
func (a *startAgain) start(rec daemonRecorder, id machine.Identity, s entity.SessionView, notify notifier) {
	if _, under := a.starting.LoadOrStore(s.ID, true); under {
		return
	}
	go func() {
		defer a.starting.Delete(s.ID)
		defer startedAgain(context.Background(), rec, s)
		line := zlog.With().Int64("machine_id", id.MachineID).Str("session", s.ID).Str("workspace_id", s.WorkspaceID).Logger()
		if err := a.launch(context.Background(), monoflake.ID(id.UserID).String(), s); err != nil {
			line.Error().Err(err).Msg("[machine] could not start an agent again after the secret was replaced: start it from its workspace")
			announceSession(notify, id, entity.UpdateSessionStateRequest{SessionID: s.ID},
				wire.SessionState{State: machine.SessionFailed, Kind: s.Kind, Error: "the agent could not be started again: " + err.Error()})
			return
		}
		line.Info().Msg("[machine] started an agent again, with a token signed with the new secret")
	}()
}

func startedAgain(ctx context.Context, rec daemonRecorder, s entity.SessionView) {
	if err := rec.StartedAgain(ctx, s.ID); err != nil {
		zlog.Warn().Err(err).Str("session", s.ID).Msg("[machine] could not forget a session that was started again")
	}
}
