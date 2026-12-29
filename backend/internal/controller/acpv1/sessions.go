// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// session is one ACP session: a task's conversation with the agent, or the
// idle one opened at connect that the first task adopts. Every field but id,
// toolsID and proj is guarded by the engine's mu.
type session struct {
	id          string
	toolsID     string // names it to the workspace's MCP server; "" for one another server opened
	taskID      int64  // 0 while idle
	busy        bool   // a turn is running on it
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
	modesShown  bool // the workspace was last told the session offers modes
	proj        *projector
	stopTurn    context.CancelFunc // gives up on the running turn's prompt; nil between turns
	seq         uint64             // the running turn's place in the queue
	messages    []int64            // what the running turn was prompted with, still marked waiting
	turnMu      sync.Mutex         // held by Send now while it cancels, so no next turn is prompted under it
	since       time.Time          // when the running turn was prompted; zero for one carried on
	stopSent    bool               // AgentRQ told the running turn to stop, so the agent did not end it
	replaying   bool               // a load is replaying the conversation, which the task already has
	restarting  bool               // busy being restarted between turns: no turn of the person's runs on it
	pickModel   string             // the model the human last picked for it, which a restart puts it on
	pickEffort  string             // the same for its reasoning level
	draft       draft              // what of the running turn's answer the pages were sent
	turn        *agentlink.CutTurn // the running turn as marked; nil when none is, or it could not be
	taken       bool               // the running turn was taken over
	posting     bool               // the running turn has ended, and its end is being posted
	promptID    json.RawMessage    // the id its prompt is asked under; nil between turns
	past        *past              // what the task shows of the turn being replayed; nil otherwise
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

// nextToolsID names the session about to be opened to the workspace's MCP
// server: the agent gives it an id only once it has the servers.
func (e *engineV1) nextToolsID() string {
	id := e.linkID + "/" + strconv.FormatUint(e.opened.Add(1), 10)
	e.ws.ToolsOpening(e.linkID, id)
	return id
}

// mcpServers is the workspace's own MCP server, handed to every session when
// the agent advertised http MCP: the spec forbids an http server otherwise.
func (e *engineV1) mcpServers(toolsID string) []mcpServerHTTP {
	if !e.caps.MCPCapabilities.HTTP {
		return nil
	}
	return []mcpServerHTTP{{Type: "http", Name: mcpServerName, URL: e.deps.MCPURL,
		Headers: []httpHeader{{Name: "Authorization", Value: "Bearer " + e.c.Token()}, {Name: agentlink.SessionHeader, Value: toolsID}}}}
}

func isAuthRequired(err error) bool {
	var rerr *rpcError
	return errors.As(err, &rerr) && rerr.Code == codeAuthRequired
}

// openSession asks the agent for a new session, logging it in and asking once
// more if it says it needs a login.
func (e *engineV1) openSession(ctx context.Context, toolsID string) (newSessionResponse, error) {
	req := newSessionRequest{MCPServers: e.mcpServers(toolsID)}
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
	toolsID := e.nextToolsID()
	resp, err := e.openSession(ctx, toolsID)
	if err != nil {
		return nil, err
	}
	// A task's session is busy from the moment it is registered: marked any
	// later, another session registering past the limit could evict it
	// before its first turn runs.
	s := &session{id: resp.SessionID, toolsID: toolsID, taskID: taskID, busy: taskID != 0, modes: resp.Modes,
		proj: newProjector(e.lim.reply, e.lim.thought, e.lim.tool)}
	s.configID, s.current, s.models, _ = modelsFrom(resp.ConfigOptions)
	s.effortID, s.effort, s.efforts, _ = effortFrom(resp.ConfigOptions)
	if err := e.registerSession(s); err != nil {
		return nil, err
	}
	e.mu.Lock()
	model, effort, mode := e.preferredModel, e.preferredEffort, e.preferredMode
	s.pickModel, s.pickEffort = chosen.Model, chosen.Effort // a later restart puts it back on them
	e.mu.Unlock()
	if chosen.Model != "" {
		model = chosen.Model
	}
	if chosen.Effort != "" {
		effort = chosen.Effort
	}
	if chosen.Mode != "" {
		mode = chosen.Mode
	}
	e.settle(ctx, s, model, effort, mode)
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
// the workspace what it is on; then into the mode wanted, when it asks, else
// into one that asks the human. A mode of "" keeps the session's own.
func (e *engineV1) settle(ctx context.Context, s *session, model, effort, mode string) {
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
		e.settleMode(ctx, s, mode)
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
func (e *engineV1) keptSession(ctx context.Context, taskID int64) (k agentlink.Session, ok bool, err error) {
	if !e.keepsSessions() {
		return agentlink.Session{}, false, nil
	}
	err = e.untilRead(ctx, func() (err error) {
		k, ok, err = e.ws.AgentSession(ctx, taskID, e.agent.Name)
		return err
	})
	return k, ok && k.SessionID != "", err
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
	s := &session{id: kept.SessionID, toolsID: e.nextToolsID(), taskID: taskID, busy: true, replaying: method == methodSessionLoad, restarting: restarting,
		proj: newProjector(e.lim.reply, e.lim.thought, e.lim.tool)}
	if err := e.registerSession(s); err != nil {
		return nil, err
	}
	var resp restoreSessionResponse
	err := e.callWithin(ctx, method, restoreSessionRequest{SessionID: s.id, MCPServers: e.mcpServers(s.toolsID)}, &resp)
	e.barrier() // the agent replays before it answers: all of it is applied, and dropped, by now
	model, effort, err := e.restored(s, resp, kept, err)
	if err != nil {
		return nil, err
	}
	if kept.Model != "" {
		model = kept.Model
	}
	if kept.Effort != "" {
		effort = kept.Effort
	}
	e.settle(ctx, s, model, effort, "") // a restored session keeps its own mode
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
		defer recovery.Log("acp: closing a session", e.c.fail)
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

// withOwnCommands lists AgentRQ's own commands among the agent's, in place of
// any of the agent's by the same name, since the engine answers them:
// /logout when the agent can log out, /mode when s, the session the commands
// came from, offers more than one mode a person may pick. e.mu is held.
func (e *engineV1) withOwnCommands(s *session, commands []agentlink.Command) []agentlink.Command {
	var own []agentlink.Command
	if supported(e.caps.Auth.Logout) {
		own = append(own, logoutCommand)
	}
	if s != nil && s.modes != nil {
		if modes := pickableModes(s.modes); len(modes) > 1 {
			ids := make([]string, len(modes))
			for i, m := range modes {
				ids[i] = m.ID
			}
			own = append(own, agentlink.Command{Name: modeCommandName, Description: modeCommandDescription, Hint: strings.Join(ids, " | ")})
		}
	}
	if len(own) == 0 {
		return commands
	}
	out := make([]agentlink.Command, 0, len(commands)+len(own))
	for _, c := range commands {
		if !slices.ContainsFunc(own, func(o agentlink.Command) bool { return o.Name == c.Name }) {
			out = append(out, c)
		}
	}
	return append(out, own...)
}

// modeCommandName is AgentRQ's own /mode: typed as a task's message, it lists
// the modes or switches the task's session to one, instead of prompting the
// agent. Its menu hint lists the mode ids to type.
const (
	modeCommandName        = "mode"
	modeCommandDescription = "Switch this task's session mode"
)

// modeCommandOf reads a delivery as /mode, with what it names, "" for none:
// the command alone on its first line, with at most one word after it.
func modeCommandOf(content string) (named string, ok bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	fields := strings.Fields(line)
	if len(fields) == 0 || fields[0] != "/"+modeCommandName || len(fields) > 2 {
		return "", false
	}
	if len(fields) == 2 {
		named = fields[1]
	}
	return named, true
}

// restored takes what the agent answered to s being restored, or err: then s
// is gone. It reports the model and level the session is to be on.
func (e *engineV1) restored(s *session, resp restoreSessionResponse, kept agentlink.Session, err error) (model, effort string, _ error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.sessions.remove(s)
		return "", "", err
	}
	s.replaying, s.modes = false, resp.Modes
	s.pickModel, s.pickEffort = kept.Model, kept.Effort // a later restart puts it back on them
	s.configID, s.current, s.models, _ = modelsFrom(resp.ConfigOptions)
	s.effortID, s.effort, s.efforts, _ = effortFrom(resp.ConfigOptions)
	return e.preferredModel, e.preferredEffort, nil
}

// modeCommand answers /mode on a task's session, reporting false when the
// session offers no choice of mode, for the agent to take it as a prompt.
// Named nothing, it lists the modes; named one, it switches to it.
func (e *engineV1) modeCommand(taskID int64, s *session, named string) bool {
	e.mu.Lock()
	var modes []agentlink.Mode
	var current string
	if s.modes != nil {
		modes, current = pickableModes(s.modes), s.modes.CurrentModeID
	}
	e.mu.Unlock()
	if len(modes) < 2 {
		return false
	}
	m, found := findMode(modes, named)
	switch {
	case named == "":
		e.note(taskID, modeList(modes, current))
	case !found:
		e.note(taskID, "No mode is named "+strconv.Quote(named)+". "+modeList(modes, current))
	case m.ID == current:
		e.note(taskID, "Already in "+modeName(m)+" mode.")
	default:
		if err := e.applyMode(e.ctx, s, m.ID); err != nil {
			e.note(taskID, noteAnsweredWithError(errorText(err)))
			return true
		}
		e.counted(e.deps.OnModeSelect)
		e.note(taskID, "Switched to "+modeName(m)+" mode.")
	}
	return true
}

// modeList is the mode the session is in, then each a person may pick, one
// a line: the id to type, its name and what the agent says it does.
func modeList(modes []agentlink.Mode, current string) string {
	head := "Switch with `/mode <id>`:"
	if current != "" {
		name := current
		if m, ok := findMode(modes, current); ok {
			name = modeName(m)
		}
		head = "Mode: **" + name + "**. " + head
	}
	lines := []string{head, ""}
	for _, m := range modes {
		line := "- `" + m.ID + "` " + modeName(m)
		if m.ID == current {
			line += " (current)"
		}
		if d := strings.TrimSpace(m.Description); d != "" {
			line += ": " + d
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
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

const errSessionUnread err = "the task's session could not be read"

// sessionFor finds or opens the session a task's turn runs on, and marks it
// busy so it cannot be evicted: the task's own, else the one it last ran on,
// taken up again, else the idle session (waiting for it while it is still
// opening), else a new one. A task whose session could not be taken up again
// is told so, in the new one. fresh is whether the session is new to the task,
// and so remembers nothing of it.
func (e *engineV1) sessionFor(ctx context.Context, taskID int64) (s *session, fresh bool, err error) {
	e.mu.Lock()
	pending := e.idlePending
	e.mu.Unlock()
	if pending != nil {
		select {
		case <-pending:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	e.mu.Lock()
	s = e.sessions.byTask[taskID]
	if s != nil {
		s.busy = true
		e.sessions.touch(s)
	}
	e.mu.Unlock()
	if s != nil {
		return s, false, nil
	}
	kept, ok, err := e.keptSession(ctx, taskID)
	if err != nil {
		// A new session would cost the task its context. The task is shown this
		// error, and the database's may name its host and user.
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("acp v1: could not read the task's session")
		if e.isOver() {
			return nil, false, errPeerClosed // the turn is cut off, and to be carried on
		}
		return nil, false, errSessionUnread
	}
	if !ok {
		s, err = e.openFor(ctx, taskID, nil)
		return s, true, err
	}
	e.sessionState(taskID, agentlink.SessionResuming)
	defer e.sessionState(taskID, agentlink.SessionReady)
	s, lost := e.restoreSession(ctx, taskID, kept, false) // registered busy
	if lost == nil {
		e.keep(s)
		e.counted(e.deps.OnRestore)
		return s, false, nil
	}
	e.sawEnd(lost) // no session lost, but the connection
	s, err = e.openFor(ctx, taskID, lost)
	return s, true, err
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
		e.settle(ctx, s, chosen.Model, chosen.Effort, chosen.Mode) // reports what it is on, now the task's
	case s != nil:
		e.reportModels(s) // now the task's
		e.reportEffort(s)
		e.reportModes(s)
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

// promptedSession is the session whose running prompt was asked under id, nil
// for none: a question may name the prompt it is about and no session.
func (e *engineV1) promptedSession(id json.RawMessage) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.sessions.byID {
		if len(id) > 0 && s.busy && bytes.Equal(s.promptID, id) {
			return s
		}
	}
	return nil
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
	func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		s.configID, s.current, s.models, _ = modelsFrom(opts)
	}()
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
			result = e.tookModel(s, id, resp.ConfigOptions)
			if len(resp.ConfigOptions) > 0 {
				e.setEffortOptions(s, resp.ConfigOptions)
			}
		}
	}
	e.reportModels(s)
	return result
}

// tookModel keeps what the agent answered to a switch to the model id.
func (e *engineV1) tookModel(s *session, id string, opts []configOption) switchResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cid, current, models, found := modelsFrom(opts); found {
		s.configID, s.current, s.models = cid, current, models
	} else {
		s.current, s.models = id, withCurrent(s.models, id)
	}
	if s.current == id {
		return switchApplied
	}
	return switchRefused
}

// setEffortOptions takes the session's reasoning level from the agent's full
// list of config options, and tells the workspace. A list without one means
// the current model has no levels, and the picker goes.
func (e *engineV1) setEffortOptions(s *session, opts []configOption) {
	func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		s.effortID, s.effort, s.efforts, _ = effortFrom(opts)
	}()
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
		go func() {
			defer recovery.Log("acp: switching the reasoning level", e.c.fail)
			e.switched(s, e.applyEffort(e.ctx, s, effort))
		}()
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
		go func() {
			defer recovery.Log("acp: switching the model", e.c.fail)
			e.switched(s, e.applyModel(e.ctx, s, modelID))
		}()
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
	// id asks and current does not, so they always differ.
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
		e.reportModes(s)
		return
	}
	if s.reenforced >= maxModeReenforcements {
		e.mu.Unlock()
		zlog.Warn().Str("link", e.linkID).Str("mode", modeID).
			Msg("acp v1: the agent keeps leaving the mode that asks; giving up, tool calls may run without AgentRQ approval")
		e.reportModes(s)
		return
	}
	s.reenforced++
	e.mu.Unlock()
	go func() {
		// Ended: an agent left in a mode that does not ask is not carried on with.
		defer recovery.Log("acp: keeping the agent asking", e.c.fail)
		e.enforceHumanMode(e.ctx, s, modeID)
		e.reportModes(s)
	}()
}

// settleMode puts a session that has just opened into mode, when it is one
// that asks and the session is not in it already; else into one that asks
// the human, when it is in one that does not. Then it tells the workspace.
func (e *engineV1) settleMode(ctx context.Context, s *session, mode string) {
	e.mu.Lock()
	current := s.modes.CurrentModeID
	e.mu.Unlock()
	if mode != "" && mode != current && modeAsks(s.modes, mode) && e.applyMode(ctx, s, mode) == nil {
		return
	}
	e.enforceHumanMode(ctx, s, current)
	e.reportModes(s)
}

// reportModes tells the workspace the session's mode and the ones a person
// may pick, once the link is attached: while it offers any, and once more
// with none when they go.
func (e *engineV1) reportModes(s *session) {
	e.mu.Lock()
	p := agentlink.ModeReport{TaskID: b62(s.taskID), SessionID: s.id}
	if s.modes != nil {
		p.CurrentMode, p.Modes = s.modes.CurrentModeID, pickableModes(s.modes)
	}
	send := e.attached && (len(p.Modes) > 0 || s.modesShown)
	if send {
		s.modesShown = len(p.Modes) > 0
	}
	e.mu.Unlock()
	if send {
		e.ws.HandleAgentMode(e.ctx, e.linkID, p)
	}
}

// applyMode switches a session to a mode that asks, and tells the workspace
// what it is in now, switched or not, so the picker is always answered.
func (e *engineV1) applyMode(ctx context.Context, s *session, modeID string) error {
	err := e.callWithin(ctx, methodSessionSetMode, setModeRequest{SessionID: s.id, ModeID: modeID}, nil)
	if err != nil {
		zlog.Warn().Str("link", e.linkID).Err(err).Str("mode", modeID).Msg("acp v1: the agent did not switch mode")
	} else {
		e.mu.Lock()
		s.modes.CurrentModeID, s.reenforced = modeID, 0
		e.mu.Unlock()
	}
	e.reportModes(s)
	return err
}

// setMode is the human picking a mode for a session: it becomes the mode new
// sessions open in too. Only a mode that asks the human may be picked, or a
// pick would take tool calls out of AgentRQ's hands.
func (e *engineV1) setMode(acpSessionID, modeID string) bool {
	e.mu.Lock()
	s := e.sessions.byID[acpSessionID]
	ok := s != nil && s.modes != nil && modeAsks(s.modes, modeID)
	if ok {
		e.preferredMode = modeID
	}
	e.mu.Unlock()
	if ok {
		go func() {
			defer recovery.Log("acp: switching the mode", e.c.fail)
			_ = e.applyMode(e.ctx, s, modeID)
		}()
	}
	return ok
}
