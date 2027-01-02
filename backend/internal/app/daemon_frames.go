// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/terminaltext"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/daemon/wire"
)

// daemonRecorder is the slice of the CRUD controller this needs. Narrow so the
// routing can be tested without a database.
type daemonRecorder interface {
	UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error
	RecordMachineMetrics(ctx context.Context, req entity.RecordMachineMetricsRequest) error
	RecordAvailableVersion(ctx context.Context, req entity.RecordAvailableVersionRequest) error
	RecordMachineVersion(ctx context.Context, req entity.RecordMachineVersionRequest) error
	ReconcileSessions(ctx context.Context, req entity.ReconcileSessionsRequest) (*entity.ReconcileSessionsResponse, error)
	RecordForkDirectory(ctx context.Context, req entity.RecordForkDirectoryRequest) error
	RecordSessionActivity(ctx context.Context, req entity.RecordSessionActivityRequest) (*entity.RecordSessionActivityResponse, error)
	RecordSessionAsking(ctx context.Context, req entity.RecordSessionAskingRequest) (*entity.RecordSessionAskingResponse, error)
	MachineSessionLimit(ctx context.Context, req entity.MachineSessionLimitRequest) (*entity.MachineSessionLimitResponse, error)
	MachineCredential(ctx context.Context, req entity.MachineCredentialRequest) (*entity.MachineCredentialResponse, error)
	MachineTokenNotKept(ctx context.Context, req entity.MachineTokenNotKeptRequest) (bool, error)
}

// sessionEnds also tells told of each session a machine truly says has ended.
type sessionEnds struct {
	daemonRecorder
	told func(userID string, session int64)
}

func (r sessionEnds) UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error {
	err := r.daemonRecorder.UpdateSessionState(ctx, req)
	if err == nil && machine.SessionTerminal(req.Status) {
		r.told(req.UserID, monoflake.IDFromBase62(req.SessionID).Int64())
	}
	return err
}

// notifier tells the browser something changed, so a page showing machines
// does not have to poll to find out.
//
// The user's global stream rather than a workspace's: a machine does not
// belong to a workspace, and the person watching the machines page may not
// have one open.
type notifier func(userID string, evt eventbus.Event)

// daemonFrames routes a frame arriving from a daemon.
//
// It returns an error only for a machine that may no longer be here. A
// malformed control message or an op from a newer daemon is ignored: dropping
// the socket over one would turn every addition to the protocol into a
// breaking change for daemons already in the field, and would take the
// machine's other sessions down with it.
func daemonFrames(relay *machine.Relay, rec daemonRecorder, notify notifier, again *agentlaunch.Restarter, texts *terminaltext.Store) func(context.Context, *machine.Session, wire.Frame) error {
	return func(ctx context.Context, s *machine.Session, f wire.Frame) error {
		if f.Type != wire.TypeControl {
			// Terminal traffic. Copied to whoever is watching and not read:
			// a backend that parsed the stream would be a backend that could
			// get it wrong.
			if !s.Held() {
				relay.FromDaemon(s, f)
			}
			return nil
		}

		c, err := wire.ParseControl(f)
		if err != nil {
			zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable control frame")
			return nil
		}
		// A held machine's daemon may be a copy: only what says it is there,
		// its answers to a stop, which it is still sent, and the release it
		// offers, so that the button is there once it is confirmed.
		held := s.Held()
		if held && c.Op != wire.OpHello && c.Op != wire.OpHeartbeat && c.Op != wire.OpSessionState && c.Op != wire.OpStopResult && c.Op != wire.OpTokenNotKept && c.Op != wire.OpUpdateAvailable {
			return nil
		}
		switch c.Op {
		case wire.OpSessionState:
			// Below.
		case wire.OpHello:
			var hello wire.Hello
			if err := json.Unmarshal(c.Body, &hello); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable hello")
				return nil
			}
			s.SetCapabilities(hello.Capabilities)
			if allowed, err := checkMachine(ctx, rec, s); err != nil {
				return err
			} else if !allowed {
				announceVersion(notify, s.Identity, hello.Version)
				return nil
			}
			// The hello is the only message that says what is actually
			// running, which is how a machine that has just replaced itself
			// stops showing the version it replaced and an offer it has taken.
			if err := rec.RecordMachineVersion(ctx, entity.RecordMachineVersionRequest{
				MachineID: s.Identity.MachineID,
				Version:   hello.Version,
			}); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] could not record the running version")
			}
			sendSessionLimit(ctx, rec, s.Identity, s.Send, nil)
			reconcile(ctx, rec, s.Identity, s.HasCapability(wire.CapabilityProfileSessions), s.Send, notify, again, hello.Sessions)
			announceVersion(notify, s.Identity, hello.Version)
			// Last, as it connects again with it.
			if s.Identity.NamesFormer && s.HasCapability(wire.CapabilityAccountMoved) {
				if err := s.Send(machine.AccountMovedFrame(monoflake.ID(s.Identity.UserID).String())); err != nil {
					zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] could not tell the machine its account; told at its next connection")
				}
			}
			return nil
		case wire.OpTokenNotKept:
			return tokenNotKept(ctx, rec, s, notify)
		case wire.OpUpdateAvailable:
			var offer wire.UpdateAvailable
			if err := json.Unmarshal(c.Body, &offer); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable update offer")
				return nil
			}
			// A held connection may be a copy's: it can name a release, not
			// clear the offer or put words of its own on the page.
			if held && !releaseNumber.MatchString(offer.Version) {
				return nil
			}
			recordAvailable(ctx, rec, s.Identity, offer.Version, notify)
			return nil
		case wire.OpHeartbeat:
			var hb wire.Heartbeat
			if err := json.Unmarshal(c.Body, &hb); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable heartbeat")
				return nil
			}
			if s.TokenNotKept() {
				if err := tokenNotKept(ctx, rec, s, notify); err != nil {
					return err
				}
			}
			if allowed, err := checkMachine(ctx, rec, s); !allowed {
				return err
			}
			recordMetrics(ctx, rec, s.Identity.MachineID, hb)
			reconcile(ctx, rec, s.Identity, s.HasCapability(wire.CapabilityProfileSessions), s.Send, notify, again, hb.Sessions)
			for _, n := range recordActivity(ctx, rec, s.Identity.MachineID, hb.Activity, time.Now()) {
				announceNoAnswer(notify, s.Identity, n)
			}
			var limits *entity.MachineSessionLimitResponse
			if hb.Caps != nil {
				limits = sendSessionLimit(ctx, rec, s.Identity, s.Send, hb.Caps)
			}
			announceMachine(notify, s.Identity, hb, limits)
			return nil
		case wire.OpSessionAsking:
			var a wire.SessionAsking
			if err := json.Unmarshal(c.Body, &a); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable session question")
				return nil
			}
			rs, err := rec.RecordSessionAsking(ctx, entity.RecordSessionAskingRequest{
				MachineID: s.Identity.MachineID, SessionID: int64(a.SessionID), Asking: a.Asking,
			})
			if err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] could not record a session's question")
				return nil
			}
			question := ""
			if a.Asking {
				question = a.Question
			}
			texts.Asking(ctx, s.Identity.UserID, s.Identity.MachineID, int64(a.SessionID), question)
			announceAsking(notify, s.Identity, rs.WorkspaceID, a.Asking || rs.StillAsking)
			return nil
		case wire.OpSessionScreen:
			var sc wire.SessionScreen
			if err := json.Unmarshal(c.Body, &sc); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable session screen")
				return nil
			}
			texts.Screen(ctx, s.Identity.UserID, s.Identity.MachineID, int64(sc.SessionID), sc.Text)
			return nil
		case wire.OpAcpAgents, wire.OpAcpModels, wire.OpCustomAgents, wire.OpAcpGateway, wire.OpAgentSignIn, wire.OpStopResult:
			// A reply to an on-demand lookup or a stop, correlated by id
			// with whatever REST request sent it — never something this
			// dispatcher itself acts on. A reply nothing is waiting for is a
			// stray, not a bug: the request could have already timed out.
			if !relay.Deliver(c) {
				zlog.Debug().Str("op", string(c.Op)).Int64("machine_id", s.Identity.MachineID).
					Msg("[machine] a reply arrived with nothing waiting for it")
			}
			return nil
		default:
			// An op from a newer daemon. Ignored, not fatal.
			return nil
		}

		var st wire.SessionState
		if err := json.Unmarshal(c.Body, &st); err != nil {
			zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] unreadable session state")
			return nil
		}

		req := entity.UpdateSessionStateRequest{
			SessionID: monoflake.ID(int64(st.SessionID)).String(),
			MachineID: s.Identity.MachineID,
			// From the authenticated socket, never the payload — the same rule
			// the heartbeat follows. It is what lets the controller find the
			// session's workspace in order to count it.
			UserID:   monoflake.ID(s.Identity.UserID).String(),
			Status:   st.State,
			ExitCode: st.ExitCode,
			Error:    st.Error,
			// A restored session is a new process with a new terminal: same
			// kind, same folder, same arguments, and none of the scrollback.
			// Recorded so the panel can say so rather than leaving somebody
			// wondering why their terminal is empty.
			Restored: st.Restored,
		}
		// Only a terminal state ends a session. Writing an end time for
		// "running" would make every session look finished the moment it
		// started.
		if machine.SessionTerminal(st.State) {
			now := time.Now()
			req.EndedAt = &now
			req.QuestionEnded = func(workspaceID string) { announceAsking(notify, s.Identity, workspaceID, false) }
			req.NoAnswerEnded = func(workspaceID string) {
				announceNoAnswer(notify, s.Identity, entity.NoAnswer{WorkspaceID: workspaceID})
			}
		}
		if held {
			if !machine.SessionTerminal(st.State) {
				return nil
			}
			req.OnlyStopAsked = true
			if err := rec.UpdateSessionState(ctx, req); err != nil {
				line := zlog.Warn()
				if errors.Is(err, entity.ErrNotFound) {
					line = zlog.Debug()
				}
				line.Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] a held machine's session state was not recorded")
				return nil
			}
			texts.Answered(s.Identity.MachineID, int64(st.SessionID))
			announceSession(notify, s.Identity, req, st)
			return nil
		}
		if req.EndedAt != nil {
			texts.Answered(s.Identity.MachineID, int64(st.SessionID))
		}
		var elsewhere bool
		ended := again.RecordState(ctx, s.Identity, int64(st.SessionID), req, func(ctx context.Context, req entity.UpdateSessionStateRequest) error {
			err := rec.UpdateSessionState(ctx, req)
			elsewhere = errors.Is(err, entity.ErrOtherMachine)
			return err
		})
		// Another machine's session: nothing of the report is used.
		if elsewhere {
			return nil
		}
		// The folder a daemon made for a fork is the fork's from now on.
		if st.State == machine.SessionRunning && st.Dir != "" {
			if err := rec.RecordForkDirectory(ctx, entity.RecordForkDirectoryRequest{
				UserID: req.UserID, MachineID: s.Identity.MachineID, SessionID: req.SessionID, Dir: st.Dir,
			}); err != nil {
				zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] could not record the fork's folder")
			}
		}
		announceSession(notify, s.Identity, req, st)
		if ended != nil {
			again.Start(s.Identity, *ended, sessionAnnouncer(notify, s.Identity))
		}
		return nil
	}
}

// recordMetrics stores what a machine said about itself.
//
// The machine id comes from the authenticated socket and never from the
// payload: a daemon may only ever describe itself, and a heartbeat claiming
// another machine's id is the one thing this must not honour.
func recordMetrics(ctx context.Context, rec daemonRecorder, machineID int64, hb wire.Heartbeat) {
	disks := make([]entity.MachineDiskView, 0, len(hb.Disks))
	for _, d := range hb.Disks {
		disks = append(disks, entity.MachineDiskView{Mount: d.Mount, Total: d.Total, Free: d.Free})
	}
	err := rec.RecordMachineMetrics(ctx, entity.RecordMachineMetricsRequest{
		MachineID:    machineID,
		MemTotal:     hb.MemTotal,
		MemAvailable: hb.MemAvailable,
		CPUPercent:   hb.CPUPercent,
		LoadAvg:      hb.LoadAvg,
		UptimeSec:    hb.UptimeSec,
		Disks:        disks,
		ReportedAt:   time.Now(),
		Caps:         daemonCaps(hb.Caps),
	})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", machineID).Msg("[machine] could not record metrics")
	}
}

// daemonCaps reads the caps a heartbeat reports, nil from a daemon that
// reports none.
func daemonCaps(c *wire.SessionCaps) *entity.DaemonCaps {
	if c == nil {
		return nil
	}
	return &entity.DaemonCaps{
		PerProfile:     c.PerProfile,
		PerProfileFrom: entity.ParseDaemonCapSource(c.PerProfileFrom),
		PerMachine:     c.PerMachine,
		PerMachineFrom: entity.ParseDaemonCapSource(c.PerMachineFrom),
	}
}

// sendSessionLimit sends a daemon the limit its account has there: on hello,
// and on a heartbeat whose caps show it applies another. That heartbeat is
// what reaches a daemon whose socket another instance held when the machine's
// cap changed. It returns the limits, nil when they could not be read.
func sendSessionLimit(ctx context.Context, rec daemonRecorder, id machine.Identity, send func(wire.Frame) error, has *wire.SessionCaps) *entity.MachineSessionLimitResponse {
	res, err := rec.MachineSessionLimit(ctx, entity.MachineSessionLimitRequest{MachineID: id.MachineID, UserID: id.UserID})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not read the machine's session limit")
		return nil
	}
	if has != nil && has.PerProfileFrom == wire.CapFromServer && has.PerProfile == res.Limit {
		return res
	}
	if err := send(machine.SessionLimitFrame(res.Limit)); err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not send the session limit; sent again at the next heartbeat")
	}
	return res
}

// releaseNumber is how agentrqd writes a release.
var releaseNumber = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

// tokenNotKept takes back the token this connection was sent, which its daemon
// could not store, and tells the machine's page.
func tokenNotKept(ctx context.Context, rec daemonRecorder, s *machine.Session, notify notifier) error {
	hash := s.SentTokenHash()
	if hash == "" {
		return nil
	}
	given, err := rec.MachineTokenNotKept(ctx, entity.MachineTokenNotKeptRequest{
		MachineID: s.Identity.MachineID, UserID: s.Identity.UserID, TokenHash: hash,
	})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] could not take back the token it did not keep; tried again at the next heartbeat")
		s.MarkTokenNotKept() // the daemon says it once
		return nil
	}
	s.ForgetTokenSent()
	if _, err := checkMachine(ctx, rec, s); err != nil {
		return err
	}
	// Nothing taken back: a newer decision stands, and no page is told.
	if given && s.Held() && notify != nil {
		notify(monoflake.ID(s.Identity.UserID).String(), eventbus.Event{
			Type: "machine.updated",
			Payload: map[string]any{
				"id":                monoflake.ID(s.Identity.MachineID).String(),
				"needsConfirmation": true,
				"tokenNotKept":      true,
			},
		})
	}
	return nil
}

// checkMachine reports whether to go on with what a daemon said: not while its
// machine is held, when nothing is sent to it either, nor right after it was
// sent a new token, as it connects again with that.
func checkMachine(ctx context.Context, rec daemonRecorder, s *machine.Session) (bool, error) {
	line := zlog.With().Int64("machine_id", s.Identity.MachineID).Logger()
	holds := s.Holds()
	rs, err := rec.MachineCredential(ctx, entity.MachineCredentialRequest{
		MachineID: s.Identity.MachineID, UserID: s.Identity.UserID, From: s.Identity.From,
		TokenHash: s.Identity.TokenHash,
		// Once a connection: another made meanwhile would end the one it is
		// saving.
		CanKeep: s.HasCapability(wire.CapabilityRenewToken) && !s.TokenSent(),
	})
	if machine.Revoked(err) {
		return false, err
	}
	if err != nil {
		line.Warn().Err(err).Msg("[machine] could not check the machine's credential; asked again at the next heartbeat")
		return !s.Held(), nil
	}
	if rs.Stale {
		s.HoldStale()
		return false, machine.ErrUnknownToken
	}
	letIn := s.SetHeld(rs.Held, holds)
	if rs.Token == "" || rs.Held {
		if letIn {
			if err := s.Accept(); err != nil {
				line.Warn().Err(err).Msg("[machine] could not say the machine is accepted; said again at the next heartbeat")
			}
		}
		return letIn, nil
	}
	// Sent though a newer answer holds the machine: it is stored as sent.
	if err := s.Send(machine.RenewTokenFrame(rs.Token)); err != nil {
		line.Warn().Err(err).Msg("[machine] could not send the new token")
		return letIn, nil
	}
	s.MarkTokenSent(rs.Token)
	return false, nil
}

// recordActivity stores what the heartbeat said of each session's terminal,
// turning its idle seconds into a time on this server's clock.
func recordActivity(ctx context.Context, rec daemonRecorder, machineID int64, activity []wire.SessionActivity, now time.Time) []entity.NoAnswer {
	if len(activity) == 0 {
		return nil
	}
	sessions := make([]entity.SessionActivity, 0, len(activity))
	for _, a := range activity {
		sessions = append(sessions, entity.SessionActivity{
			SessionID:     int64(a.SessionID),
			LastOutputAt:  now.Add(-time.Duration(a.IdleSec) * time.Second),
			UsageLimited:  a.UsageLimited,
			UsageResetsAt: a.ResetsAt,
			Quiet:         a.Quiet,
			At:            now,
		})
	}
	rs, err := rec.RecordSessionActivity(ctx, entity.RecordSessionActivityRequest{MachineID: machineID, Sessions: sessions})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", machineID).Msg("[machine] could not record session activity")
		return nil
	}
	return rs.NoAnswer
}

// announceNoAnswer tells a workspace's pages whether its agent answers.
func announceNoAnswer(notify notifier, id machine.Identity, n entity.NoAnswer) {
	if notify == nil {
		return
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{
		Type:    "agent.noAnswer",
		Payload: map[string]any{"workspaceId": n.WorkspaceID, "noAnswerSince": n.Since, "noAnswerSessionId": n.SessionID, "noAnswerTaskIds": n.TaskIDs},
	})
}

// reconcile ends the sessions this machine is no longer running, announces
// those the server took back after the machine was away, and asks the daemon
// to kill those it would not.
//
// A daemon that restarted comes back supervising nothing, and the rows it left
// behind would otherwise sit as "running" forever and block the workspace's
// next launch. Scoped to the machine on the socket, so a daemon can only
// correct its own.
//
// scoped is a daemon whose list is this machine's alone; see
// wire.CapabilityProfileSessions.
func reconcile(ctx context.Context, rec daemonRecorder, id machine.Identity, scoped bool, send func(wire.Frame) error, notify notifier, again *agentlaunch.Restarter, running []uint64) {
	ids := make([]int64, 0, len(running))
	for _, sid := range running {
		ids = append(ids, int64(sid))
	}
	// Left to the next report when it cannot be read: reconciling without it
	// forgets agents that were to be started again.
	key, err := again.TokenKey(ctx, monoflake.ID(id.UserID).String())
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not read the account's number; reconciled at the next report")
		return
	}
	res, err := rec.ReconcileSessions(ctx, entity.ReconcileSessionsRequest{
		MachineID: id.MachineID,
		UserID:    id.UserID,
		Running:   ids,
		Scoped:    scoped,
		TokenKey:  key,
		InUse:     again.InUse,
	})
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not reconcile sessions")
		return
	}
	for _, v := range res.Resumed {
		zlog.Info().Int64("machine_id", id.MachineID).Str("session", v.ID).Msg("[machine] took back a session after the machine was away")
		announceSession(notify, id, entity.UpdateSessionStateRequest{SessionID: v.ID}, wire.SessionState{State: v.Status})
	}
	for _, sid := range res.Stop {
		zlog.Warn().Int64("machine_id", id.MachineID).Int64("session", sid).
			Msg("[machine] stopping a session the server would not take back")
		machine.StopSession(id.MachineID, sid, send)
	}
	again.Reconciled(ctx, id, res, send, sessionAnnouncer(notify, id))
}

// recordAvailable stores what a daemon says it could update to.
//
// An offer and nothing more: the panel shows it and somebody decides. Storing
// it rather than only announcing it is what lets the machines page still say
// "update available" when it is opened an hour later.
func recordAvailable(ctx context.Context, rec daemonRecorder, id machine.Identity, version string, notify notifier) {
	if err := rec.RecordAvailableVersion(ctx, entity.RecordAvailableVersionRequest{
		MachineID: id.MachineID,
		Version:   version,
	}); err != nil {
		zlog.Warn().Err(err).Int64("machine_id", id.MachineID).Msg("[machine] could not record the available version")
		return
	}
	if notify == nil {
		return
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{
		Type: "machine.updated",
		Payload: map[string]any{
			"id":               monoflake.ID(id.MachineID).String(),
			"availableVersion": version,
		},
	})
}

// announceVersion tells the browser what a machine is now running, and that
// it is online: a page showing it offline flips the moment `agentrqd serve`
// connects, rather than at the next reload.
func announceVersion(notify notifier, id machine.Identity, version string) {
	if notify == nil || version == "" {
		return
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{
		Type: "machine.updated",
		Payload: map[string]any{
			"id":      monoflake.ID(id.MachineID).String(),
			"version": version,
			"online":  true,
		},
	})
}

// announceHeld tells the browser that a machine waits to be confirmed: it says
// nothing more of itself to an open page.
func announceHeld(notify notifier) func(machine.Identity) {
	return func(id machine.Identity) {
		notify(monoflake.ID(id.UserID).String(), eventbus.Event{
			Type:    "machine.updated",
			Payload: map[string]any{"id": monoflake.ID(id.MachineID).String(), "needsConfirmation": true},
		})
	}
}

// sessionAnnouncer announces the states of a machine's sessions that no frame
// of its daemon carried.
func sessionAnnouncer(notify notifier, id machine.Identity) agentlaunch.Announce {
	return func(sessionID string, st wire.SessionState) {
		announceSession(notify, id, entity.UpdateSessionStateRequest{SessionID: sessionID}, st)
	}
}

// announceSession tells the browser a session changed state.
//
// The error travels with it. A session that failed to start is exactly the
// moment somebody needs to be told why, and the reason is not stored on the
// row — the event stream is how it reaches them.
//
// The kind travels too when the daemon said it: a sign-in is no agent, so the
// pages that show or count agents leave it out, and only its dialog follows it.
func announceSession(notify notifier, id machine.Identity, req entity.UpdateSessionStateRequest, st wire.SessionState) {
	if notify == nil {
		return
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{
		Type: "session.updated",
		Payload: map[string]any{
			"id":        req.SessionID,
			"machineId": monoflake.ID(id.MachineID).String(),
			"status":    st.State,
			"exitCode":  st.ExitCode,
			"error":     st.Error,
			"restored":  st.Restored,
			"kind":      st.Kind,
		},
	})
}

// announceMachine carries the latest metrics to whoever is watching.
//
// Sent on the heartbeat rather than read back from the database: the numbers
// that just arrived are the numbers, and a read would be a query per heartbeat
// per machine to learn what this function was already holding.
//
// limits, when the heartbeat reported caps, carry the limit that now applies.
func announceMachine(notify notifier, id machine.Identity, hb wire.Heartbeat, limits *entity.MachineSessionLimitResponse) {
	if notify == nil {
		return
	}
	disks := make([]entity.MachineDiskView, 0, len(hb.Disks))
	for _, d := range hb.Disks {
		disks = append(disks, entity.MachineDiskView{Mount: d.Mount, Total: d.Total, Free: d.Free})
	}
	payload := map[string]any{
		"id":     monoflake.ID(id.MachineID).String(),
		"online": true,
		"metrics": entity.MachineMetricsView{
			MemTotal:     hb.MemTotal,
			MemAvailable: hb.MemAvailable,
			CPUPercent:   hb.CPUPercent,
			LoadAvg:      hb.LoadAvg,
			UptimeSec:    hb.UptimeSec,
			Disks:        disks,
			ReportedAt:   time.Now(),
		},
	}
	if limits != nil {
		payload["sessionLimit"] = limits.Applied
		payload["sessionLimitFrom"] = limits.From
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{Type: "machine.updated", Payload: payload})
}

// announceAsking tells the workspace's pages that its agent's question waits on
// its terminal, or no longer does, so the terminal's icon can say so.
func announceAsking(notify notifier, id machine.Identity, workspaceID string, asking bool) {
	if notify == nil || workspaceID == "" {
		return
	}
	notify(monoflake.ID(id.UserID).String(), eventbus.Event{
		Type:    "agent.asking",
		Payload: map[string]any{"workspaceId": workspaceID, "asking": asking},
	})
}

// compile-time check that the CRUD controller satisfies the narrow interface.
var _ daemonRecorder = crud.Controller(nil)
