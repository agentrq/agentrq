// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	machinerules "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// SessionController records agent sessions.
type SessionController interface {
	CreateSession(ctx context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error)
	UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error
	GetSession(ctx context.Context, req entity.GetSessionRequest) (*entity.GetSessionResponse, error)
	ListSessions(ctx context.Context, req entity.ListSessionsRequest) (*entity.ListSessionsResponse, error)
	ReconcileSessions(ctx context.Context, req entity.ReconcileSessionsRequest) (*entity.ReconcileSessionsResponse, error)
	StaleSession(ctx context.Context, req entity.StaleSessionRequest) (*entity.SessionView, error)
	RecordStopAsked(ctx context.Context, userID, sessionID string)
	KeepStopped(ctx context.Context, userID string, s entity.SessionView)
	MarkSessionRestarting(ctx context.Context, userID, sessionID, holder string, stopAsked bool, hold time.Duration) (bool, error)
	AbandonRestart(ctx context.Context, sessionID, holder string)
	StartedAgain(ctx context.Context, sessionID string) error
	ClaimRestart(ctx context.Context, sessionID, holder string, hold time.Duration) (bool, error)
	ReleaseRestart(ctx context.Context, sessionID, holder string)
	ForgetRestarts(ctx context.Context, userID, workspaceID, agent string)
	MarkStaleSessionsAway(ctx context.Context) (int64, error)
	DeleteExpiredAwaySessions(ctx context.Context) (int64, error)
	DeleteFinishedSessions(ctx context.Context) (int64, error)
	ActiveSessionForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.SessionView, error)
	ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error)
	ForkFolderMachines(ctx context.Context, req entity.ActiveSessionRequest) ([]string, error)
	RecordTerminalView(ctx context.Context, req entity.RecordTerminalViewRequest)
	RecordSessionKill(ctx context.Context, req entity.RecordSessionKillRequest)
	RecordSessionActivity(ctx context.Context, req entity.RecordSessionActivityRequest) (*entity.RecordSessionActivityResponse, error)
	RecordSessionOptions(ctx context.Context, req entity.RecordSessionOptionsRequest) error
	RecordSessionAsking(ctx context.Context, req entity.RecordSessionAskingRequest) (*entity.RecordSessionAskingResponse, error)
	ListAgentActivity(ctx context.Context, req entity.ListAgentActivityRequest) (*entity.ListAgentActivityResponse, error)
}

func toSessionView(s model.Session) entity.SessionView {
	v := entity.SessionView{
		ID:        monoflake.ID(s.ID).String(),
		MachineID: monoflake.ID(s.MachineID).String(),
		Kind:      s.Kind,
		Agent:     s.Agent,
		Model:     s.Model,
		TokenKey:  s.TokenKey,
		Effort:    s.Effort,
		Asking:    s.Asking,
		Status:    s.Status,
		ExitCode:  s.ExitCode,
		Restored:  s.Restored,
		Cols:      s.Cols,
		Rows:      s.Rows,
		StartedAt: s.StartedAt,
		EndedAt:   s.EndedAt,
		CreatedAt: s.CreatedAt,

		Autocompact:     s.Autocompact,
		Mode:            s.Mode,
		AllowUnverified: s.AllowUnverified,
		StopAsked:       s.StopAsked,
		Restarting:      restarting(s),
	}
	if s.WorkspaceID != 0 {
		v.WorkspaceID = monoflake.ID(s.WorkspaceID).String()
	}
	return v
}

// CreateSession records a session that is about to be started.
//
// It begins as "starting" rather than "running": the daemon has not been asked
// yet, let alone succeeded. A row that claimed to be running before anything
// had run would make the workspace look occupied by a session that may never
// exist.
func (c *controller) CreateSession(ctx context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	machineID := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || machineID == 0 {
		return nil, fmt.Errorf("invalid id")
	}

	now := time.Now()
	m := model.Session{
		ID:          c.idgen.NextID(),
		CreatedAt:   now,
		UpdatedAt:   now,
		MachineID:   machineID,
		UserID:      uid,
		WorkspaceID: monoflake.IDFromBase62(req.WorkspaceID).Int64(),
		Kind:        req.Kind,
		Agent:       req.Agent,
		Model:       req.Model,
		Effort:      req.Effort,
		Status:      machinerules.SessionStarting,
		Cols:        int(req.Cols),
		Rows:        int(req.Rows),

		Autocompact:     req.Autocompact,
		Mode:            req.Mode,
		AllowUnverified: req.AllowUnverified,
		TokenKey:        req.TokenKey,
	}
	created, err := c.saveSession(ctx, m, req)
	if err != nil {
		return nil, err
	}
	// The workspace is free here — this is the one place that knows it
	// without a lookup, because it just wrote it. A sign-in is no agent's
	// session, and is not counted as one.
	if created.Kind != model.SessionKindACPLogin {
		actor := entity.ActorHuman
		if req.Restart {
			actor = entity.ActorAgent
		}
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionMachineSessionCreate,
			WorkspaceID:  created.WorkspaceID,
			UserID:       created.UserID,
			ResourceType: entity.ResourceSession,
			ResourceID:   created.ID,
			Actor:        actor,
		})
	}
	return &entity.CreateSessionResponse{Session: toSessionView(created)}, nil
}

// saveSession writes the row of a session about to be started: a new one, or
// one in the place of the session it replaces.
func (c *controller) saveSession(ctx context.Context, m model.Session, req entity.CreateSessionRequest) (model.Session, error) {
	if req.Replaces == "" {
		return c.repository.CreateSession(ctx, m, req.Restart)
	}
	created, replaced, err := c.repository.ReplaceSession(ctx, monoflake.IDFromBase62(req.Replaces).Int64(), req.ReplacesHolder, m)
	if err == nil && !replaced {
		err = entity.NewLaunchError(entity.ErrLaunchBusy, entity.NotRestartable)
	}
	return created, err
}

// MarkSessionRestarting marks a session as being restarted, for hold at most,
// and says whether it did: not where another restart of it is under way.
func (c *controller) MarkSessionRestarting(ctx context.Context, userID, sessionID, holder string, stopAsked bool, hold time.Duration) (bool, error) {
	now := time.Now().UTC()
	return c.repository.MarkSessionRestarting(ctx, monoflake.IDFromBase62(sessionID).Int64(), monoflake.IDFromBase62(userID).Int64(), holder, stopAsked, now, now.Add(hold))
}

// AbandonRestart takes the mark off a session that was not restarted. Best
// effort: the mark runs out by itself.
func (c *controller) AbandonRestart(ctx context.Context, sessionID, holder string) {
	if err := c.repository.AbandonSessionRestart(ctx, monoflake.IDFromBase62(sessionID).Int64(), holder); err != nil {
		zlog.Warn().Err(err).Str("session", sessionID).Msg("[session] could not give up restarting it")
	}
}

// restarting reports whether s is marked as being restarted.
func restarting(s model.Session) bool {
	return s.RestartAt == nil && s.RestartUntil != nil && s.RestartUntil.After(time.Now())
}

// UpdateSessionState records what the daemon reported.
//
// A session that has finished is written and then removed. Written first so
// nothing is lost between the two — the update is what the event stream
// carries to whoever is watching, and it is that event, not the row, which
// tells somebody their agent failed and why. What the row is for is "what is
// running on this machine", and a finished session is not an answer to that.
func (c *controller) UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error {
	id := monoflake.IDFromBase62(req.SessionID).Int64()
	if id == 0 {
		return fmt.Errorf("invalid session id")
	}
	if req.MachineID == 0 {
		return fmt.Errorf("invalid machine id")
	}
	// A held machine may be a copy: it is believed only of a session its
	// account asked it to stop.
	if req.OnlyStopAsked {
		s, err := c.repository.GetSession(ctx, id, monoflake.IDFromBase62(req.UserID).Int64())
		if err != nil {
			return err
		}
		if s.MachineID != req.MachineID || !s.StopAsked {
			return entity.ErrNotFound
		}
	}
	// Read before the update, and before the delete below, because a session
	// that has finished is removed — after that there is nothing left to ask
	// which workspace it was working in. Only when there is a user to scope
	// the read to, and only for the two states worth counting: the report
	// itself must not fail over telemetry, so this never returns an error.
	var counted *model.Session
	var waiting, waitingUser, quiet int64
	var gateway *model.Session
	if uid := monoflake.IDFromBase62(req.UserID).Int64(); uid != 0 {
		s, err := c.repository.GetSession(ctx, id, uid)
		// A machine speaks only of its own sessions. A report of one with no
		// row is taken all the same: the row goes as soon as a session ends.
		if err == nil && s.MachineID != req.MachineID {
			return entity.ErrOtherMachine
		}
		// A sign-in is no agent's session, and is not counted as one. One
		// kept to be started again had its end counted when it was kept: a
		// killed session is reported twice.
		if err == nil && s.Kind != model.SessionKindACPLogin && (req.Status == machinerules.SessionRunning || machinerules.SessionTerminal(req.Status)) {
			if s.Asking && machinerules.SessionTerminal(req.Status) {
				waiting, waitingUser = s.WorkspaceID, uid
			}
			if s.QuietSince != nil && machinerules.SessionTerminal(req.Status) {
				quiet = s.WorkspaceID
			}
			if s.Kind == "acp-gateway" && machinerules.SessionTerminal(req.Status) {
				gateway = &s
			}
			// Nor one held for a restart, which has been counted.
			if s.RestartAt == nil && s.EndedAt == nil {
				counted = &s
			}
		}
	}
	var err error
	if req.Again && req.EndedAt != nil {
		err = c.repository.KeepSessionForRestart(ctx, id, req.MachineID, req.ExitCode, req.EndedAt.UTC(), req.Restored)
	} else {
		err = c.repository.UpdateSessionState(ctx, id, req.MachineID, req.Status, req.ExitCode, req.EndedAt, req.Restored)
	}
	if err != nil {
		return err
	}
	if waiting != 0 && req.QuestionEnded != nil && !c.otherAsking(ctx, waitingUser, waiting, id) {
		req.QuestionEnded(monoflake.ID(waiting).String())
	}
	if quiet != 0 && req.NoAnswerEnded != nil {
		req.NoAnswerEnded(monoflake.ID(quiet).String())
	}
	if gateway != nil && req.GatewayEnded != nil {
		req.GatewayEnded(gateway.WorkspaceID, gateway.Agent)
	}
	if counted != nil {
		action := entity.ActionMachineSessionOpen
		if machinerules.SessionTerminal(req.Status) {
			action = entity.ActionMachineSessionClose
		}
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       action,
			WorkspaceID:  counted.WorkspaceID,
			UserID:       counted.UserID,
			ResourceType: entity.ResourceSession,
			ResourceID:   id,
			// The daemon reports these, not a person: an agent exits on its
			// own, and a machine restarting closes every session on it.
			Actor: entity.ActorAgent,
		})
	}
	if !machinerules.SessionTerminal(req.Status) || req.Again {
		return nil
	}
	// Best effort: a row that outlives its session is untidy, and failing the
	// state report over it would lose the event that matters.
	if err := c.repository.DeleteFinishedSession(ctx, id); err != nil {
		return nil
	}
	return nil
}

// GetSession reads one session, scoped to its owner.
//
// The scoping is in the query rather than a check after it: a session
// belonging to somebody else is not found, which is also the right thing to
// tell the caller.
func (c *controller) GetSession(ctx context.Context, req entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.SessionID).Int64()
	if uid == 0 || id == 0 {
		return nil, entity.ErrNotFound
	}
	s, err := c.repository.GetSession(ctx, id, uid)
	if err != nil {
		return nil, err
	}
	v := toSessionView(s)
	c.nameWorkspaces(ctx, uid, []*entity.SessionView{&v})
	// Best effort, as the workspace is: a terminal that cannot say where it
	// runs is still a terminal.
	if m, err := c.repository.GetMachine(ctx, s.MachineID, uid); err == nil {
		v.MachineName = firstNonEmpty(m.Name, m.Hostname)
	}
	return &entity.GetSessionResponse{Session: v}, nil
}

// nameWorkspaces fills in which workspace each session is working in.
//
// Best effort, and deliberately so: the sessions are the answer to the
// question that was asked, and a workspace that has been renamed out from
// under a row, or a lookup that fails, must not turn "what is running here"
// into an error page. A session with no name shows its kind, as it did before.
func (c *controller) nameWorkspaces(ctx context.Context, userID int64, views []*entity.SessionView) {
	ids := make([]int64, 0, len(views))
	seen := map[int64]struct{}{}
	for _, v := range views {
		id := monoflake.IDFromBase62(v.WorkspaceID).Int64()
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	names, err := c.repository.WorkspaceNamesByID(ctx, ids, userID)
	if err != nil {
		return
	}
	for _, v := range views {
		if name, ok := names[monoflake.IDFromBase62(v.WorkspaceID).Int64()]; ok {
			v.WorkspaceName = name
		}
	}
}

func (c *controller) ListSessions(ctx context.Context, req entity.ListSessionsRequest) (*entity.ListSessionsResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	machineID := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || machineID == 0 {
		return nil, entity.ErrNotFound
	}
	rows, err := c.repository.ListSessionsByMachine(ctx, machineID, uid)
	if err != nil {
		return nil, err
	}
	out := make([]entity.SessionView, 0, len(rows))
	for _, s := range rows {
		out = append(out, toSessionView(s))
	}
	refs := make([]*entity.SessionView, len(out))
	for i := range out {
		refs[i] = &out[i]
	}
	c.nameWorkspaces(ctx, uid, refs)
	return &entity.ListSessionsResponse{Sessions: out}, nil
}

// ActiveSessionForWorkspace returns the session already running for a
// workspace, or nil.
//
// This is the half of "does this workspace already have an agent?" that the
// database answers. The other half is the live MCP connection, and both are
// needed: a session that has been started but has not connected yet is
// invisible to the connection check, and that window is exactly long enough
// for somebody to press the button twice.
func (c *controller) ActiveSessionForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.SessionView, error) {
	if req.Agent != "" {
		// One agent's: the newest of the workspace's that runs it.
		rs, err := c.ActiveSessionsForWorkspace(ctx, req)
		if err != nil || len(rs.Sessions) == 0 {
			return nil, err
		}
		return &rs.Sessions[0], nil
	}
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	wid := monoflake.IDFromBase62(req.WorkspaceID).Int64()
	if uid == 0 || wid == 0 {
		return nil, entity.ErrNotFound
	}
	s, err := c.repository.ActiveSessionForWorkspace(ctx, wid, uid)
	if err != nil {
		if errors.Is(err, base.ErrNotFound) {
			// No agent is the ordinary answer, and not an error: every first
			// launch for a workspace passes through here.
			return nil, nil
		}
		return nil, err
	}
	v := toSessionView(s)
	return &v, nil
}

// ActiveSessionsForWorkspace lists every agent running for a workspace, the
// newest first, or only those running req.Agent when it names one. A
// workspace may run several agents at once, one of each: what stops or
// merges a workspace has to reach every one, not the newest alone.
func (c *controller) ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	wid := monoflake.IDFromBase62(req.WorkspaceID).Int64()
	if uid == 0 || wid == 0 {
		return nil, entity.ErrNotFound
	}
	rows, err := c.repository.ActiveSessionsForWorkspace(ctx, wid, uid)
	if err != nil {
		return nil, err
	}
	out := &entity.ActiveSessionsResponse{Sessions: []entity.SessionView{}}
	for _, s := range rows {
		if v := toSessionView(s); req.Agent == "" || v.RunsAgent(req.Agent) {
			out.Sessions = append(out.Sessions, v)
		}
	}
	return out, nil
}

// ForkFolderMachines names the machines holding a fork's folder, as base62
// ids. A fork with a folder but no machine on record ran before machines were
// recorded; it is refused rather than answered with none, which would let a
// merge leave the folder behind and report it gone.
func (c *controller) ForkFolderMachines(ctx context.Context, req entity.ActiveSessionRequest) ([]string, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	wid := monoflake.IDFromBase62(req.WorkspaceID).Int64()
	if uid == 0 || wid == 0 {
		return nil, fmt.Errorf("invalid id")
	}
	ids, err := c.repository.ForkFolderMachines(ctx, wid, uid)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		ws, err := c.repository.GetWorkspace(ctx, wid, uid)
		if err != nil {
			return nil, err
		}
		if ws.WorkingDirectory != "" {
			return nil, entity.NewForkError(entity.ErrForkAgentRunning,
				"there is no record of which machine holds the fork's folder — merge without deleting it, and delete "+
					ws.WorkingDirectory+" by hand")
		}
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = monoflake.ID(id).String()
	}
	return out, nil
}

// ReconcileSessions ends the sessions a machine is no longer running, and
// decides what becomes of those it names that the server does not count as
// running.
//
// The daemon is the authority on what is alive on its own machine: it says
// what it is supervising, and anything else still marked live has ended
// without anybody being told. Most often that is a daemon that restarted,
// which comes back supervising nothing — and those rows would otherwise sit as
// "running" forever and block the workspace's next launch.
//
// It is not the authority on what may run. A named session the server marked
// away on this machine is resumed only when its workspace is still its
// owner's and no other agent has been launched into it since, and stopped
// otherwise, or it would keep working unseen with its token. A check that
// fails to run decides nothing, and the next heartbeat asks again.
//
// A named id with no row here is never rebuilt from the daemon's word. It is
// stopped when the daemon names only this machine's sessions, and left alone
// otherwise: an older agentrqd names the sessions of all its profiles on
// every profile's socket, so it may well be another machine's, or account's.
func (c *controller) ReconcileSessions(ctx context.Context, req entity.ReconcileSessionsRequest) (*entity.ReconcileSessionsResponse, error) {
	if req.MachineID == 0 {
		return nil, fmt.Errorf("invalid machine id")
	}
	// Read before the rows of those that ended are deleted, and those to start
	// again kept from it, so a server that stops here still knows of them.
	var stale []model.Session
	if req.TokenKey != "" {
		var err error
		if stale, err = c.staleSessions(ctx, req.MachineID, req.UserID, req.TokenKey, req.InUse); err != nil {
			return nil, err
		}
	}
	var ended []model.Session
	for _, s := range stale {
		if slices.Contains(req.Running, s.ID) {
			// The machine names it, so it runs, though that report was lost:
			// kept as running, so that its end starts it again.
			if s.Status == machinerules.SessionStarting {
				if err := c.repository.UpdateSessionState(ctx, s.ID, s.MachineID, machinerules.SessionRunning, nil, nil, false); err != nil {
					return nil, err
				}
			}
			continue
		}
		// One never known to have run is left to end as any other, and one
		// being restarted to that restart.
		if s.StopAsked || restarting(s) || (s.Status != machinerules.SessionRunning && s.RestartAt == nil) {
			continue
		}
		if s.RestartAt == nil {
			if err := c.repository.KeepSessionForRestart(ctx, s.ID, s.MachineID, nil, time.Now().UTC(), false); err != nil {
				return nil, err
			}
		}
		ended = append(ended, s)
	}
	startedAfter := time.Now().Add(-machinerules.StartGrace)
	if err := c.repository.ReconcileSessions(ctx, req.MachineID, req.Running, startedAfter); err != nil {
		return nil, err
	}
	rows, err := c.repository.SessionsOnMachine(ctx, req.MachineID, req.Running)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]model.Session, len(rows))
	for _, s := range rows {
		byID[s.ID] = s
	}
	out := &entity.ReconcileSessionsResponse{}
	for _, s := range stale {
		if slices.Contains(req.Running, s.ID) {
			out.Stale = append(out.Stale, toSessionView(s))
		}
	}
	for _, s := range ended {
		out.Ended = append(out.Ended, toSessionView(s))
	}
	for _, id := range req.Running {
		s, ok := byID[id]
		if !ok && req.Scoped {
			// Never rebuilt from the daemon's word: an agent nobody can list
			// or stop, working on with its token.
			out.Stop = append(out.Stop, id)
			c.emitSessionWake(ctx, model.Session{ID: id, MachineID: req.MachineID, UserID: req.UserID}, entity.ActionMachineSessionRefuse)
			continue
		}
		if !ok || s.Status != machinerules.SessionAway {
			continue
		}
		resume, err := c.mayResume(ctx, s)
		if err != nil {
			continue
		}
		if !resume {
			out.Stop = append(out.Stop, id)
			c.emitSessionWake(ctx, s, entity.ActionMachineSessionRefuse)
			continue
		}
		if moved, err := c.repository.ResumeSession(ctx, id, req.MachineID); err != nil || !moved {
			continue
		}
		s.Status = machinerules.SessionRunning
		out.Resumed = append(out.Resumed, toSessionView(s))
		c.emitSessionWake(ctx, s, entity.ActionMachineSessionResume)
	}
	return out, nil
}

// restartWindow is how long an ended agent may still be started again: past
// it, what its owner wanted of it then says little.
const restartWindow = time.Hour

func (c *controller) staleSessions(ctx context.Context, machineID, userID int64, tokenKey string, inUse func(context.Context) (bool, error)) ([]model.Session, error) {
	stale, err := c.repository.StaleSessions(ctx, machineID, userID, tokenKey, time.Now().UTC().Add(-restartWindow))
	if err != nil || len(stale) == 0 || inUse == nil {
		return stale, err
	}
	if ok, err := inUse(ctx); err != nil || !ok {
		return nil, err
	}
	return stale, nil
}

// StaleSession is the session, about to end on its machine, if it is to start
// again: it ran, its token is signed with another secret than this server's,
// and nobody asked it to stop. Nil otherwise.
func (c *controller) StaleSession(ctx context.Context, req entity.StaleSessionRequest) (*entity.SessionView, error) {
	stale, err := c.staleSessions(ctx, req.MachineID, req.UserID, req.TokenKey, req.InUse)
	if err != nil {
		return nil, err
	}
	for _, s := range stale {
		if s.ID == req.SessionID && !s.StopAsked && !restarting(s) && (s.Status == machinerules.SessionRunning || s.RestartAt != nil) {
			v := toSessionView(s)
			return &v, nil
		}
	}
	return nil, nil
}

// StartedAgain forgets a session whose agent was started again, or could not
// be.
func (c *controller) StartedAgain(ctx context.Context, sessionID string) error {
	return c.repository.DeleteSessionStartedAgain(ctx, monoflake.IDFromBase62(sessionID).Int64())
}

// ClaimRestart reports whether holder may start the session's agent now, and
// keeps others from it for hold. It may not once the session is forgotten.
func (c *controller) ClaimRestart(ctx context.Context, sessionID, holder string, hold time.Duration) (bool, error) {
	now := time.Now().UTC()
	return c.repository.ClaimRestart(ctx, monoflake.IDFromBase62(sessionID).Int64(), holder, now, now.Add(hold))
}

// ReleaseRestart gives a claim up. Best effort: it runs out by itself.
func (c *controller) ReleaseRestart(ctx context.Context, sessionID, holder string) {
	if err := c.repository.ReleaseRestart(ctx, monoflake.IDFromBase62(sessionID).Int64(), holder); err != nil {
		zlog.Warn().Err(err).Str("session", sessionID).Msg("[session] could not give up starting it again")
	}
}

// ForgetRestarts drops the workspace's agents waiting to be started again:
// somebody stopped them, or started one in their place. agent names one, as in
// entity.SessionAgent; blank, every one. Best effort, like a stop.
func (c *controller) ForgetRestarts(ctx context.Context, userID, workspaceID, agent string) {
	waiting, err := c.repository.RestartingSessions(ctx, monoflake.IDFromBase62(workspaceID).Int64(), monoflake.IDFromBase62(userID).Int64())
	for _, s := range waiting {
		if agent != "" && !toSessionView(s).RunsAgent(agent) {
			continue
		}
		err = errors.Join(err, c.repository.DeleteSessionStartedAgain(ctx, s.ID))
	}
	if err != nil {
		zlog.Warn().Err(err).Str("workspace_id", workspaceID).Msg("[session] could not forget the agents waiting to be started again")
	}
}

// RecordStopAsked keeps that somebody asked a session to stop, before its
// machine is told, so it is not started again. Best effort, like the stop.
func (c *controller) RecordStopAsked(ctx context.Context, userID, sessionID string) {
	err := c.repository.RecordStopAsked(ctx, monoflake.IDFromBase62(sessionID).Int64(), monoflake.IDFromBase62(userID).Int64())
	if err != nil {
		zlog.Warn().Err(err).Str("session", sessionID).Msg("[session] could not record that it was asked to stop")
	}
}

// KeepStopped keeps a session its owner asked to stop from being started again,
// and drops one of the same agent still waiting to be: it may not have been
// forgotten yet when this one started. A sign-in runs no agent, so one waiting
// still is.
func (c *controller) KeepStopped(ctx context.Context, userID string, s entity.SessionView) {
	c.RecordStopAsked(ctx, userID, s.ID)
	if s.Kind != model.SessionKindACPLogin {
		c.ForgetRestarts(ctx, userID, s.WorkspaceID, entity.SessionAgent(s.Kind, s.Agent))
	}
}

// mayResume reports whether an away session may run again: its workspace is
// still its owner's, and runs no other session of its agent.
func (c *controller) mayResume(ctx context.Context, s model.Session) (bool, error) {
	if s.WorkspaceID == 0 {
		return false, nil
	}
	if _, err := c.repository.GetWorkspace(ctx, s.WorkspaceID, s.UserID); err != nil {
		if errors.Is(err, base.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	active, err := c.repository.ActiveSessionsForWorkspace(ctx, s.WorkspaceID, s.UserID)
	if err != nil {
		return false, err
	}
	for _, other := range active {
		if other.ID != s.ID && (!entity.SeveralAgents || toSessionView(s).SharesAgent(toSessionView(other))) {
			return false, nil
		}
	}
	return true, nil
}

// emitSessionWake counts a woken machine's session resumed or refused.
func (c *controller) emitSessionWake(ctx context.Context, s model.Session, action entity.Action) {
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       action,
		WorkspaceID:  s.WorkspaceID,
		UserID:       s.UserID,
		ResourceType: entity.ResourceSession,
		ResourceID:   s.ID,
		Actor:        entity.ActorAgent,
	})
}

// MarkStaleSessionsAway frees the workspaces of every machine away for longer
// than machinerules.StaleThreshold, of every account, so they can be merged
// and launched again. The machines stay enrolled, and their sessions are
// remembered as away in case they wake.
func (c *controller) MarkStaleSessionsAway(ctx context.Context) (int64, error) {
	return c.repository.MarkStaleSessionsAway(ctx, time.Now().Add(-machinerules.StaleThreshold))
}

// DeleteExpiredAwaySessions forgets the away sessions older than
// machinerules.AwayRetention, or whose machine is gone.
func (c *controller) DeleteExpiredAwaySessions(ctx context.Context) (int64, error) {
	return c.repository.DeleteExpiredAwaySessions(ctx, time.Now().Add(-machinerules.AwayRetention))
}

// DeleteFinishedSessions removes the sessions of every account that have
// ended but are still stored.
func (c *controller) DeleteFinishedSessions(ctx context.Context) (int64, error) {
	return c.repository.DeleteFinishedSessions(ctx)
}

// RecordTerminalView counts somebody opening or closing a session's terminal.
//
// Called from the socket handler rather than emitted there: that package
// copies bytes between two WebSockets and deliberately owns no database and no
// bus, which is what keeps it testable without either. So it reports the fact
// and this decides what to do with it.
//
// Nothing here can fail in a way worth telling the caller about — the caller
// is a socket that has already been authorised and is about to carry a
// terminal, and refusing to serve it because a counter did not increment
// would be the wrong trade. Hence no error.
func (c *controller) RecordTerminalView(ctx context.Context, req entity.RecordTerminalViewRequest) {
	if req.UserID == 0 {
		return
	}
	action := entity.ActionMachineTerminalOpen
	if !req.Open {
		action = entity.ActionMachineTerminalClose
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       action,
		WorkspaceID:  req.WorkspaceID,
		UserID:       req.UserID,
		ResourceType: entity.ResourceSession,
		ResourceID:   req.SessionID,
		Actor:        entity.ActorHuman,
	})
}

// RecordSessionKill counts a person stopping an agent, never a sign-in,
// which sent no session.created.
//
// Emitted from the handler that asks the daemon rather than from the state
// report that follows, because by then the two are indistinguishable: a
// killed session reports the same terminal state as one that finished, and
// what is worth counting here is that somebody decided to end it.
//
// No error, for the same reason as RecordTerminalView: the kill has already
// been sent, and failing the request afterwards over a counter would undo
// nothing and report a failure that did not happen.
func (c *controller) RecordSessionKill(ctx context.Context, req entity.RecordSessionKillRequest) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 || req.Kind == model.SessionKindACPLogin {
		return
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMachineSessionKill,
		WorkspaceID:  monoflake.IDFromBase62(req.WorkspaceID).Int64(),
		UserID:       uid,
		ResourceType: entity.ResourceSession,
		ResourceID:   monoflake.IDFromBase62(req.SessionID).Int64(),
		Actor:        entity.ActorHuman,
	})
}
