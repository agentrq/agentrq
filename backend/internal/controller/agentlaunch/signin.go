// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"encoding/json"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// signInAskTimeout bounds a question to a machine about signing in. Asking
// runs the gateway, which may first fetch itself and the agent.
const signInAskTimeout = 50 * time.Second

// errSignInReply is a machine's answer this server cannot read.
const errSignInReply err = "machine: unreadable sign-in reply"

type (
	// SignInWaysRequest asks how an agent can be signed in on a machine.
	// IDs are base62.
	SignInWaysRequest struct {
		UserID    string
		MachineID string
		Agent     string
	}

	// SaveAgentKeyRequest keeps an API key for an agent on a machine, for its
	// key way; a blank Key removes the one kept. IDs are base62.
	SaveAgentKeyRequest struct {
		UserID    string
		MachineID string
		Agent     string
		Way       string
		Key       string
	}

	// SignInRequest runs an agent's own login on a machine, for its link
	// way, as a session of the workspace the person started it from. IDs are
	// base62.
	SignInRequest struct {
		UserID      string
		WorkspaceID string
		MachineID   string
		Agent       string
		Way         string
		// AllowUnverified is the person's consent to the gateway installing
		// an agent the registry publishes no checksum for, as for a launch.
		AllowUnverified bool
		Cols            uint16
		Rows            uint16
	}
)

// What a way is called, by agent and method: what the person signs in with,
// rather than how the agent names its method ("Log in from the terminal").
var linkWayNames = map[string]string{
	"antigravity-acp/terminal-login": "Google account",
	"codex-acp/chat-gpt-device-code": "ChatGPT account",
	"claude-acp/claude-login":        "Claude account",
}

// keyNames names the key a variable holds, and where to get one.
var keyNames = map[string]struct{ label, link string }{
	"GEMINI_API_KEY": {"Gemini API key", "https://aistudio.google.com/apikey"},
	"CODEX_API_KEY":  {"OpenAI API key", "https://platform.openai.com/api-keys"},
	"OPENAI_API_KEY": {"OpenAI API key", "https://platform.openai.com/api-keys"},
}

// SignInWays answers how an agent can be signed in on a machine from
// wherever the person is: the agent's own login run there, an API key kept
// there, or both.
func (l *Launcher) SignInWays(ctx context.Context, rq SignInWaysRequest) (*entity.AgentSignIn, error) {
	machine, machineID, err := l.signInMachine(ctx, rq.UserID, rq.MachineID, rq.Agent)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(wire.ListAgentSignIn{Agent: rq.Agent})
	return l.askSignIn(ctx, machine, machineID, rq.Agent, wire.Control{Op: wire.OpListAgentSignIn, Body: body})
}

// SaveAgentKey keeps an API key for an agent on a machine, or removes it,
// and answers the ways as they now stand. The key passes through: it is
// never stored or logged here, and the machine takes it only for a key way
// the agent itself offers.
func (l *Launcher) SaveAgentKey(ctx context.Context, rq SaveAgentKeyRequest) (*entity.AgentSignIn, error) {
	if rq.Way == "" {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name the agent and the way it signs in")
	}
	machine, machineID, err := l.signInMachine(ctx, rq.UserID, rq.MachineID, rq.Agent)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(wire.SaveAgentKey{Agent: rq.Agent, Method: rq.Way, Key: rq.Key})
	out, err := l.askSignIn(ctx, machine, machineID, rq.Agent, wire.Control{Op: wire.OpSaveAgentKey, Body: body})
	if err != nil {
		return nil, err
	}
	// Audited without the key: what changed is how this machine signs an
	// agent in.
	action, msg := audit.MachineAgentKeySave, "agent key saved"
	if rq.Key == "" {
		action, msg = audit.MachineAgentKeyDelete, "agent key deleted"
	}
	audit.Success(action, audit.ActorUser, audit.RequestSourceAPI).Str("user_id", rq.UserID).Str("machine_id", monoflake.ID(machineID).String()).Str("agent", rq.Agent).
		Str("way", rq.Way).Msg(msg)
	return out, nil
}

// SignIn starts an agent's own login on a machine: the acp-login kind,
// which runs the gateway's login for one method and nothing else. The page
// lifts the link out of its output and writes the code back to it.
//
// A login is no agent: a running one does not refuse it, it holds no
// license seat or machine slot, and it is given no token, since it never
// reads the workspace. The workspace is the one it was started from, whose
// terminal access it borrows.
func (l *Launcher) SignIn(ctx context.Context, rq SignInRequest) (*entity.CreateSessionResponse, error) {
	if monoflake.IDFromBase62(rq.WorkspaceID).Int64() == 0 || rq.Way == "" {
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a workspace, the agent and the way it signs in")
	}
	ws, err := l.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: monoflake.IDFromBase62(rq.WorkspaceID).Int64(), UserID: rq.UserID})
	if err != nil {
		return nil, err
	}
	root, err := l.root(ctx, ws, rq.UserID)
	if err != nil {
		return nil, err
	}
	dir, _, err := folder(ws.Workspace, root)
	if err != nil {
		return nil, err
	}
	_, machineID, err := l.signInMachine(ctx, rq.UserID, rq.MachineID, rq.Agent)
	if err != nil {
		return nil, err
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
		AuthMethod:      rq.Way,
		AllowUnverified: rq.AllowUnverified,
		Cols:            rq.Cols,
		Rows:            rq.Rows,
	}
	conn, err := l.Machines.Get(machineID)
	if err == nil {
		err = sendStart(conn, start)
	}
	if err != nil {
		l.markSessionFailed(machineID, session.Session.ID, err.Error())
		zlog.Error().Err(err).Interface("start", start.Redacted()).Msg("[launch] could not reach the machine to sign in")
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	}
	auditedFor(ctx, audit.MachineAgentSignIn, rq.UserID).Str("workspace_id", rq.WorkspaceID).Str("machine_id", monoflake.ID(machineID).String()).
		Str("session_id", session.Session.ID).Str("agent", rq.Agent).Msg("agent sign-in started")
	return session, nil
}

// signInMachine is the caller's machine, when an agent can be signed in on
// it from here; otherwise the sentence that says why not.
func (l *Launcher) signInMachine(ctx context.Context, userID, machineB62, agent string) (*entity.GetMachineResponse, int64, error) {
	machineID := monoflake.IDFromBase62(machineB62).Int64()
	if machineID == 0 || agent == "" {
		return nil, 0, entity.NewLaunchError(entity.ErrLaunchInvalid, "name a machine and an agent to sign in")
	}
	machine, err := l.Crud.GetMachine(ctx, entity.GetMachineRequest{UserID: userID, MachineID: machineB62})
	if err != nil {
		return nil, 0, err
	}
	name := machine.Machine.Name
	switch {
	case !machine.Machine.Enabled:
		return nil, 0, busy(name + " is disabled. Enable it from its page, then sign in.")
	case l.Machines == nil:
		return nil, 0, entity.NewLaunchError(entity.ErrLaunchUnavailable, "machine connections are not available on this server")
	}
	if _, err := l.Machines.Get(machineID); err != nil {
		return nil, 0, busy(name + " is offline. Start agentrqd there, then sign in.")
	}
	if !l.Machines.HasCapability(machineID, wire.CapabilityAgentSignIn) {
		return nil, 0, busy("Signing in from AgentRQ needs a newer agentrqd on " + name + ". Update it from the machine's page.")
	}
	return machine, machineID, nil
}

// askSignIn asks the machine about an agent's sign-in and maps its answer.
// A refusal is the machine's own sentence.
func (l *Launcher) askSignIn(ctx context.Context, machine *entity.GetMachineResponse, machineID int64, agent string, ask wire.Control) (*entity.AgentSignIn, error) {
	name := machine.Machine.Name
	reply, err := l.Machines.Ask(ctx, machineID, ask, signInAskTimeout)
	if err != nil {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, name+" did not answer. Try again in a moment.")
	}
	if reply.Op == wire.OpError {
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(reply.Body, &refusal)
		if refusal.Error == "" {
			refusal.Error = string(errSignInReply)
		}
		return nil, entity.NewLaunchError(entity.ErrLaunchInvalid, name+" refused: "+refusal.Error)
	}
	var list wire.AgentSignIn
	if reply.Op != wire.OpAgentSignIn || json.Unmarshal(reply.Body, &list) != nil {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, name+"'s answer could not be read. Try again in a moment.")
	}
	if !list.Listed {
		return nil, entity.NewLaunchError(entity.ErrLaunchUnreachable, name+" could not say how the agent signs in. Try again in a moment.")
	}
	return &entity.AgentSignIn{Agent: agent, Ways: signInWays(agent, list.Ways)}, nil
}

// signInWays names the machine's ways as a person reads them.
func signInWays(agent string, ways []wire.SignInWay) []entity.AgentSignInWay {
	out := make([]entity.AgentSignInWay, 0, len(ways))
	for _, w := range ways {
		way := entity.AgentSignInWay{ID: w.Method, Saved: w.Saved}
		switch w.Kind {
		case wire.SignInLink:
			way.Kind = entity.AgentSignInLink
			way.Name = linkWayNames[agent+"/"+w.Method]
			if way.Name == "" {
				way.Name = "Account"
			}
		case wire.SignInKey:
			way.Kind = entity.AgentSignInKey
			way.Name = "API key"
			way.KeyLabel = w.Name
			if k, ok := keyNames[w.KeyVar]; ok {
				way.KeyLabel, way.KeyLink = k.label, k.link
			}
		default:
			// A kind from a newer daemon, which this page cannot offer.
			continue
		}
		out = append(out, way)
	}
	return out
}
