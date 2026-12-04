// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package agentlaunch starts and stops a workspace's agent on a machine. The
// web launch form and the supervisor's launchAgent and stopAgent all run this
// one flow, so neither can skip a gate the other keeps.
package agentlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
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

// SupervisorWorkspaceName is the workspace that also gets the account-wide
// server, matching the one created for every new account in
// `controller/crud/user.go` and the same exact-name rule the setup tab applies.
//
// A person can rename a workspace to this, and that is allowed: what it buys
// them is a second entry pointing at a server their own account already owns
// and which authenticates them separately.
const SupervisorWorkspaceName = "supervisor"

type (
	// Crud is the part of crud.Controller a launch or a stop uses.
	Crud interface {
		GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
		ActiveSessionForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.SessionView, error)
		ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error)
		GetMachine(ctx context.Context, req entity.GetMachineRequest) (*entity.GetMachineResponse, error)
		CreateSession(ctx context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error)
		UpdateSessionState(ctx context.Context, req entity.UpdateSessionStateRequest) error
		RecordTelemetry(ctx context.Context, rq entity.RecordTelemetryRequest) error
		RecordSessionKill(ctx context.Context, req entity.RecordSessionKillRequest)
		RecordSessionOptions(ctx context.Context, req entity.RecordSessionOptionsRequest) error
		RecordAgentSignIn(ctx context.Context, req entity.RecordAgentSignInRequest)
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
		CreateMCPToken(userID, workspaceID, tokenType string) (string, error)
		CreateSupervisorLaunchToken(userID, workspaceID string) (string, error)
	}

	// Launcher starts and stops agents. Machines may be nil on a server that
	// holds no machine connections; every launch is then refused.
	Launcher struct {
		Crud     Crud
		Agents   Agents
		Machines *machinectrl.Registry
		Tokens   Tokens
		URLs     URLs
		// ACPEnabled says whether this server offers native ACP of a version
		// ("1"). Nil offers none.
		ACPEnabled func(version string) bool

		// launching holds the workspaces, and with several agents allowed the
		// agents, with a launch between its checks and its session row, on
		// this instance.
		mu        sync.Mutex
		launching map[launchKey]struct{}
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
		// AllowUnverified is the person's consent to the acp-gateway installing
		// an agent the registry publishes no checksum for.
		AllowUnverified bool
		// ACPVersion is the ACP version the acp-gateway runs: "1", the only
		// one, or blank for it.
		ACPVersion string
		Cols       uint16
		Rows       uint16
	}

	// SignInRequest signs an ACP agent in on a machine with one of its login
	// methods, or with no Method installs it there. A blank MachineID is the
	// machine running the workspace's agent; MethodType is the method's type,
	// for counting. IDs are base62.
	SignInRequest struct {
		UserID          string
		WorkspaceID     string
		MachineID       string
		Agent           string
		Method          string
		MethodType      string
		AllowUnverified bool
		Cols            uint16
		Rows            uint16
	}

	// StopRequest names the workspace whose agent to stop, and which agent
	// (entity.SessionAgent); blank stops every one. IDs are base62.
	StopRequest struct {
		UserID      string
		WorkspaceID string
		Agent       string
	}

	// URLs builds the MCP server addresses an agent is given, for the
	// deployment this server runs as.
	URLs struct {
		// Base is the server's own address, used as is on a local deployment.
		Base string
		// Domain, when it is a real one, moves each server to its own host
		// under mcp.<Domain>.
		Domain string
		// Secure picks https over http for those hosts.
		Secure bool
	}
)

func busy(message string) error { return entity.NewLaunchError(entity.ErrLaunchBusy, message) }

// Launch starts an agent for a workspace on a chosen machine.
//
// The gates here are the substance, and their order is deliberate: everything
// that can refuse does so before a session row exists or a frame is sent, so a
// refused launch leaves nothing behind to clean up.
func (l *Launcher) Launch(ctx context.Context, rq Request) (*entity.CreateSessionResponse, error) {
	workspaceID := monoflake.IDFromBase62(rq.WorkspaceID).Int64()
	machineID := monoflake.IDFromBase62(rq.MachineID).Int64()
	if workspaceID == 0 || machineID == 0 {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace and a machine to launch an agent")
	}
	// Launched, a sign-in would name no login method to run: SignIn starts it.
	if rq.Kind == model.SessionKindACPLogin {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "start a sign-in from the agent's sign-in methods")
	}

	// Access first: everything below leaks something about the workspace.
	ws, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: rq.UserID})
	if err != nil {
		return nil, err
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
	if !l.claim(key) {
		return nil, busy("this workspace already has " + agentWord(key.agent) + " starting")
	}
	defer l.release(key)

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
	if key.agent != "" {
		connected = l.Agents.IsAgentConnectedAs(workspaceID, key.agent)
	}
	if connected {
		return nil, busy("this workspace already has " + agentWord(key.agent) + " connected")
	}
	active, err := l.Crud.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID:      rq.UserID,
		WorkspaceID: rq.WorkspaceID,
		Agent:       key.agent,
	})
	if err != nil {
		return nil, err
	}
	if active != nil {
		return nil, busy("this workspace already has " + agentWord(key.agent) + " " + active.Status + " on a machine")
	}

	dir, fork, err := l.folder(ctx, ws, rq.UserID)
	if err != nil {
		return nil, err
	}
	machine, err := l.machine(ctx, rq.UserID, rq.MachineID, machineID)
	if err != nil {
		return nil, err
	}
	// An agentrqd that predates forks ignores the fork field: the agent
	// would run in the parent's folder and connect as the parent. The
	// version floor catches a build that says the capability early.
	if fork != nil && (!l.Machines.HasCapability(machineID, wire.CapabilityFork) ||
		!wire.VersionAtLeast(machine.Machine.Version, wire.MinForkVersion)) {
		return nil, busy("update agentrqd on this machine to run a fork (it needs " + wire.MinForkVersion + " or newer)")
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
		AllowUnverified: rq.AllowUnverified,
		ACPVersion:      rq.ACPVersion,
		Cols:            rq.Cols,
		Rows:            rq.Rows,
	}

	// The credential is minted only once everything else has passed: a
	// token created and then discarded by a later refusal is a token that
	// existed for no reason.
	//
	// Both kinds read it. That is easy to get wrong — the gateway takes
	// its model and agent on the command line, so it looks self-contained
	// — and getting it wrong is not subtle from the outside: the gateway
	// starts, says it cannot find its config, and dies.
	token, err := l.Tokens.CreateMCPToken(rq.UserID, rq.WorkspaceID, "access")
	if err != nil {
		zlog.Error().Err(err).Msg("[launch] mint workspace token")
		return nil, err
	}
	// The token is a query parameter in the URL, which is why this value
	// travels in a frame and never in an argv or a log line.
	start.MCPURL = l.URLs.Workspace(workspaceID) + "?token=" + token

	// The supervisor workspace works across every other one, so its agent
	// gets the account-wide server as well, with a token of its own. Decided
	// here and nowhere else: the daemon writes the entry when it is given a
	// URL and works none of this out from the workspace's name.
	if ws.Workspace.Name == SupervisorWorkspaceName {
		coreToken, err := l.Tokens.CreateSupervisorLaunchToken(rq.UserID, rq.WorkspaceID)
		if err != nil {
			zlog.Error().Err(err).Msg("[launch] mint supervisor token")
			return nil, err
		}
		start.CoreMCPURL = l.URLs.Core() + "?token=" + coreToken
	}

	session, err := l.Crud.CreateSession(ctx, entity.CreateSessionRequest{
		UserID:      rq.UserID,
		MachineID:   rq.MachineID,
		WorkspaceID: rq.WorkspaceID,
		Kind:        rq.Kind,
		Agent:       agent,
		Model:       rq.Model,
		Effort:      rq.Effort,
		Cols:        rq.Cols,
		Rows:        rq.Rows,
	})
	if err != nil {
		return nil, err
	}
	start.SessionID = uint64(monoflake.IDFromBase62(session.Session.ID).Int64())

	if err := l.sendStart(machineID, start); err != nil {
		// The row exists and the daemon never heard about it. Marking it
		// failed is what stops it sitting in "starting" forever and
		// blocking the workspace's next launch.
		l.markSessionFailed(machineID, session.Session.ID, err.Error())
		zlog.Error().Err(err).
			Interface("start", start.Redacted()).
			Msg("[launch] could not reach the machine")
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}

	// Counted on the frame actually being sent, not on the request coming
	// in: a launch refused above never reached a machine, and a launch that
	// timed out here is a delivery failure, not a spin-up.
	if launchAction, ok := launchAction(rq.Kind); ok {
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

// agentWord names the agent a refusal is about: the one asked for, or any.
func agentWord(agent string) string {
	if agent == "" {
		return "an agent"
	}
	return agent
}

// folder is where a workspace's agent runs. Empty means the person has to
// choose one — never guessed, and never defaulted to wherever the daemon
// happens to live.
//
// A fork runs in a folder the daemon makes from its parent's, so it is the
// parent's that has to be set; fork names the folder to make.
func (l *Launcher) folder(ctx context.Context, ws *entity.GetWorkspaceResponse, userID string) (string, *wire.ForkSpec, error) {
	dir := ws.Workspace.WorkingDirectory
	if ws.Workspace.ForkOfID != 0 {
		parent, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: ws.Workspace.ForkOfID, UserID: userID})
		if err != nil {
			return "", nil, err
		}
		if parent.Workspace.WorkingDirectory == "" {
			return "", nil, entity.NewLaunchError(entity.ErrLaunchNoFolder,
				"set "+parent.Workspace.Name+"'s working directory before launching an agent in its fork")
		}
		dir = parent.Workspace.WorkingDirectory
		return dir, &wire.ForkSpec{ID: monoflake.ID(ws.Workspace.ID).String(), From: dir}, nil
	}
	if dir == "" {
		return "", nil, entity.NewLaunchError(entity.ErrLaunchNoFolder,
			"set this workspace's working directory before launching an agent")
	}
	return dir, nil, nil
}

// machine is the caller's machine, if it can take another session: enabled,
// under its cap and connected.
func (l *Launcher) machine(ctx context.Context, userID, machineB62 string, machineID int64) (*entity.GetMachineResponse, error) {
	machine, err := l.Crud.GetMachine(ctx, entity.GetMachineRequest{UserID: userID, MachineID: machineB62})
	if err != nil {
		return nil, err
	}
	if !machine.Machine.Enabled {
		return nil, busy("that machine is disabled")
	}
	// The same words as agentrqd's own refusal, which still stands behind
	// this one with its own --max-per-profile.
	if limit := machine.Machine.SessionLimit; limit > 0 && machine.Machine.Sessions >= limit {
		return nil, busy(fmt.Sprintf("%d agents already running on this machine, and the limit is %d",
			machine.Machine.Sessions, limit))
	}
	// Refused here rather than sent and silently dropped: a launch that
	// goes nowhere and reports success is worse than one that fails.
	if l.Machines == nil {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnavailable,
			"machine connections are not available on this server")
	}
	if _, err := l.Machines.Get(machineID); err != nil {
		return nil, busy("that machine is not connected")
	}
	return machine, nil
}

// SignInReady refuses a machine an agent cannot be signed in on from here:
// one this server holds no connection to, or whose agentrqd predates sign-in.
func (l *Launcher) SignInReady(machineID int64) error {
	if l.Machines == nil {
		return entity.NewLaunchError(entity.ErrLaunchUnavailable,
			"machine connections are not available on this server")
	}
	if _, err := l.Machines.Get(machineID); err != nil {
		return busy("that machine is not connected")
	}
	if !l.Machines.HasCapability(machineID, wire.CapabilityAcpSignIn) {
		return busy("update agentrqd on this machine to sign an agent in from AgentRQ")
	}
	return nil
}

// SignIn starts an ACP agent's login in a terminal on a machine: the
// acp-login kind, which runs the gateway's login and nothing else. It is no
// agent, so one connected or running does not refuse it, and it mints no
// token: a login never reads the workspace.
func (l *Launcher) SignIn(ctx context.Context, rq SignInRequest) (*entity.CreateSessionResponse, error) {
	workspaceID := monoflake.IDFromBase62(rq.WorkspaceID).Int64()
	if workspaceID == 0 || rq.Agent == "" {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace and an agent")
	}
	ws, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: rq.UserID})
	if err != nil {
		return nil, err
	}
	if rq.MachineID == "" {
		// The machine running this agent: a workspace may run several.
		active, err := l.Crud.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{
			UserID:      rq.UserID,
			WorkspaceID: rq.WorkspaceID,
			Agent:       rq.Agent,
		})
		if err != nil {
			return nil, err
		}
		if active == nil {
			return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "choose a machine to sign the agent in on")
		}
		rq.MachineID = active.MachineID
	}
	machineID := monoflake.IDFromBase62(rq.MachineID).Int64()
	dir, _, err := l.folder(ctx, ws, rq.UserID)
	if err != nil {
		return nil, err
	}
	if _, err := l.machine(ctx, rq.UserID, rq.MachineID, machineID); err != nil {
		return nil, err
	}
	if err := l.SignInReady(machineID); err != nil {
		return nil, err
	}
	if rq.Method == "" && !l.Machines.HasCapability(machineID, wire.CapabilityAcpInstall) {
		return nil, busy("update agentrqd on this machine to install an agent from AgentRQ")
	}

	session, err := l.Crud.CreateSession(ctx, entity.CreateSessionRequest{
		UserID:      rq.UserID,
		MachineID:   rq.MachineID,
		WorkspaceID: rq.WorkspaceID,
		Kind:        model.SessionKindACPLogin,
		Cols:        rq.Cols,
		Rows:        rq.Rows,
	})
	if err != nil {
		return nil, err
	}
	start := wire.StartSession{
		SessionID:       uint64(monoflake.IDFromBase62(session.Session.ID).Int64()),
		Kind:            model.SessionKindACPLogin,
		Dir:             dir,
		Agent:           rq.Agent,
		AuthMethod:      rq.Method,
		AllowUnverified: rq.AllowUnverified,
		Cols:            rq.Cols,
		Rows:            rq.Rows,
	}
	if err := l.sendStart(machineID, start); err != nil {
		l.markSessionFailed(machineID, session.Session.ID, err.Error())
		zlog.Error().Err(err).Interface("start", start.Redacted()).Msg("[launch] could not reach the machine")
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}
	l.Crud.RecordAgentSignIn(ctx, entity.RecordAgentSignInRequest{
		UserID:      rq.UserID,
		WorkspaceID: rq.WorkspaceID,
		SessionID:   session.Session.ID,
		MethodType:  rq.MethodType,
	})
	return session, nil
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

// Stop asks the machines running a workspace's agents to stop them: the one
// rq.Agent names, else every one. It answers the newest session it stopped,
// or nil when none was running on a machine. It returns once the requests are
// on their way: the daemon reports each end on the session row. A machine
// that cannot be reached does not keep the others' agents running: every
// session is asked, and the first refusal is the answer.
func (l *Launcher) Stop(ctx context.Context, rq StopRequest) (*entity.SessionView, error) {
	if monoflake.IDFromBase62(rq.WorkspaceID).Int64() == 0 {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace to stop its agent")
	}
	// Scoped to the caller, so another account's workspace reads as nothing
	// running rather than as a refusal that says it exists.
	active, err := l.Crud.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID:      rq.UserID,
		WorkspaceID: rq.WorkspaceID,
		Agent:       rq.Agent,
	})
	if err != nil || len(active.Sessions) == 0 {
		return nil, err
	}
	var refused error
	for i := range active.Sessions {
		if err := l.stopSession(ctx, rq.UserID, &active.Sessions[i]); err != nil && refused == nil {
			refused = err
		}
	}
	if refused != nil {
		return nil, refused
	}
	return &active.Sessions[0], nil
}

// stopSession asks the machine running one session to stop it, and counts
// the stop once the request is on its way.
func (l *Launcher) stopSession(ctx context.Context, userID string, session *entity.SessionView) error {
	machineID := monoflake.IDFromBase62(session.MachineID).Int64()
	if err := machinectrl.KillSession(l.Machines, machineID, session.ID); err != nil {
		switch {
		case errors.Is(err, machinectrl.ErrNoConnections):
			return entity.NewLaunchError(entity.ErrLaunchUnavailable,
				"machine connections are not available on this server")
		case errors.Is(err, machinectrl.ErrNotConnected):
			return busy("that machine is not connected")
		}
		return entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}

	// Counted only once the request is on its way, as the web's stop is.
	l.Crud.RecordSessionKill(ctx, entity.RecordSessionKillRequest{
		UserID:      userID,
		WorkspaceID: session.WorkspaceID,
		SessionID:   session.ID,
	})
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
var ErrNoClaudeTerminal = errors.New("no Claude Code is running in a terminal for this workspace")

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

// sendStart delivers the start request to the daemon.
func (l *Launcher) sendStart(machineID int64, start wire.StartSession) error {
	// Neither can fail: a plain struct, and a control message with its op.
	body, _ := json.Marshal(start)
	frame, _ := wire.ControlFrame(wire.Control{Op: wire.OpStartSession, Body: body})
	return l.Machines.Send(machineID, frame)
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

// masked reports whether each MCP server gets its own host under the domain.
func (u URLs) masked() bool {
	return u.Domain != "" && !strings.HasPrefix(u.Domain, "localhost") && !strings.HasPrefix(u.Domain, "127.0.0.1")
}

func (u URLs) proto() string {
	if u.Secure {
		return "https"
	}
	return "http"
}

// Workspace is a workspace's own MCP server.
func (u URLs) Workspace(workspaceID int64) string {
	if u.masked() {
		// Subdomain based URLs use base36 for better compatibility (case-insensitive subdomains)
		id36 := strings.ToLower(strconv.FormatInt(workspaceID, 36))
		return fmt.Sprintf("%s://%s.mcp.%s", u.proto(), id36, u.Domain)
	}
	return fmt.Sprintf("%s/mcp/%s", u.Base, monoflake.ID(workspaceID).String())
}

// Core is the account-wide server, templated from the same host as the
// per-workspace one and by the same rule, so the two never disagree about
// which deployment they mean.
func (u URLs) Core() string {
	if u.masked() {
		return fmt.Sprintf("%s://mcp.%s/mcp", u.proto(), u.Domain)
	}
	return u.Base + "/mcp"
}
