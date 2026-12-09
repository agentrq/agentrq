// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"container/list"
	"context"
	"errors"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	zlog "github.com/rs/zerolog/log"
)

// session is one ACP session: a task's conversation with the agent, or the
// idle one opened at connect that the first task adopts. Every field but id
// and proj is guarded by the engine's mu.
type session struct {
	id          string
	taskID      int64 // 0 while idle
	busy        bool  // a turn is running on it
	elem        *list.Element
	modes       *sessionModeState
	reenforced  int // times the agent was put back into a mode that asks
	configID    string
	current     string
	models      []agentlink.Model
	modelsShown bool // the workspace was last told the session offers models
	effortID    string
	effort      string
	efforts     []agentlink.Effort
	effortShown bool // the workspace was last told the session offers levels
	proj        *projector
	stopTurn    context.CancelFunc // gives up on the running turn's prompt; nil between turns
	replaying   bool               // a load is replaying the conversation, which the task already has
	restarting  bool               // busy being restarted between turns: no turn of the person's runs on it
	pickModel   string             // the model the human last picked for it, which a restart puts it on
	pickEffort  string             // the same for its reasoning level
	draft       draft              // what of the running turn's answer the pages were sent
}

// sessionSet finds a session by its id or its task in O(1), and keeps them in
// least-recently-used order (container/list, front = most recent) so that
// eviction is O(1) too.
type sessionSet struct {
	byID   map[string]*session
	byTask map[int64]*session
	lru    *list.List // of *session
}

func newSessionSet() sessionSet {
	return sessionSet{byID: map[string]*session{}, byTask: map[int64]*session{}, lru: list.New()}
}

func (ss *sessionSet) add(s *session) {
	ss.byID[s.id] = s
	if s.taskID != 0 {
		ss.byTask[s.taskID] = s
	}
	s.elem = ss.lru.PushFront(s)
}

func (ss *sessionSet) touch(s *session) { ss.lru.MoveToFront(s.elem) }

func (ss *sessionSet) remove(s *session) {
	delete(ss.byID, s.id)
	if ss.byTask[s.taskID] == s {
		delete(ss.byTask, s.taskID)
	}
	ss.lru.Remove(s.elem)
}

// evict removes least recently used sessions with no turn running until at
// most limit are left, and returns them. Running sessions are never evicted,
// nor is the idle one, the only session without a task, which a restored
// session may open beside; so the set may stay over the limit.
func (ss *sessionSet) evict(limit int) []*session {
	var out []*session
	for el := ss.lru.Back(); el != nil && ss.lru.Len() > limit; {
		s := el.Value.(*session)
		el = el.Prev()
		if !s.busy && s.taskID != 0 {
			ss.remove(s)
			out = append(out, s)
		}
	}
	return out
}

// mcpServers is the workspace's own MCP server, handed to every session when
// the agent advertised http MCP: the spec forbids an http server otherwise.
func (e *engineV1) mcpServers() []mcpServerHTTP {
	if !e.caps.MCPCapabilities.HTTP {
		return nil
	}
	return []mcpServerHTTP{{Type: "http", Name: mcpServerName, URL: e.deps.MCPURL(e.c.WorkspaceID()),
		Headers: []httpHeader{{Name: "Authorization", Value: "Bearer " + e.c.Token()}}}}
}

func isAuthRequired(err error) bool {
	var rerr *rpcError
	return errors.As(err, &rerr) && rerr.Code == codeAuthRequired
}

// openSession asks the agent for a new session, logging it in and asking once
// more if it says it needs a login.
func (e *engineV1) openSession(ctx context.Context) (newSessionResponse, error) {
	req := newSessionRequest{MCPServers: e.mcpServers()}
	var resp newSessionResponse
	err := e.callWithin(ctx, methodSessionNew, req, &resp)
	if isAuthRequired(err) {
		if err = e.login(); err != nil {
			return resp, err
		}
		err = e.callWithin(ctx, methodSessionNew, req, &resp)
		if isAuthRequired(err) {
			return resp, errAuthUnavailable
		}
	}
	if err == nil && resp.SessionID == "" {
		err = errNoSessionID
	}
	return resp, err
}

// login runs the agent's own login: the bridge's preferred method, which must
// exist and not be a terminal one, else the first the agent performs itself.
// It has no deadline: it may be waiting for a human to sign in.
func (e *engineV1) login() error {
	method, ok := pickAuthMethod(e.authMethods, e.c.Meta().AuthMethod)
	if !ok {
		return errAuthUnavailable
	}
	return e.peer.call(e.ctx, methodAuthenticate, authenticateRequest{MethodID: method}, nil)
}

func pickAuthMethod(methods []authMethod, preferred string) (string, bool) {
	for _, m := range methods {
		if preferred != "" && m.ID == preferred {
			return m.ID, m.Type != "terminal"
		}
		if preferred == "" && m.Type != "terminal" {
			return m.ID, true
		}
	}
	return "", false
}

// newSession opens a session for a task (0 for the idle one), registers it,
// puts it on the model and reasoning level chosen for the task, else the
// preferred ones, and into a mode that asks the human.
func (e *engineV1) newSession(ctx context.Context, taskID int64, chosen agentlink.Choice) (*session, error) {
	resp, err := e.openSession(ctx)
	if err != nil {
		return nil, err
	}
	// A task's session is busy from the moment it is registered: marked any
	// later, another session registering past the limit could evict it
	// before its first turn runs.
	s := &session{id: resp.SessionID, taskID: taskID, busy: taskID != 0, modes: resp.Modes,
		proj: newProjector(e.lim.reply, e.lim.thought, e.lim.tool)}
	s.configID, s.current, s.models, _ = modelsFrom(resp.ConfigOptions)
	s.effortID, s.effort, s.efforts, _ = effortFrom(resp.ConfigOptions)
	if err := e.registerSession(s); err != nil {
		return nil, err
	}
	e.mu.Lock()
	model, effort := e.preferredModel, e.preferredEffort
	s.pickModel, s.pickEffort = chosen.Model, chosen.Effort // a later restart puts it back on them
	e.mu.Unlock()
	if chosen.Model != "" {
		model = chosen.Model
	}
	if chosen.Effort != "" {
		effort = chosen.Effort
	}
	e.settle(ctx, s, model, effort)
	return s, nil
}

// registerSession adds a session on the update loop, and lets go of the ones
// that evicted.
func (e *engineV1) registerSession(s *session) error {
	registered := make(chan []*session, 1)
	if !e.enqueue(update{register: s, registered: registered}) {
		return errPeerClosed
	}
	select {
	case evicted := <-registered:
		for _, old := range evicted {
			e.closeSession(old)
		}
		return nil
	case <-e.ctx.Done():
		return errPeerClosed
	}
}

// settle puts a session that has just opened on the model and reasoning
// level wanted, when it offers them and is not on them already, else tells
// the workspace what it is on; then into a mode that asks the human.
func (e *engineV1) settle(ctx context.Context, s *session, model, effort string) {
	e.mu.Lock()
	models, current := s.models, s.current
	e.mu.Unlock()
	if id, ok := resolveModel(models, model); ok && id != current {
		e.applyModel(ctx, s, model)
	} else {
		e.reportModels(s)
	}
	e.mu.Lock()
	efforts, currentEffort := s.efforts, s.effort
	e.mu.Unlock()
	if effort != "" && effort != currentEffort && offersEffort(efforts, effort) {
		e.applyEffort(ctx, s, effort)
	} else {
		e.reportEffort(s)
	}
	if s.modes != nil {
		e.mu.Lock()
		current := s.modes.CurrentModeID
		e.mu.Unlock()
		e.enforceHumanMode(ctx, s, current)
	}
}

// restoreMethod is how the agent takes up a session it opened before:
// session/resume, which replays nothing, else session/load; "" when it can
// do neither.
func (e *engineV1) restoreMethod() string {
	switch {
	case supported(e.caps.SessionCapabilities.Resume):
		return methodSessionResume
	case e.caps.LoadSession:
		return methodSessionLoad
	}
	return ""
}

// keepsSessions reports whether the tasks' sessions are kept: only for an
// agent that can take one up again, and that names itself, since a kept
// session is matched to its agent by name and every unnamed agent shares "".
func (e *engineV1) keepsSessions() bool {
	return e.restoreMethod() != "" && e.agent.Name != ""
}

// keptSession is the session the task last ran on, when this agent can take
// it up again: another agent's is no use to it.
func (e *engineV1) keptSession(ctx context.Context, taskID int64) (agentlink.Session, bool) {
	if !e.keepsSessions() {
		return agentlink.Session{}, false
	}
	k, ok := e.ws.AgentSession(ctx, taskID, e.agent.Name)
	return k, ok && k.SessionID != ""
}

// keep files a task's session, so the agent can take it up again after a
// reconnect, a restart or an eviction. A session no agent could restore is
// not worth keeping.
func (e *engineV1) keep(s *session) {
	if !e.keepsSessions() {
		return
	}
	e.mu.Lock()
	taskID := s.taskID
	k := agentlink.Session{Agent: e.agent.Name, SessionID: s.id, Model: s.current, Effort: s.effort}
	e.mu.Unlock()
	if taskID != 0 {
		e.ws.SaveAgentSession(e.ctx, taskID, k)
	}
}

// restoreSession takes up the session a task last ran on, on the model and
// reasoning level it was using. It is registered before the agent is asked:
// a load replays the conversation before it answers, and the replay, which
// the task already has, must find the session to be dropped.
func (e *engineV1) restoreSession(ctx context.Context, taskID int64, kept agentlink.Session, restarting bool) (*session, error) {
	method := e.restoreMethod()
	s := &session{id: kept.SessionID, taskID: taskID, busy: true, replaying: method == methodSessionLoad, restarting: restarting,
		proj: newProjector(e.lim.reply, e.lim.thought, e.lim.tool)}
	if err := e.registerSession(s); err != nil {
		return nil, err
	}
	var resp restoreSessionResponse
	err := e.callWithin(ctx, method, restoreSessionRequest{SessionID: s.id, MCPServers: e.mcpServers()}, &resp)
	e.barrier() // the agent replays before it answers: all of it is applied, and dropped, by now
	e.mu.Lock()
	if err != nil {
		e.sessions.remove(s)
		e.mu.Unlock()
		return nil, err
	}
	s.replaying, s.modes = false, resp.Modes
	s.pickModel, s.pickEffort = kept.Model, kept.Effort // a later restart puts it back on them
	s.configID, s.current, s.models, _ = modelsFrom(resp.ConfigOptions)
	s.effortID, s.effort, s.efforts, _ = effortFrom(resp.ConfigOptions)
	model, effort := e.preferredModel, e.preferredEffort
	e.mu.Unlock()
	if kept.Model != "" {
		model = kept.Model
	}
	if kept.Effort != "" {
		effort = kept.Effort
	}
	e.settle(ctx, s, model, effort)
	return s, nil
}

// replayed reports whether an update is history a load is replaying: what
// the conversation said and did, which the task already shows. What the
// session is now (its commands, mode, options and usage) still applies.
func (e *engineV1) replayed(s *session, kind string) bool {
	e.mu.Lock()
	replaying := s.replaying
	e.mu.Unlock()
	if !replaying {
		return false
	}
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update", "plan", "plan_update", "plan_removed":
		return true
	}
	return false
}

// closeSession tells the agent an evicted session is over, when it can be
// told: an agent without session/close just keeps it. A session the agent
// can restore is closed too, or the agent would hold every session ever
// evicted: its task keeps its id, and the next message takes it up again.
func (e *engineV1) closeSession(s *session) {
	if !supported(e.caps.SessionCapabilities.Close) {
		return
	}
	go func() {
		if err := e.callWithin(e.ctx, methodSessionClose, sessionIDParams{SessionID: s.id}, nil); err != nil {
			zlog.Debug().Str("link", e.linkID).Err(err).Msg("acp v1: could not close an evicted session")
		}
	}()
}

// logoutCommand is AgentRQ's own slash command: typed as a task's message, it
// logs the agent out instead of prompting it. It is listed among the agent's
// commands so the reply reaches the engine as the bare command.
var logoutCommand = agentlink.Command{Name: "logout", Description: "Log the agent out; its next session asks for a login again"}

// isLogout reports whether a delivery is the /logout command, with nothing
// after it on its line.
func isLogout(content string) bool {
	line, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	return strings.TrimSpace(line) == "/"+logoutCommand.Name
}

// withLogout lists /logout among the agent's commands when the agent can log
// out, in place of any logout command of its own: the engine answers it.
func (e *engineV1) withLogout(commands []agentlink.Command) []agentlink.Command {
	if !supported(e.caps.Auth.Logout) {
		return commands
	}
	out := make([]agentlink.Command, 0, len(commands)+1)
	for _, c := range commands {
		if c.Name != logoutCommand.Name {
			out = append(out, c)
		}
	}
	return append(out, logoutCommand)
}

// logout runs a /logout delivery: the agent is asked to end its login, and
// the note it ends with is what tells the composer this turn is over.
func (e *engineV1) logout(taskID int64) {
	err := e.callWithin(e.ctx, methodLogout, logoutRequest{}, nil)
	if e.isEnding() {
		return
	}
	if err != nil {
		e.note(taskID, noteAnsweredWithError(errorText(err)))
		return
	}
	if e.deps.OnLogout != nil {
		e.deps.OnLogout(e.ctx, e.c.WorkspaceID(), e.c.UserID())
	}
	e.note(taskID, noteLoggedOut)
}

// sessionFor finds or opens the session a task's turn runs on, and marks it
// busy so it cannot be evicted: the task's own, else the one it last ran on,
// taken up again, else the idle session (waiting for it while it is still
// opening), else a new one. A task whose session could not be taken up again
// is told so, in the new one. Carrying a cut turn on needs the session it was
// cut from: without it, errNoSessionToCarryOn.
func (e *engineV1) sessionFor(ctx context.Context, taskID int64, carryingOn bool) (*session, error) {
	e.mu.Lock()
	pending := e.idlePending
	e.mu.Unlock()
	if pending != nil {
		select {
		case <-pending:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	e.mu.Lock()
	s := e.sessions.byTask[taskID]
	if s != nil {
		s.busy = true
		e.sessions.touch(s)
	}
	e.mu.Unlock()
	if s != nil {
		return s, nil
	}
	kept, ok := e.keptSession(ctx, taskID)
	if !ok {
		if carryingOn {
			return nil, errNoSessionToCarryOn
		}
		return e.openFor(ctx, taskID, nil)
	}
	e.sessionState(taskID, agentlink.SessionResuming)
	defer e.sessionState(taskID, agentlink.SessionReady)
	s, lost := e.restoreSession(ctx, taskID, kept, false) // registered busy
	if lost == nil {
		e.keep(s)
		e.counted(e.deps.OnRestore)
		return s, nil
	}
	if carryingOn && !e.isEnding() {
		zlog.Info().Str("link", e.linkID).Err(lost).Int64("task_id", taskID).Msg("acp v1: could not take a cut turn's session up again; leaving the task to the person")
		e.counted(e.deps.OnRestoreFail)
		return nil, errNoSessionToCarryOn
	}
	return e.openFor(ctx, taskID, lost)
}

// openFor gives a task a session of its own when it has none to take up: the
// idle one, else a new one. lost is why the task's own could not be taken up
// again, when it had one: the task is told so, in the new session; unless
// the connection is what is ending, which teardown tells.
func (e *engineV1) openFor(ctx context.Context, taskID int64, lost error) (*session, error) {
	if lost != nil && e.isEnding() {
		return nil, lost
	}
	if lost != nil {
		zlog.Info().Str("link", e.linkID).Err(lost).Int64("task_id", taskID).Msg("acp v1: could not take the task's session up again; opening a new one")
	}
	// The task's first session goes on what the task was created to run on
	// with this agent. One that lost its session keeps to the picks made on
	// it since, which the engine's preferred ones are closer to.
	var chosen agentlink.Choice
	hasChoice := false
	if lost == nil {
		chosen, hasChoice = e.ws.AgentChoice(ctx, taskID, e.agent.Name, e.agent.Agent)
	}
	e.mu.Lock()
	s := e.idle
	if s != nil {
		e.idle = nil
		s.taskID, s.busy = taskID, true
		if hasChoice {
			s.pickModel, s.pickEffort = chosen.Model, chosen.Effort
		}
		e.sessions.byTask[taskID] = s
		e.sessions.touch(s)
	}
	e.mu.Unlock()
	switch {
	case s != nil && hasChoice:
		e.settle(ctx, s, chosen.Model, chosen.Effort) // reports what it is on, now the task's
	case s != nil:
		e.reportModels(s) // now the task's
		e.reportEffort(s)
	default:
		var err error
		if s, err = e.newSession(ctx, taskID, chosen); err != nil { // registered busy
			return nil, err
		}
	}
	e.keep(s)
	if lost != nil {
		detail := errorText(lost)
		e.sendNotice(s, notice{Severity: "warning", Title: noticeContextLost, Description: &detail})
		e.counted(e.deps.OnRestoreFail)
	}
	return s, nil
}

// restartSession ends a task's session and takes it up again on the model
// and reasoning level picked last, for an agent that applies a switch only to
// a session it opens. It runs in a turn's place, so never during one; and
// like any restore, a session that cannot be taken up again gives way to a
// new one, with the task told.
func (e *engineV1) restartSession(taskID int64) {
	e.mu.Lock()
	s := e.sessions.byTask[taskID]
	if s == nil || e.cause != nil {
		e.mu.Unlock()
		return // gone already: its next turn takes it up on the new pick
	}
	// This session's own picks: the engine's preferred ones may be another
	// task's.
	k := agentlink.Session{Agent: e.agent.Name, SessionID: s.id, Model: s.pickModel, Effort: s.pickEffort}
	if k.Model == "" {
		k.Model = s.current
	}
	if k.Effort == "" {
		k.Effort = s.effort
	}
	e.sessions.remove(s)
	e.mu.Unlock()
	e.sessionState(taskID, agentlink.SessionResuming)
	defer e.sessionState(taskID, agentlink.SessionReady)
	if supported(e.caps.SessionCapabilities.Close) {
		if err := e.callWithin(e.ctx, methodSessionClose, sessionIDParams{SessionID: s.id}, nil); err != nil {
			zlog.Debug().Str("link", e.linkID).Err(err).Msg("acp v1: could not close a session before restarting it")
		}
	}
	ns, err := e.restoreSession(e.ctx, taskID, k, true)
	if err == nil {
		e.keep(ns)
		e.counted(e.deps.OnRestart)
	} else {
		ns, err = e.openFor(e.ctx, taskID, err)
	}
	if err == nil {
		e.setIdle(ns)
	}
}

// sessionState tells the workspace a task's session is being taken up again,
// or is ready for its turn.
func (e *engineV1) sessionState(taskID int64, state string) {
	e.ws.HandleAgentSessionState(e.ctx, e.linkID, taskID, state)
}

// counted runs a telemetry hook, when app gave one.
func (e *engineV1) counted(fn func(ctx context.Context, workspaceID int64, userID string)) {
	if fn != nil {
		fn(e.ctx, e.c.WorkspaceID(), e.c.UserID())
	}
}

// sessionByID is a session by its ACP id, nil when unknown.
func (e *engineV1) sessionByID(acpSessionID string) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions.byID[acpSessionID]
}

// busySession is the task's session while a turn runs on it, else nil.
func (e *engineV1) busySession(taskID int64) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.sessions.byTask[taskID]; s != nil && s.busy {
		return s
	}
	return nil
}

// release forgets a task's session, which another agent now has: handed
// back, the task opens a new one rather than go on in this conversation. An
// idle session is closed; one whose turn is still ending stays until it is
// evicted, so the turn ends as any other.
func (e *engineV1) release(taskID int64) {
	e.mu.Lock()
	s := e.sessions.byTask[taskID]
	if s == nil {
		e.mu.Unlock()
		return
	}
	delete(e.sessions.byTask, taskID)
	idle := !s.busy
	if idle {
		e.sessions.remove(s)
	}
	e.mu.Unlock()
	if idle {
		e.closeSession(s)
	}
}

func (e *engineV1) ownsTask(taskID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions.byTask[taskID] != nil
}

// setModelOptions takes the session's models from the agent's full list of
// config options, and tells the workspace. A list without one means the
// session no longer offers a model choice, and the picker goes.
func (e *engineV1) setModelOptions(s *session, opts []configOption) {
	e.mu.Lock()
	s.configID, s.current, s.models, _ = modelsFrom(opts)
	e.mu.Unlock()
	e.reportModels(s)
}

// reportModels tells the workspace the session's models, once the link is
// attached: while the agent offers models, and once more with none when they
// go.
func (e *engineV1) reportModels(s *session) {
	e.mu.Lock()
	p := agentlink.ModelsReport{TaskID: b62(s.taskID), SessionID: s.id, ConfigID: s.configID,
		CurrentModel: s.current, Models: s.models, CanSet: s.configID != ""}
	send := e.attached && (len(s.models) > 0 || s.modelsShown)
	if send {
		s.modelsShown = len(s.models) > 0
	}
	e.mu.Unlock()
	if send {
		e.ws.HandleAgentModels(e.ctx, e.linkID, p)
	}
}

// switchResult is what came of asking the agent to switch a session's model
// or reasoning level.
type switchResult int

const (
	// switchFailed: nothing to restart onto, since the session does not offer
	// it, or no answer to go by, since the call failed or timed out.
	switchFailed switchResult = iota
	// switchApplied: the agent says the session is on it now.
	switchApplied
	// switchRefused: the agent answered, and the session is not on it, which
	// a session the agent opens may be.
	switchRefused
)

// switchAnswered is the result of a switch call the agent answered: refused
// when it answered with an error, failed when no answer came at all.
func switchAnswered(err error) switchResult {
	var rerr *rpcError
	if errors.As(err, &rerr) {
		return switchRefused
	}
	return switchFailed
}

// applyModel switches a session to the requested model, found by id or by
// display name among the latest models it reported, and reports what came of
// it. The picker is always answered: with the agent's new options on
// success, with what was last known otherwise.
func (e *engineV1) applyModel(ctx context.Context, s *session, requested string) switchResult {
	e.mu.Lock()
	configID, sessionID, models := s.configID, s.id, s.models
	e.mu.Unlock()
	id, ok := resolveModel(models, requested)
	result := switchFailed
	if ok {
		var resp setConfigOptionResponse
		err := e.callWithin(ctx, methodSessionSetConfig, setConfigOptionRequest{SessionID: sessionID, ConfigID: configID, Value: id}, &resp)
		if err != nil {
			zlog.Warn().Str("link", e.linkID).Err(err).Str("model", id).Msg("acp v1: the agent did not switch models")
			result = switchAnswered(err)
		} else {
			e.mu.Lock()
			if cid, current, models, found := modelsFrom(resp.ConfigOptions); found {
				s.configID, s.current, s.models = cid, current, models
			} else {
				s.current, s.models = id, withCurrent(s.models, id)
			}
			result = switchRefused
			if s.current == id {
				result = switchApplied
			}
			e.mu.Unlock()
			if len(resp.ConfigOptions) > 0 {
				e.setEffortOptions(s, resp.ConfigOptions)
			}
		}
	}
	e.reportModels(s)
	return result
}

// setEffortOptions takes the session's reasoning level from the agent's full
// list of config options, and tells the workspace. A list without one means
// the current model has no levels, and the picker goes.
func (e *engineV1) setEffortOptions(s *session, opts []configOption) {
	e.mu.Lock()
	s.effortID, s.effort, s.efforts, _ = effortFrom(opts)
	e.mu.Unlock()
	e.reportEffort(s)
}

// reportEffort tells the workspace the session's reasoning level, once the
// link is attached: while the agent offers levels, and once more with none
// when they go.
func (e *engineV1) reportEffort(s *session) {
	e.mu.Lock()
	p := agentlink.EffortReport{TaskID: b62(s.taskID), SessionID: s.id, ConfigID: s.effortID,
		CurrentEffort: s.effort, Efforts: s.efforts, CanSet: s.effortID != ""}
	send := e.attached && (len(s.efforts) > 0 || s.effortShown)
	if send {
		s.effortShown = len(s.efforts) > 0
	}
	e.mu.Unlock()
	if send {
		e.ws.HandleAgentEffort(e.ctx, e.linkID, p)
	}
}

// applyEffort switches a session to a reasoning level it offers, and reports
// what came of it. The picker is always answered, with what the agent now
// says or what was last known.
func (e *engineV1) applyEffort(ctx context.Context, s *session, requested string) switchResult {
	e.mu.Lock()
	configID, sessionID, offered := s.effortID, s.id, offersEffort(s.efforts, requested)
	e.mu.Unlock()
	if offered {
		var resp setConfigOptionResponse
		err := e.callWithin(ctx, methodSessionSetConfig, setConfigOptionRequest{SessionID: sessionID, ConfigID: configID, Value: requested}, &resp)
		switch {
		case err != nil:
			zlog.Warn().Str("link", e.linkID).Err(err).Str("effort", requested).Msg("acp v1: the agent did not switch reasoning level")
			e.reportEffort(s)
			return switchAnswered(err)
		case len(resp.ConfigOptions) > 0:
			e.setModelOptions(s, resp.ConfigOptions)
			e.setEffortOptions(s, resp.ConfigOptions)
			e.mu.Lock()
			defer e.mu.Unlock()
			if s.effort == requested {
				return switchApplied
			}
			return switchRefused
		default:
			e.mu.Lock()
			s.effort = requested
			e.mu.Unlock()
			e.reportEffort(s)
			return switchApplied
		}
	}
	e.reportEffort(s)
	return switchFailed
}

// setEffort is the human picking a reasoning level for a session: it becomes
// the default for new sessions that offer it too.
func (e *engineV1) setEffort(acpSessionID, effort string) bool {
	e.mu.Lock()
	e.preferredEffort = effort
	s := e.sessions.byID[acpSessionID]
	if s != nil {
		s.pickEffort = effort
	}
	e.mu.Unlock()
	if s != nil {
		go func() { e.switched(s, e.applyEffort(e.ctx, s, effort)) }()
	}
	return true
}

// switched follows the human's pick on a session: kept for its task when the
// agent took it; else, when the agent answered without taking it and can take
// a session up again, the task's session is restarted onto it once no turn is
// running, since some agents apply a switch only to a session they open. A
// pick the session does not offer, or a call that got no answer, restarts
// nothing: the restart could lose the session's context for no gain.
func (e *engineV1) switched(s *session, result switchResult) {
	switch result {
	case switchApplied:
		e.keep(s)
		return
	case switchFailed:
		return
	}
	if taskID := e.taskOf(s); taskID != 0 && e.restoreMethod() != "" {
		e.q.restartAfter(taskID)
	}
}

// setModel is the human picking a model for a session: it becomes the
// default for new sessions too.
func (e *engineV1) setModel(acpSessionID, modelID string) bool {
	e.mu.Lock()
	e.preferredModel = modelID
	s := e.sessions.byID[acpSessionID]
	if s != nil {
		s.pickModel = modelID
	}
	e.mu.Unlock()
	if s != nil {
		go func() { e.switched(s, e.applyModel(e.ctx, s, modelID)) }()
	}
	return true
}

// enforceHumanMode puts a session into the mode that asks the human before a
// tool runs, when current, the mode the session was seen in, approves on the
// human's behalf and the agent offers one that asks. A current mode that asks
// is kept: Cursor's "ask" is a read-only Q&A mode, and moving its "agent" mode
// there leaves the agent unable to edit. The modes the agent offers never
// change after the session opens, so they are read without the lock.
func (e *engineV1) enforceHumanMode(ctx context.Context, s *session, current string) {
	modes := s.modes
	if len(modes.AvailableModes) == 0 || modeAsks(modes, current) {
		return
	}
	id := humanMode(modes)
	if id == "" {
		ids := make([]string, 0, len(modes.AvailableModes))
		for _, m := range modes.AvailableModes {
			ids = append(ids, m.ID)
		}
		zlog.Warn().Str("link", e.linkID).Str("available", strings.Join(ids, ", ")).
			Msg("acp v1: the agent offers no mode that defers approvals to the human; tool calls may run without AgentRQ approval")
		return
	}
	if id == current {
		return
	}
	if err := e.callWithin(ctx, methodSessionSetMode, setModeRequest{SessionID: s.id, ModeID: id}, nil); err != nil {
		zlog.Warn().Str("link", e.linkID).Err(err).Str("mode", id).Msg("acp v1: could not switch the session to a mode that asks; tool calls may run without AgentRQ approval")
		return
	}
	e.mu.Lock()
	modes.CurrentModeID = id
	e.mu.Unlock()
}

// reenforceMode is the agent moving a session into another mode. One that
// approves on the human's behalf is undone, at most maxModeReenforcements
// times per session; a mode that asks resets the count.
func (e *engineV1) reenforceMode(s *session, modeID string) {
	e.mu.Lock()
	if s.modes == nil || len(s.modes.AvailableModes) == 0 {
		e.mu.Unlock()
		return
	}
	s.modes.CurrentModeID = modeID
	if modeAsks(s.modes, modeID) {
		s.reenforced = 0
		e.mu.Unlock()
		return
	}
	if s.reenforced >= maxModeReenforcements {
		e.mu.Unlock()
		zlog.Warn().Str("link", e.linkID).Str("mode", modeID).
			Msg("acp v1: the agent keeps leaving the mode that asks; giving up, tool calls may run without AgentRQ approval")
		return
	}
	s.reenforced++
	e.mu.Unlock()
	go e.enforceHumanMode(e.ctx, s, modeID)
}
