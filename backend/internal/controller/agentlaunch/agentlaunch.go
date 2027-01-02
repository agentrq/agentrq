// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package agentlaunch starts and stops a workspace's agent on a machine. The
// web launch form and the supervisor's launchAgent and stopAgent all run this
// one flow, so neither can skip a gate the other keeps.
package agentlaunch

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// mcpServerName is the entry written into .mcp.json and what `server:<name>`
// refers to on the command line.
//
// Matches the repository's own .mcp.json, so a machine that already has one
// configured by hand keeps working rather than acquiring a second entry
// pointing at the same place.
const mcpServerName = "agentrq-workspace"

type (
	// Crud is the part of crud.Controller a launch or a stop uses.
	Crud interface {
		GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
		ActiveSessionForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.SessionView, error)
		ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error)
		GetMachine(ctx context.Context, req entity.GetMachineRequest) (*entity.GetMachineResponse, error)
		CreateSession(ctx context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error)
		GetSession(ctx context.Context, req entity.GetSessionRequest) (*entity.GetSessionResponse, error)
		MarkSessionRestarting(ctx context.Context, userID, sessionID, holder string, stopAsked bool, hold time.Duration) (bool, error)
		AbandonRestart(ctx context.Context, sessionID, holder string)
		UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error
		RecordTelemetry(ctx context.Context, rq entity.RecordTelemetryRequest) error
		RecordSessionKill(ctx context.Context, req entity.RecordSessionKillRequest)
		RecordStopAsked(ctx context.Context, userID, sessionID string)
		ClaimRestart(ctx context.Context, sessionID, holder string, hold time.Duration) (bool, error)
		ReleaseRestart(ctx context.Context, sessionID, holder string)
		ForgetRestarts(ctx context.Context, userID, workspaceID, agent string)
		RecordSessionOptions(ctx context.Context, req entity.RecordSessionOptionsRequest) error
		CountRunningAgents(ctx context.Context, userID string) (int, error)
	}

	// Agents answers whether an agent is talking to a workspace right now:
	// any agent, or one named as a launch names it.
	Agents interface {
		IsAgentConnected(workspaceID int64) bool
		IsAgentConnectedAs(workspaceID int64, agent string) bool
	}

	// Tokens mints the credentials the agent connects with: the workspace's,
	// and the supervisor's for the supervisor workspace.
	Tokens interface {
		CreateLaunchToken(userID, workspaceID string, number int64) (string, error)
		CreateSupervisorLaunchToken(userID string, by auth.Member, workspaceID string, number int64) (string, error)
	}

	// Launcher starts and stops agents. Machines may be nil on a server that
	// holds no machine connections; every launch is then refused.
	Launcher struct {
		Crud     Crud
		Agents   Agents
		Machines *machinectrl.Registry
		Tokens   Tokens
		// URLs builds the MCP server addresses an agent is given.
		URLs hosts.Deployment
		// ACPEnabled says whether this server offers native ACP of a version
		// ("1"). Nil offers none.
		ACPEnabled func(version string) bool
		// TokenKey is the fingerprint of the secret Tokens signs with, kept
		// on each session.
		TokenKey string
		// Number is the account's number an agent's token is made under, as
		// it is now; nil, 0 for every account.
		Number func(ctx context.Context, userID string) (int64, error)
		// AgainWait and AgainPoll are StartAgain's; zero, its defaults.
		AgainWait, AgainPoll time.Duration
		// EndWait and EndPoll are how long, and how often, a restart looks
		// for the old agent's end; zero, its defaults.
		EndWait, EndPoll time.Duration
		// License limits the agents one account runs at once; nil, none.
		License license.Limiter

		// launching holds the workspaces, and with several agents allowed the
		// agents, with a launch between its checks and its session row, on
		// this instance.
		mu        sync.Mutex
		launching map[launchKey]struct{}
		// starting counts each user's launches in flight past the
		// license's agent limit, which the session rows do not show yet.
		starting map[string]int
		// turns holds each machine's launch between its count of the
		// machine's sessions and its own row, and how many wait for it.
		turns map[int64]*turn
	}

	turn struct {
		held    chan struct{}
		waiting int
	}

	// launchKey is what one launch at a time holds: a workspace, and the
	// agent when a workspace may run several.
	launchKey struct {
		workspaceID int64
		agent       string
	}

	// Request is one launch: which agent, in which workspace, on which
	// machine. IDs are base62.
	Request struct {
		UserID      string
		WorkspaceID string
		MachineID   string
		Kind        string
		Model       string
		Effort      string
		Autocompact string
		Agent       string
		// Mode is the session mode an ACP gateway's agent opens its sessions
		// in, blank for the agent's own.
		Mode string
		// AllowUnverified is the person's consent to the acp-gateway installing
		// an agent the registry publishes no checksum for.
		AllowUnverified bool
		// ACPVersion is the ACP version the acp-gateway runs: "1", the only
		// one, or blank for it.
		ACPVersion string
		Cols       uint16
		Rows       uint16
		// startedFor is why an ended session is started again, as logged.
		startedFor string
		// checkFork only refuses what a launch in a new fork of the workspace
		// would: nothing is made or started.
		checkFork bool
	}

	// StopRequest names the workspace whose agent to stop, and which agent
	// (entity.SessionAgent); blank stops every one. IDs are base62.
	StopRequest struct {
		UserID      string
		WorkspaceID string
		Agent       string
	}
)

func busy(message string) error { return entity.NewLaunchError(entity.ErrLaunchBusy, message) }

// Launch starts an agent for a workspace on a chosen machine.
//
// The gates here are the substance, and their order is deliberate: everything
// that can refuse does so before a session row exists or a frame is sent, so a
// refused launch leaves nothing behind to clean up.
func (l *Launcher) Launch(ctx context.Context, rq Request) (*entity.CreateSessionResponse, error) {
	return l.launch(ctx, rq, nil, nil)
}

// launch is Launch, asking wanted, when set, once the session's row is there
// whether to start it still: nil to go on. old, when set, is the running
// session this one restarts: it takes old's place, which is checked and kept
// before old is stopped.
func (l *Launcher) launch(ctx context.Context, rq Request, wanted func() error, old *replacing) (*entity.CreateSessionResponse, error) {
	workspaceID := monoflake.IDFromBase62(rq.WorkspaceID).Int64()
	machineID := monoflake.IDFromBase62(rq.MachineID).Int64()
	if workspaceID == 0 || machineID == 0 {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace and a machine to launch an agent")
	}
	// A sign-in is no agent, and names a way to sign in: SignIn starts it.
	if rq.Kind == model.SessionKindACPLogin {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "sign an agent in from its sign-in, not as a launch")
	}

	// Access first: everything below leaks something about the workspace.
	ws, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: rq.UserID})
	if err != nil {
		return nil, err
	}

	if rq.checkFork {
		if ws.Workspace.ForkOfID != 0 {
			return nil, entity.NewForkError(entity.ErrForkOfFork, "a fork cannot be forked")
		}
		ws.Workspace.ForkOfID = workspaceID // as the fork's own row would say
	}

	// Which agent, as a launch, the picker and a task name it. With several
	// agents allowed, every check below is about this one; else about any.
	agent := entity.SessionAgent(rq.Kind, rq.Agent)
	key := launchKey{workspaceID: workspaceID}
	if entity.SeveralAgents {
		key.agent = agent
	}

	// The checks below and the session row are separate steps, so two
	// launches at once would both pass them. A supervisor can send parallel
	// calls, which makes that easy to hit. Held per workspace (and agent) on
	// this instance; a launch on another instance still relies on the row.
	// A check for a fork starts nothing in the workspace it asks about.
	if !rq.checkFork {
		if !l.claim(key) {
			if old != nil {
				return nil, busy(entity.NotRestartable)
			}
			return nil, busy("this workspace already has " + agentWord(key.agent) + " starting")
		}
		defer l.release(key)
	}

	// A restart adds no agent: the one it replaces is what is there.
	if old == nil && !rq.checkFork {
		if err := l.vacant(ctx, rq, workspaceID, key.agent); err != nil {
			return nil, err
		}
	}

	root, err := l.root(ctx, ws, rq.UserID)
	if err != nil {
		return nil, err
	}
	dir, fork, err := folder(ws.Workspace, root)
	if err != nil {
		return nil, err
	}

	// One restarted has its place already. One started again does not: it
	// ended, and another may run in its stead.
	if max := license.LimitsOf(ctx, l.License).MaxRunningAgentsPerUser; max > 0 && old == nil {
		n, err := l.Crud.CountRunningAgents(ctx, rq.UserID)
		if err != nil {
			return nil, err
		}
		// The account's launches in flight count too, or parallel launches
		// in its workspaces would all pass the same count.
		if n, ok := l.holdSeat(rq.UserID, n, max); !ok {
			return nil, busy(fmt.Sprintf("%d agents already running or starting on your machines, and this server's license allows %d at once", n, max))
		}
		defer l.freeSeat(rq.UserID)
	}
	// Launches at once in several workspaces would all pass the same count, so
	// a machine takes them one at a time until each has its row. A restart
	// adds none. On this instance; past it, agentrqd refuses the extra ones.
	hasRow := func() {}
	if old == nil {
		if hasRow, err = l.takeTurn(ctx, machineID); err != nil {
			return nil, err
		}
		defer hasRow()
	}
	// A restart stops an agent on the strength of the count, so a count that
	// failed refuses it rather than reading as nothing running.
	machine, err := l.Crud.GetMachine(ctx, entity.GetMachineRequest{UserID: rq.UserID, MachineID: rq.MachineID, NeedSessions: old != nil})
	if err != nil {
		return nil, err
	}
	if !machine.Machine.Enabled {
		return nil, busy("that machine is disabled")
	}
	if machine.Machine.NeedsConfirmation {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "confirm that machine on its page first")
	}
	// agentrqd holds the same limit, and an older one may hold a lower cap of
	// its own: so a restart over the limit, which that would refuse once the
	// old agent ended, is refused here.
	running := machine.Machine.Sessions
	if old != nil && old.MachineID == rq.MachineID {
		running--
	}
	if limit := machine.Machine.SessionLimit; limit > 0 && running >= limit {
		return nil, busy(fmt.Sprintf("%d agents already running on this machine, and the limit is %d",
			machine.Machine.Sessions, limit))
	}
	// Refused here rather than sent and silently dropped: a launch that
	// goes nowhere and reports success is worse than one that fails.
	if l.Machines == nil {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnavailable,
			"machine connections are not available on this server")
	}
	// The checks below are of this connection, and the start goes out on it.
	conn, err := l.Machines.Get(machineID)
	if err != nil {
		return nil, busy("that machine is not connected")
	}
	// An agentrqd that predates forks ignores the fork field: the agent
	// would run in the parent's folder and connect as the parent. The
	// version floor catches a build that says the capability early.
	if fork != nil && (!l.Machines.HasCapability(machineID, wire.CapabilityFork) ||
		!wire.VersionAtLeast(machine.Machine.Version, wire.MinForkVersion)) {
		return nil, busy("update agentrqd on this machine to run a fork (it needs " + wire.MinForkVersion + " or newer)")
	}
	// Its folder may be half made, and the daemon answers a stop before it
	// has finished with it: the new one would be given what is being removed.
	if fork != nil && old != nil && old.Status == machinectrl.SessionStarting {
		return nil, busy("the fork's agent is still starting, so it was not restarted: try again once it runs")
	}
	// An older agentrqd drops a Claude Code model and effort and starts
	// the defaults, which would look like the choice was honoured.
	if rq.Kind == "claude-code" && (rq.Model != "" || rq.Effort != "") &&
		!l.Machines.HasCapability(machineID, wire.CapabilityClaudeOptions) {
		return nil, busy("update agentrqd on this machine to choose Claude Code's model or effort, or leave both blank")
	}
	// Likewise an auto-compact window, which an older one never passes on.
	if rq.Kind == "claude-code" && rq.Autocompact != "" &&
		!l.Machines.HasCapability(machineID, wire.CapabilityAutocompact) {
		return nil, busy("update agentrqd on this machine to choose Claude Code's auto-compact window, or leave it at the default")
	}
	// The gateway speaks only native ACP, so blank is v1. An older agentrqd
	// would drop the version and start the gateway in the MCP mode this
	// server no longer serves.
	if rq.Kind == "acp-gateway" && rq.ACPVersion == "" {
		rq.ACPVersion = "1"
	}
	if rq.ACPVersion != "" {
		switch {
		case rq.Kind != "acp-gateway":
			return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "acpVersion applies only to the ACP gateway")
		case rq.ACPVersion != "1":
			return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "acpVersion must be 1")
		case !l.Machines.HasCapability(machineID, wire.CapabilityACPVersion):
			return nil, busy("update agentrqd on this machine to start the ACP gateway")
		case l.ACPEnabled == nil || !l.ACPEnabled(rq.ACPVersion):
			return nil, busy("native ACP v" + rq.ACPVersion + " is turned off on this server")
		}
	}

	start := wire.StartSession{
		Kind:            rq.Kind,
		Dir:             dir,
		Fork:            fork,
		ServerName:      mcpServerName,
		Workspace:       ws.Workspace.Name,
		Model:           rq.Model,
		Effort:          rq.Effort,
		Autocompact:     rq.Autocompact,
		Agent:           rq.Agent,
		Mode:            rq.Mode,
		AllowUnverified: rq.AllowUnverified,
		ACPVersion:      rq.ACPVersion,
		Cols:            rq.Cols,
		Rows:            rq.Rows,
	}

	if rq.checkFork || old != nil && old.check {
		return nil, nil
	}

	// The credential is minted only once everything else has passed: a
	// token created and then discarded by a later refusal is a token that
	// existed for no reason.
	//
	// Both kinds read it. That is easy to get wrong — the gateway takes
	// its model and agent on the command line, so it looks self-contained
	// — and getting it wrong is not subtle from the outside: the gateway
	// starts, says it cannot find its config, and dies.
	// Read once: raised meanwhile, the agent is refused and started again.
	var number int64
	if l.Number != nil {
		if number, err = l.Number(ctx, rq.UserID); err != nil {
			return nil, err
		}
	}
	token, err := l.Tokens.CreateLaunchToken(rq.UserID, rq.WorkspaceID, number)
	if err != nil {
		zlog.Error().Err(err).Msg("[launch] mint workspace token")
		return nil, err
	}
	// The token is a query parameter in the URL, which is why this value
	// travels in a frame and never in an argv or a log line.
	start.MCPURL = l.URLs.WorkspaceMCPURL() + "?token=" + token

	// The supervisor workspace works across every other one, and so does a
	// fork of it, so their agents get the account-wide server as well. The
	// token names the workspace launched, the fork and not its parent, and
	// ends with it. Decided here and nowhere else: the daemon writes the entry
	// when it is given a URL and works none of this out from the workspace's
	// name.
	if root.IsSupervisor() {
		coreToken, err := l.Tokens.CreateSupervisorLaunchToken(rq.UserID, "", rq.WorkspaceID, number)
		if err != nil {
			zlog.Error().Err(err).Msg("[launch] mint supervisor token")
			return nil, err
		}
		start.CoreMCPURL = l.URLs.CoreMCPURL() + "?token=" + coreToken
	}

	var replaces, holder string
	// The old agent keeps its row, and its place, until its machine says it
	// has ended.
	if old != nil {
		replaces, holder = old.ID, rand.Text()
		// Past the wait for its end, so no other restart begins meanwhile.
		wait, _ := l.endWaits()
		marked, err := l.Crud.MarkSessionRestarting(ctx, rq.UserID, old.ID, holder, old.StopAsked, 2*wait)
		if err != nil {
			return nil, err
		}
		if !marked {
			return nil, busy(entity.NotRestartable)
		}
		// From here the restart goes through though who asked has gone, as an
		// agent restarting itself does.
		ctx = context.WithoutCancel(ctx)
		// Once the new one is in its place there is no mark to take off, and
		// this changes nothing.
		defer l.Crud.AbandonRestart(ctx, old.ID, holder)
		// A connection that came since is one the checks were not made of.
		switch now, err := l.Machines.Get(machineID); {
		case err != nil:
			return nil, busy("that machine is not connected")
		case now != conn:
			return nil, busy("that machine reconnected meanwhile, so the agent was not restarted: try again")
		}
		if err := l.end(ctx, rq.UserID, &old.SessionView); err != nil {
			return nil, err
		}
		// The daemon may have reconnected meanwhile, as another version.
		if now, _ := l.Machines.Get(machineID); now != conn {
			return nil, busy("the agent was stopped, but its machine reconnected meanwhile, so it was not started again: start it from its workspace")
		}
	}

	session, err := l.Crud.CreateSession(ctx, entity.CreateSessionRequest{
		Replaces:       replaces,
		ReplacesHolder: holder,
		UserID:         rq.UserID,
		MachineID:      rq.MachineID,
		WorkspaceID:    rq.WorkspaceID,
		Kind:           rq.Kind,
		Agent:          agent,
		Model:          rq.Model,
		Effort:         rq.Effort,
		Cols:           rq.Cols,
		Rows:           rq.Rows,

		Autocompact:     rq.Autocompact,
		Mode:            rq.Mode,
		AllowUnverified: rq.AllowUnverified,
		TokenKey:        sessionTokenKey(l.TokenKey, number),
		Restart:         wanted != nil,
	})
	hasRow()
	if err != nil {
		if old != nil {
			zlog.Warn().Err(err).Str("session", old.ID).Msg("[launch] stopped an agent to restart it, and could not start it again")
			return nil, busy("the agent was stopped, but could not be started again: start it from its workspace")
		}
		return nil, err
	}
	start.SessionID = uint64(monoflake.IDFromBase62(session.Session.ID).Int64())

	// A stop before the row was there could not find it; a later one does.
	if wanted != nil {
		if err := wanted(); err != nil {
			l.markSessionFailed(machineID, session.Session.ID, "not started: "+err.Error())
			return nil, err
		}
	}

	// A stop or a fork merge can find the row before the machine has the
	// start, and its kill then reaches no agent. So it is looked for before the
	// start is sent, and again after, when a kill behind it ends the agent.
	stopped := func() (gone, asked bool) {
		got, err := l.Crud.GetSession(context.WithoutCancel(ctx), entity.GetSessionRequest{UserID: rq.UserID, SessionID: session.Session.ID})
		return errors.Is(err, entity.ErrNotFound), err == nil && got.Session.StopAsked
	}
	notStarted := busy("the agent was asked to stop, so it was not started")
	if gone, asked := stopped(); gone || asked {
		l.markSessionFailed(machineID, session.Session.ID, "not started: asked to stop")
		return nil, notStarted
	}

	if err := sendStart(conn, start); err != nil {
		// The row exists and the daemon never heard about it. Marking it
		// failed is what stops it sitting in "starting" forever and
		// blocking the workspace's next launch.
		l.markSessionFailed(machineID, session.Session.ID, err.Error())
		zlog.Error().Err(err).
			Interface("start", start.Redacted()).
			Msg("[launch] could not reach the machine")
		if old != nil {
			return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable,
				"the agent was stopped, but could not be started again: could not reach that machine")
		}
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}
	// A row already gone may be a start that failed at once, which the answer
	// does not call a stop.
	if gone, asked := stopped(); gone || asked {
		machinectrl.StopSession(machineID, int64(start.SessionID), conn.Send)
		if asked {
			return nil, notStarted
		}
	}
	// This one stands in for any still waiting to be started again.
	l.Crud.ForgetRestarts(ctx, rq.UserID, rq.WorkspaceID, key.agent)
	line := auditedFor(ctx, audit.MachineTerminalStart, rq.UserID).Str("workspace_id", rq.WorkspaceID).Str("machine_id", rq.MachineID).
		Str("session_id", session.Session.ID).Str("kind", rq.Kind)
	switch {
	case wanted != nil:
		line = line.Str("cause", rq.startedFor)
	case old != nil:
		line = line.Str("cause", "restart")
	}
	line.Msg("terminal started")

	// Counted on the frame actually being sent, not on the request coming
	// in: a launch refused above never reached a machine, and a launch that
	// timed out here is a delivery failure, not a spin-up.
	// A restart is nobody's launch.
	if launchAction, ok := launchAction(rq.Kind); ok && wanted == nil && old == nil {
		if err := l.Crud.RecordTelemetry(ctx, entity.RecordTelemetryRequest{
			Action:      launchAction,
			WorkspaceID: workspaceID,
			UserID:      rq.UserID,
		}); err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", workspaceID).
				Str("kind", rq.Kind).
				Msg("agent launch happened but was not counted")
		}
	}

	return session, nil
}

// vacant refuses a launch into a workspace that has the agent already: agent
// names it, or is blank for any.
func (l *Launcher) vacant(ctx context.Context, rq Request, workspaceID int64, agent string) error {
	// The gate, and it is two questions rather than one.
	//
	// Checked here rather than only in the UI because two people can press
	// the button at the same moment, and only the server-side check makes
	// that race come out with one agent.
	//
	// The live connection answers "is an agent talking to this workspace
	// right now". It does not answer "has one been started and not
	// finished connecting yet", and that window is seconds long — easily
	// long enough to press the button twice, which is how two agents end
	// up sharing one .mcp.json and racing each other for the same tasks.
	// The session row answers that half, and survives a backend restart
	// into the bargain.
	connected := l.Agents.IsAgentConnected(workspaceID)
	if agent != "" {
		connected = l.Agents.IsAgentConnectedAs(workspaceID, agent)
	}
	if connected {
		return busy("this workspace already has " + agentWord(agent) + " connected")
	}
	active, err := l.Crud.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID:      rq.UserID,
		WorkspaceID: rq.WorkspaceID,
		Agent:       agent,
	})
	if err != nil {
		return err
	}
	if active != nil {
		// A held machine's agent stays until somebody confirms the machine:
		// said, or nothing tells why this is refused.
		if m, err := l.Crud.GetMachine(ctx, entity.GetMachineRequest{UserID: rq.UserID, MachineID: active.MachineID}); err == nil && m.Machine.NeedsConfirmation {
			return busy("this workspace already has " + agentWord(agent) + " on " + m.Machine.Name + ", which waits to be confirmed on its page")
		}
		return busy("this workspace already has " + agentWord(agent) + " " + active.Status + " on a machine")
	}
	return nil
}

// root is the parent of a fork, and any other workspace itself.
func (l *Launcher) root(ctx context.Context, ws *entity.GetWorkspaceResponse, userID string) (entity.Workspace, error) {
	if ws.Workspace.ForkOfID == 0 {
		return ws.Workspace, nil
	}
	parent, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: ws.Workspace.ForkOfID, UserID: userID})
	if err != nil {
		return entity.Workspace{}, err
	}
	return parent.Workspace, nil
}

// folder is where the agent of ws, whose root is root, runs. Empty means the
// person has to choose one — never guessed, and never defaulted to wherever
// the daemon happens to live.
//
// A fork runs in a folder the daemon makes from its parent's, so it is the
// parent's that has to be set; fork names the folder to make.
func folder(ws, root entity.Workspace) (string, *wire.ForkSpec, error) {
	dir := root.WorkingDirectory
	if ws.ForkOfID != 0 {
		if ws.MadeFromDirectory != "" {
			dir = ws.MadeFromDirectory
		}
		if dir == "" {
			return "", nil, entity.NewLaunchError(entity.ErrLaunchNoFolder,
				"set "+root.Name+"'s working directory before launching an agent in its fork")
		}
		return dir, &wire.ForkSpec{ID: monoflake.ID(ws.ID).String(), From: dir}, nil
	}
	if dir == "" {
		return "", nil, entity.NewLaunchError(entity.ErrLaunchNoFolder,
			"set this workspace's working directory before launching an agent")
	}
	return dir, nil, nil
}

// agentWord names the agent a refusal is about: the one asked for, or any.
func agentWord(agent string) string {
	if agent == "" {
		return "an agent"
	}
	return agent
}

// claim reports whether this call may launch, and marks the key taken until
// release.
func (l *Launcher) claim(key launchKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, taken := l.launching[key]; taken {
		return false
	}
	if l.launching == nil {
		l.launching = map[launchKey]struct{}{}
	}
	l.launching[key] = struct{}{}
	return true
}

func (l *Launcher) release(key launchKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.launching, key)
}

// takeTurn waits for the launches before this one on a machine to have their
// rows, or for ctx. What it returns ends the turn, once however often called.
func (l *Launcher) takeTurn(ctx context.Context, machineID int64) (func(), error) {
	l.mu.Lock()
	t := l.turns[machineID]
	if t == nil {
		if l.turns == nil {
			l.turns = map[int64]*turn{}
		}
		t = &turn{held: make(chan struct{}, 1)}
		l.turns[machineID] = t
	}
	t.waiting++
	l.mu.Unlock()

	leave := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if t.waiting--; t.waiting == 0 {
			delete(l.turns, machineID)
		}
	}
	select {
	case t.held <- struct{}{}:
		return sync.OnceFunc(func() { <-t.held; leave() }), nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

// holdSeat takes one of a user's running-agent seats for a launch in flight,
// unless the running agents and the launches already in flight fill them; it
// answers how many those are. Held on this instance; a launch that has just
// written its session row may count twice until freeSeat, never not at all.
func (l *Launcher) holdSeat(userID string, running, max int) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := running + l.starting[userID]
	if n >= max {
		return n, false
	}
	if l.starting == nil {
		l.starting = map[string]int{}
	}
	l.starting[userID]++
	return n, true
}

func (l *Launcher) freeSeat(userID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.starting[userID]--; l.starting[userID] <= 0 {
		delete(l.starting, userID)
	}
}

// Stop stops a workspace's agents: the one rq.Agent names, else every one. It
// answers the newest session it stopped, or nil when none was running on a
// machine. It returns once each machine says its agent ended, or, for a daemon
// too old to say, once it is asked. A machine
// that cannot be reached does not keep the others' agents running: every
// session is asked, and the first refusal is the answer.
func (l *Launcher) Stop(ctx context.Context, rq StopRequest) (*entity.SessionView, error) {
	if monoflake.IDFromBase62(rq.WorkspaceID).Int64() == 0 {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace to stop its agent")
	}
	// One waiting to be started again is stopped too: nothing shows it running.
	// And again once every session is asked: one may have ended, and be
	// waiting, since the first.
	l.Crud.ForgetRestarts(ctx, rq.UserID, rq.WorkspaceID, rq.Agent)
	defer l.Crud.ForgetRestarts(ctx, rq.UserID, rq.WorkspaceID, rq.Agent)
	// Listed again until no other shows: a restart under way may have put a new
	// session in the place of one listed, before that one was asked to stop.
	var first *entity.SessionView
	var refused error
	asked := map[string]bool{}
	for more := true; more; {
		more = false
		// Scoped to the caller, so another account's workspace reads as nothing
		// running rather than as a refusal that says it exists.
		active, err := l.Crud.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{
			UserID:      rq.UserID,
			WorkspaceID: rq.WorkspaceID,
			Agent:       rq.Agent,
		})
		if err != nil {
			return nil, err
		}
		for _, s := range active.Sessions {
			if asked[s.ID] {
				continue
			}
			asked[s.ID], more = true, true
			if first == nil {
				first = &s
			}
			if err := l.stopSession(ctx, rq.UserID, &s); err != nil && refused == nil {
				refused = err
			}
		}
	}
	if refused != nil {
		return nil, refused
	}
	return first, nil
}

// stopSession stops one session on its machine, and counts the stop unless it
// failed.
func (l *Launcher) stopSession(ctx context.Context, userID string, session *entity.SessionView) error {
	machineID := monoflake.IDFromBase62(session.MachineID).Int64()
	l.Crud.RecordStopAsked(ctx, userID, session.ID)
	err := machinectrl.Stop(ctx, l.Machines, machineID, session.ID)
	// Unanswered, the kill was sent all the same and may well have worked.
	unanswered := errors.Is(err, machinectrl.ErrStopUnanswered)
	if err != nil && !unanswered {
		var still *machinectrl.StillRunningError
		switch {
		case errors.As(err, &still):
			return entity.NewLaunchError(entity.ErrLaunchStillRunning, still.Error())
		case errors.Is(err, machinectrl.ErrNoConnections):
			return entity.NewLaunchError(entity.ErrLaunchUnavailable,
				"machine connections are not available on this server")
		case errors.Is(err, machinectrl.ErrNotConnected):
			return busy("that machine is not connected")
		}
		return entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}

	line := auditedFor(ctx, audit.MachineTerminalStop, userID).Str("workspace_id", session.WorkspaceID).Str("machine_id", session.MachineID).
		Str("session_id", session.ID)
	if unanswered {
		line = line.Bool("confirmed", false)
	}
	line.Msg("terminal stopped")
	// Counted only when it did not fail, as the web's stop is.
	l.Crud.RecordSessionKill(ctx, entity.RecordSessionKillRequest{
		UserID:      userID,
		WorkspaceID: session.WorkspaceID,
		SessionID:   session.ID,
		Kind:        session.Kind,
	})
	if unanswered {
		return entity.NewLaunchError(entity.ErrLaunchUnreachable, err.Error())
	}
	return nil
}

// Kinds are the agents this server knows how to launch and count. The daemon
// is the authority on what it can run, so the web form is not held to these;
// the supervisor's launchAgent offers exactly these.
var Kinds = []string{"claude-code", "acp-gateway"}

// launchAction resolves a launch request's kind to the telemetry action
// that counts it. The daemon is the actual authority on valid kinds
// (supervisor.Resolve); a kind neither server recognises is left uncounted
// rather than guessed at.
func launchAction(kind string) (entity.Action, bool) {
	switch kind {
	case "claude-code":
		return entity.ActionAgentLaunchClaudeCode, true
	case "acp-gateway":
		return entity.ActionAgentLaunchACPNativeV1, true
	}
	return 0, false
}

// ErrNoClaudeTerminal is a workspace with no Claude Code running in a terminal
// to type a switch into.
const ErrNoClaudeTerminal err = "no Claude Code is running in a terminal for this workspace"

// claudeModelID is what Claude Code's /model takes: an alias or a model id,
// with a context suffix such as [1m]. It is typed into a terminal, so nothing
// that could end the line or start another command passes.
var claudeModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,120}(\[[0-9a-z]{1,8}\])?$`)

// claudeEfforts are the levels Claude Code's /effort takes, as agentrqd's launch does.
var claudeEfforts = map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// ClaudeOptionRequest is one model or one effort for the Claude Code running in
// a workspace's terminal. IDs are base62.
type ClaudeOptionRequest struct {
	UserID      string
	WorkspaceID string
	Model       string
	Effort      string
}

// SetClaudeOption switches the Claude Code running in a workspace's terminal to
// another model or effort by typing /model or /effort into it, as AgentRQ types
// /clear: Claude Code's own way to switch mid-session, which it also saves as
// its default. It reports neither back, so the session keeps what was typed.
func (l *Launcher) SetClaudeOption(ctx context.Context, rq ClaudeOptionRequest) (*entity.SessionView, error) {
	var command string
	switch {
	case rq.Model != "" && rq.Effort == "" && claudeModelID.MatchString(rq.Model):
		command = "/model " + rq.Model
	case rq.Effort != "" && rq.Model == "" && claudeEfforts[rq.Effort]:
		command = "/effort " + rq.Effort
	default:
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name one model or one effort Claude Code takes")
	}
	// Claude Code's own session: another agent may be running beside it.
	session, err := l.Crud.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID: rq.UserID, WorkspaceID: rq.WorkspaceID, Agent: entity.ClaudeCodeKind,
	})
	if err != nil {
		return nil, err
	}
	if session == nil || session.Kind != "claude-code" || session.Status != machinectrl.SessionRunning {
		return nil, ErrNoClaudeTerminal
	}
	// A question open in the terminal takes the line: the Enter would answer
	// it, approving whatever it asks with the option it has highlighted.
	if session.Asking {
		return nil, entity.NewLaunchError(entity.ErrLaunchBusy, "Claude Code is waiting for an answer in its terminal: answer it there first")
	}
	// Carriage return, as Enter sends it: a newline would leave it unsent.
	frame, err := wire.SessionFrame(wire.TypeInput, uint64(monoflake.IDFromBase62(session.ID).Int64()), []byte(command+"\r"))
	if err != nil {
		return nil, err
	}
	if err := l.Machines.Send(monoflake.IDFromBase62(session.MachineID).Int64(), frame); err != nil {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "that machine is not connected")
	}
	// Typed already, so the switch stands even if keeping it fails.
	if err := l.Crud.RecordSessionOptions(ctx, entity.RecordSessionOptionsRequest{
		UserID: rq.UserID, SessionID: session.ID, Model: rq.Model, Effort: rq.Effort,
	}); err != nil {
		zlog.Warn().Err(err).Str("session", session.ID).Msg("[launch] typed a switch into Claude Code but could not record it")
	}
	if rq.Model != "" {
		session.Model = rq.Model
	} else {
		session.Effort = rq.Effort
	}
	return session, nil
}

// sendStart delivers the start request to the daemon on conn.
func sendStart(conn machinectrl.Conn, start wire.StartSession) error {
	// Neither can fail: a plain struct, and a control message with its op.
	body, _ := json.Marshal(start)
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpStartSession, Body: body})
	return conn.Send(frame)
}

// markSessionFailed records that a session never got started.
func (l *Launcher) markSessionFailed(machineID int64, sessionID, reason string) {
	now := time.Now()
	if err := l.Crud.UpdateSessionState(context.Background(), entity.UpdateSessionStateRequest{
		SessionID: sessionID,
		MachineID: machineID,
		Status:    machinectrl.SessionFailed,
		EndedAt:   &now,
		Error:     reason,
	}); err != nil {
		zlog.Error().Err(err).Str("session", sessionID).Msg("[launch] could not record the failure")
	}
}
