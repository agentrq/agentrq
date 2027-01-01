// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	errInitTimeout     err = "the agent did not answer initialize"
	errVersion         err = "the agent speaks another ACP version"
	errAuthUnavailable err = "the agent needs a login AgentRQ cannot run"
	errProcessExited   err = "the agent process exited"
	errNoSessionID     err = "the agent opened a session with no id"
	// What refuse tells the bridge, ahead of the detail.
	errUnreadableInitialize err = "the agent's initialize answer could not be read"
	errSpeaksACP            err = "this agent speaks ACP"
	errNeedsSignIn          err = "the agent is not signed in on this machine"
)

// maxStderrLines is how much of the agent's stderr is kept for the log line
// written when it exits.
const maxStderrLines = 40

// EngineDeps is what app hands the engine.
type EngineDeps struct {
	Workspace  func(workspaceID int64, userID string) Workspace // app: the MCP manager's Get
	MCPURL     string                                           // app: hosts.Deployment.WorkspaceMCPURL
	AppVersion string
	OnConnect  func(ctx context.Context, workspaceID int64, userID string) // telemetry, Task 6
	OnTurn     func(ctx context.Context, workspaceID int64, userID string) // telemetry, Task 6
	OnLogout   func(ctx context.Context, workspaceID int64, userID string) // telemetry
	// OnRestore counts a task's session taken up again, OnRestoreFail one
	// that could not be, whose task went on in a new session.
	OnRestore     func(ctx context.Context, workspaceID int64, userID string)
	OnRestoreFail func(ctx context.Context, workspaceID int64, userID string)
	// OnRestart counts a task's session restarted onto a model or level the
	// agent would not switch it to live.
	OnRestart func(ctx context.Context, workspaceID int64, userID string)
	// OnStreamed counts a turn whose answer or reasoning was shown as the
	// agent wrote it.
	OnStreamed func(ctx context.Context, workspaceID int64, userID string)
	// OnModeSelect counts a mode picked with /mode.
	OnModeSelect func(ctx context.Context, workspaceID int64, userID string)
	// OnTakeOver counts a running turn taken over.
	OnTakeOver func(ctx context.Context, workspaceID int64, userID string)
}

// update is one item of the ordered update queue: a notification; a barrier
// a turn waits on so that every update that arrived before the prompt's
// answer is applied before the turn is flushed; a session to register; or the
// end of a replay.
type update struct {
	n          sessionNotification
	barrier    chan struct{}
	register   *session
	registered chan []*session // the sessions registering evicted
	caughtUp   bool
}

// engineLimits is the engine's copy of the package's timings and bounds,
// taken when it is created, so that a test shrinking one never races an
// older connection.
type engineLimits struct {
	initialize, idleSession, call, permission, cancelSettle, draft, activity, carryOnLook, turnOffer, closedLook, readWait, readMost, carryOnUnread, askAfter time.Duration
	sessions, reply, thought, tool, early                                                                                                                     int
	carryOns                                                                                                                                                  []time.Duration
}

func currentLimits() engineLimits {
	return engineLimits{initialize: initializeTimeout, idleSession: idleSessionWait, call: callTimeout, permission: defaultPermissionWait,
		cancelSettle: cancelSettleWait, draft: draftEvery, activity: toolActivityEvery, turnOffer: turnOfferWait,
		sessions: maxSessions, reply: maxReplyBytes, thought: maxThoughtBytes, tool: maxToolCallsKept, early: maxEarlyUpdates,
		carryOns: carryOnWaits, carryOnLook: carryOnLook,
		closedLook: closedLook, readWait: readWait, readMost: readMost, carryOnUnread: carryOnUnread, askAfter: askAfter}
}

// engineV1 is the ACP client for one bridge connection: the agent behind it,
// its sessions, and the turns they run.
//
// Never call a peer method while holding mu.
type engineV1 struct {
	deps   EngineDeps
	c      *connection
	ws     Workspace
	peer   *peer
	link   *link
	linkID string
	lim    engineLimits
	ctx    context.Context
	stop   context.CancelFunc
	q      *turnQueue

	updates chan update
	applied chan struct{}         // closed once the update loop has stopped
	offers  chan control          // the bridge's first word on its agent's running turn
	early   []sessionNotification // updates for a session not yet registered; the update loop's alone

	// set once by the handshake, read-only afterwards
	agent       agentlink.IdentityReport
	caps        agentCapabilities
	authMethods []authMethod

	opened atomic.Uint64 // sessions asked for, to name each to the workspace's MCP server

	mu              sync.Mutex
	sessions        sessionSet
	idle            *session      // opened at connect, not yet adopted by a task
	idlePending     chan struct{} // closed when the idle session has opened (or failed)
	preferredModel  string
	preferredEffort string
	preferredMode   string // the mode last picked, which new sessions are put in
	commands        *agentlink.CommandsReport
	attached        bool
	permissions     map[string]*pendingPermission      // by request id
	urlQuestions    map[string]context.CancelCauseFunc // url questions still open, by elicitation id
	stderr          []string
	asking          map[int64]agentlink.CutTurn // the questions after an outage not yet through, by task
	looked          bool                        // the first look for cut turns has begun
	carrying        *agentlink.CutTurn          // the cut turn being carried on, as counted; nil for none
	cause           error                       // why the connection is ending, once it is
	offerDecided    bool                        // what the bridge is told of a running turn is settled
	offerTaken      string                      // the turn taken over, "" for none
	endOnce         sync.Once
	leaving         *session       // the session whose turn goes on elsewhere as the connection ends
	writing         sync.WaitGroup // turns posting their end, and requests being answered; added to under mu, before cause is set
}

// NewEngineFactory is what app hands Handler.NewEngine.
func NewEngineFactory(d EngineDeps) func(c *connection) engine {
	return func(c *connection) engine {
		ctx, stop := context.WithCancel(context.Background())
		e := &engineV1{deps: d, c: c, linkID: "acp1:" + c.ID(), lim: currentLimits(), ctx: ctx, stop: stop,
			updates: make(chan update, updateQueueCap), applied: make(chan struct{}), offers: make(chan control, 1), sessions: newSessionSet(),
			preferredModel: c.Meta().Model, preferredEffort: c.Meta().Effort, preferredMode: c.Meta().Mode, permissions: map[string]*pendingPermission{},
			urlQuestions: map[string]context.CancelCauseFunc{}}
		e.link = &link{e: e}
		e.ws = d.Workspace(c.WorkspaceID(), c.UserID())
		e.peer = newPeer(c.Send, e)
		e.peer.sendAnswer, e.peer.resumes = c.SendAnswer, c.Resumes
		e.q = newTurnQueue(e.runTurn, e.askForWork)
		c.OnFrame(e.peer.receive)
		c.OnControl(e.onControl)
		c.OnLost(e.carryOnLost)
		return e
	}
}

func (e *engineV1) run(_ context.Context, c *connection) error {
	go func() {
		defer close(e.applied)
		defer recovery.Log("acp: applying updates", e.c.fail)
		e.applyUpdates()
	}()
	go func() {
		defer recovery.Log("acp: ending a connection")
		<-c.Done()
		e.ending(c.Err())
	}()
	defer e.teardown()
	if err := e.handshake(); err != nil {
		return err
	}
	if e.takeOver() {
		<-c.Done()
		return c.Err()
	}
	if err := e.openIdleSession(); err != nil {
		return err
	}
	select {
	case <-c.Done():
		return c.Err()
	default:
	}
	e.attach()
	<-c.Done()
	return c.Err()
}

func (e *engineV1) handshake() error {
	ctx, cancel := context.WithTimeout(e.ctx, e.lim.initialize)
	defer cancel()
	var raw json.RawMessage
	err := e.peer.call(ctx, methodInitialize, initializeRequest{
		ProtocolVersion:    ProtocolVersion,
		ClientCapabilities: clientCaps,
		ClientInfo:         implementation{Name: "agentrq", Title: "AgentRQ", Version: e.deps.AppVersion},
	}, &raw)
	if errors.Is(err, context.DeadlineExceeded) {
		e.c.Control(control{Kind: "restart", Reason: "the agent did not answer initialize within a minute"})
		e.c.endWith(closeRestart, "restart", errInitTimeout)
		return errInitTimeout
	}
	if err != nil {
		return err
	}
	var r initializeResponse
	if err := r.decode(raw); err != nil {
		e.refuse("protocol_error", fmt.Errorf("%w: %w", errUnreadableInitialize, err), websocket.ClosePolicyViolation)
		return err
	}
	if r.ProtocolVersion != ProtocolVersion {
		e.refuse("version_mismatch", fmt.Errorf("%w v%d; start it with --acp-version %d", errSpeaksACP, r.ProtocolVersion, r.ProtocolVersion), closeVersion)
		return errVersion
	}
	e.caps, e.authMethods = r.AgentCapabilities, r.AuthMethods
	launchedAs := e.c.Meta().Agent
	e.agent = agentlink.IdentityReport{Agent: launchedAs, Name: launchedAs}
	if r.AgentInfo != nil {
		e.agent = agentlink.IdentityReport{Agent: launchedAs, Name: r.AgentInfo.Name, Title: r.AgentInfo.Title, Version: r.AgentInfo.Version}
		if e.agent.Title == e.agent.Name {
			e.agent.Title = ""
		}
	}
	return nil
}

// refuse tells the bridge why with an error frame, then closes with code. The
// close frame carries only the error code: a close reason is capped at 123
// bytes, and the message is often longer.
func (e *engineV1) refuse(errCode string, reason error, code int) {
	e.c.Control(control{Kind: "error", Error: errCode, Message: reason.Error()})
	e.c.endWith(code, errCode, reason)
}

// openIdleSession opens the session the first task adopts, which is also how
// AgentRQ learns the agent's models and commands before any task runs. An
// agent that is slow to open one is waited for at most idleSessionWait.
func (e *engineV1) openIdleSession() error {
	pending := make(chan struct{})
	e.mu.Lock()
	e.idlePending = pending
	e.mu.Unlock()
	result := make(chan error, 1)
	go func() {
		s, err := e.idleSession()
		e.mu.Lock()
		if err == nil {
			e.idle = s
		}
		e.idlePending = nil
		e.mu.Unlock()
		close(pending)
		result <- err
	}()
	select {
	case err := <-result:
		if errors.Is(err, errAuthUnavailable) {
			e.refuse("auth_required", e.loginRequired(), closeAuthRequired)
			return err
		}
		if err != nil {
			zlog.Warn().Str("link", e.linkID).Err(err).Msg("acp v1: could not open a session to learn what the agent offers; the first task will open one")
		}
		return nil
	case <-time.After(e.lim.idleSession):
		zlog.Warn().Str("link", e.linkID).Msg("acp v1: the agent has not opened a session in time; carrying on without knowing what it offers")
		return nil
	}
}

// idleSession is newSession for openIdleSession, whose waiters are answered
// though it panics.
func (e *engineV1) idleSession() (s *session, err error) {
	defer recovery.Into(&err, "acp: opening a session")
	return e.newSession(e.ctx, 0, agentlink.Choice{})
}

// loginRequired says how to sign the agent in: from AgentRQ, where Start
// becomes Sign in for an agent that is not signed in, so no terminal on the
// machine is needed. An agentrqd too old to say an agent is signed out never
// shows Sign in, so the sentence says what its absence means.
func (e *engineV1) loginRequired() error {
	return fmt.Errorf("%w: sign it in from AgentRQ (Sign in, where you start it; no Sign in there means agentrqd on this machine needs an update), then start it again", errNeedsSignIn)
}

// attach makes the agent visible: the link first, then everything it reported
// while it was coming up (a report before the link exists would be pruned as
// belonging to no live session), then a task if the agent has none.
func (e *engineV1) attach() {
	e.ws.AttachAgentLink(e.link)
	// By then an agent whose turn was left running is back with it, or gone.
	time.AfterFunc(e.c.timing.grace+e.lim.turnOffer, func() {
		defer recovery.Log("acp: closing turns left running")
		if !e.isEnding() && !e.c.serverClosing() {
			e.ws.CloseLeftTurns(e.ctx)
		}
	})
	e.mu.Lock()
	e.attached = true
	idle, commands := e.idle, e.commands
	for _, s := range e.sessions.byTask {
		idle = s // a turn taken over is attached with its session, and opens no idle one
	}
	var own []agentlink.Command
	if commands == nil {
		own = e.withOwnCommands(idle, nil)
	}
	e.mu.Unlock()
	if e.agent.Name != "" {
		e.ws.HandleAgentIdentity(e.ctx, e.linkID, e.agent)
	}
	if idle != nil {
		e.reportModels(idle)
		e.reportEffort(idle)
		e.reportModes(idle)
	}
	if len(own) > 0 {
		p := agentlink.CommandsReport{Commands: own}
		if idle != nil {
			p.SessionID = idle.id
		}
		commands = &p
	}
	if commands != nil {
		e.ws.HandleAgentCommands(e.ctx, e.linkID, *commands)
	}
	if e.deps.OnConnect != nil {
		e.deps.OnConnect(e.ctx, e.c.WorkspaceID(), e.c.UserID())
	}
	e.mu.Lock()
	e.looked = true
	e.mu.Unlock()
	e.carryOn()
	if e.q.free() {
		e.askForWork()
	}
}

// askForWork is the queue saying the slot is free with nothing waiting. It never
// runs OfferNextTask on the caller's goroutine: that may be a link method the
// poller called while holding the lock OfferNextTask takes.
func (e *engineV1) askForWork() {
	recovery.Go("acp: offering the next task", func() { e.ws.OfferNextTask(e.ctx) })
}

func (e *engineV1) onControl(ctl control) {
	switch ctl.Kind {
	case "turn":
		e.offerFrom(ctl)
	case "stderr":
		e.mu.Lock()
		e.stderr = append(e.stderr, ctl.Lines...)
		if n := len(e.stderr) - maxStderrLines; n > 0 {
			e.stderr = append([]string(nil), e.stderr[n:]...)
		}
		e.mu.Unlock()
	case "exit":
		e.mu.Lock()
		lines := e.stderr
		e.mu.Unlock()
		ev := zlog.Warn().Str("link", e.linkID).Strs("stderr", lines)
		if ctl.Code != nil {
			ev = ev.Int("code", *ctl.Code)
		}
		if ctl.Signal != nil {
			ev = ev.Str("signal", *ctl.Signal)
		}
		ev.Msg("acp v1: the agent process exited")
		e.ending(errProcessExited)
		e.c.End(errProcessExited)
	default:
		zlog.Debug().Str("link", e.linkID).Str("kind", ctl.Kind).Msg("acp v1: ignoring a control frame")
	}
}

// ending records why the connection is ending, the first reason given, and
// fails every call still waiting on the agent. The reason is set first, so a
// turn cut off by it posts nothing and teardown posts its note instead. Whether
// that turn goes on elsewhere is settled before a waiting request sees its
// context end, which then leaves its card open. Every caller returns with that
// done.
func (e *engineV1) ending(cause error) {
	if cause == nil {
		cause = errPeerClosed
	}
	e.mu.Lock()
	if e.cause == nil {
		e.cause = cause
	}
	e.mu.Unlock()
	e.endOnce.Do(func() {
		e.mu.Lock()
		first := e.cause
		e.mu.Unlock()
		var why error
		if s := e.leavingTurn(first); s != nil {
			why = agentlink.ErrTurnMoves
			e.mu.Lock()
			e.leaving = s
			// An answer from now on is kept on its card.
			maps.DeleteFunc(e.permissions, func(_ string, p *pendingPermission) bool { return p.sessionID == s.id })
			e.mu.Unlock()
		}
		e.peer.close(errPeerClosed, why)
	})
}

// teardown runs once the connection is over: one note for every turn it cut
// off, every waiting permission answered and its card closed, and the link
// gone.
func (e *engineV1) teardown() {
	// Deferred, so a panic on the way, as a refused id makes, still ends the
	// engine.
	defer e.stop()
	e.ending(e.c.Err())
	e.mu.Lock()
	cause, attached, leaving := e.cause, e.attached, e.leaving
	cut := map[int64]*session{}
	idle := map[int64]bool{}
	for _, s := range e.sessions.byID {
		switch {
		case s == leaving:
		case s.busy && !s.restarting && !s.posting:
			cut[s.taskID] = s
		case s.taskID != 0 && !s.restarting:
			// A restart is no turn, and teardown says nothing of it; nor of a
			// turn whose own end is being posted.
			idle[s.taskID] = true
		}
	}
	e.mu.Unlock()
	if leaving != nil {
		// Whoever takes the turn over reads what this connection wrote of
		// it: nothing of it is written once teardown is over.
		e.stop()
		<-e.applied
	}
	// A turn that had its answer in time is posted before its links go.
	e.writing.Wait()
	e.tellCut(cause, cut, leaving)
	if attached {
		// Taken before the detach, which lets the link's name go: a block
		// made a grace window later still names the agent.
		agentCtx := e.ws.TaskAgentContext(context.Background(), e.linkID)
		e.ws.DetachAgentLink(context.Background(), e.linkID)
		for _, taskID := range e.ws.TasksLeftTo(e.linkID) {
			idle[taskID] = true
		}
		// A removed member's bridge cannot come back either.
		if errors.Is(cause, errGraceExpired) || errors.Is(cause, errAccessEnded) || errors.Is(cause, errGatewayGone) {
			// A killed gateway started again is another connection, which found
			// this one still holding the cut turns when it looked.
			// A question that still waited has no busy session to tell of it.
			e.mu.Lock()
			asking := slices.Collect(maps.Values(e.asking))
			e.mu.Unlock()
			e.c.tellLost(append(e.turnsOf(cut), asking...))
		}
		// After the detach, so no new task is offered to the link meanwhile.
		switch {
		case errors.Is(cause, errServerShutdown), errors.Is(cause, errAccountReleased), len(idle) == 0:
		case errors.Is(cause, errBridgeBye), errors.Is(cause, errGatewayGone), errors.Is(cause, errProcessExited), errors.Is(cause, errReplaced), errors.Is(cause, errTokenRetired):
			// Often a relaunch, or the bridge is back already and its new
			// link, once attached, is left the tasks: they stay ongoing for a grace window,
			// for the agent to come back to. Not once the server is going,
			// nor once the account has moved: the agent comes back there.
			releases := e.c.accountReleases()
			time.AfterFunc(e.c.timing.grace, func() {
				defer recovery.Log("acp: blocking a gone agent's tasks")
				if !e.c.serverClosing() && e.c.accountReleases() == releases {
					e.blockEndedTasks(agentCtx, idle)
				}
			})
		default:
			e.blockEndedTasks(agentCtx, idle)
		}
	}
}

// tellCut tells of what the connection's end cut off: a note and an end for
// each turn, and every waiting permission answered and its card closed. A
// panic here stops the telling only: the link is still detached after it.
func (e *engineV1) tellCut(cause error, cut map[int64]*session, leaving *session) {
	defer recovery.Log("acp: telling of cut turns")
	note := noteConnectionLost
	switch {
	case errors.Is(cause, errProcessExited):
		note = noteProcessExited
	case errors.Is(cause, errBridgeBye), errors.Is(cause, errGatewayGone):
		note = noteGatewayShutDown
	case errors.Is(cause, errServerShutdown):
		note = noteRestarted
	}
	// A released account's turns go on at its new owner, which carries them
	// on: no note says the connection was lost. The footer still ends the
	// turn, as every turn's end must, or the composer stays locked.
	released := errors.Is(cause, errAccountReleased)
	var slowed int64
	var wait time.Duration
	if leaving == nil {
		slowed, wait = e.slowCarryOn(errors.Is(cause, errProcessExited))
		if slowed != 0 && !e.ws.TaskOngoing(e.ctx, slowed) {
			slowed = 0 // nothing carries on a task its agent has closed
		}
	}
	for taskID, s := range cut {
		e.endDraft(s)
		switch {
		case taskID == slowed && released:
			e.note(taskID, noteMoved+carriesOnIn(wait))
		case taskID == slowed:
			e.note(taskID, note+carriesOnIn(wait))
		case !released:
			e.note(taskID, note)
		default:
			e.turnMoves(s)
		}
		e.postTurnEnd(taskID, s)
	}
	if leaving != nil {
		e.endDraft(leaving)
		if released || errors.Is(cause, errServerShutdown) {
			e.turnMoves(leaving)
		}
		e.ws.LeaveTurn(e.linkID, leaving.taskID)
	}
	for _, requestID := range e.settlePermissions("") {
		e.ws.ClosePermissionRequest(context.Background(), requestID)
	}
}

func (e *engineV1) turnMoves(s *session) {
	if t := e.turnOf(s); t != nil {
		e.ws.TurnMoves(context.Background(), *t)
	}
}

// blockEndedTasks moves the tasks the agent held a session for, with no turn
// running on them, from ongoing to blocked, each with a note: the agent that
// had them is gone, so nobody works on them until the person answers. A cut
// turn's task stays ongoing, for the next connection to carry on with, and so
// does every task when the server itself is going away, or the agent came back
// within the grace window (BlockEndedTask's to say). It may run after the engine
// stopped, so it works in ctx, which names the agent, not the engine's.
func (e *engineV1) blockEndedTasks(ctx context.Context, tasks map[int64]bool) {
	for taskID := range tasks {
		blocked, err := e.ws.BlockEndedTask(ctx, e.linkID, taskID)
		if err != nil {
			zlog.Warn().Err(err).Int64("task_id", taskID).Msg("acp v1: could not block a task whose agent session ended")
			continue
		}
		if !blocked {
			continue
		}
		if _, err := e.ws.PostAgentReply(ctx, e.linkID, taskID, noteSessionEnded); err != nil {
			zlog.Error().Err(err).Int64("task_id", taskID).Msg("acp v1: could not post a turn note")
		}
	}
}

// request answers the agent's requests: permissions and questions. Every
// other client method is refused, the file system and the terminal among
// them: AgentRQ declared neither, and cannot reach the agent's machine.
func (e *engineV1) request(ctx context.Context, method string, params json.RawMessage) (any, *rpcError) {
	if !e.startWriting(nil) {
		return nil, &rpcError{Code: codeInternalError, Message: errPeerClosed.Error()}
	}
	defer e.writing.Done()
	switch method {
	case methodRequestPermission:
		return e.requestPermission(ctx, params)
	case methodElicitationCreate:
		return e.createElicitation(ctx, params)
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: method + " is not supported by AgentRQ"}
}

// notification queues a session update, in arrival order, for applyUpdates.
// A full queue holds the reader back rather than dropping the update: the
// frame has been counted, so a dropped one could never be replayed.
func (e *engineV1) notification(method string, params json.RawMessage) {
	if method == methodElicitationComplete {
		e.completeElicitation(params)
		return
	}
	if method == methodCaughtUp {
		e.enqueue(update{caughtUp: true})
		return
	}
	if method != methodSessionUpdate {
		zlog.Debug().Str("link", e.linkID).Str("method", method).Msg("acp v1: ignoring a notification")
		return
	}
	var n sessionNotification
	if json.Unmarshal(params, &n) != nil {
		zlog.Debug().Str("link", e.linkID).Msg("acp v1: ignoring a session update that is not an object")
		return
	}
	e.enqueue(update{n: n})
}

// startWriting reports whether the connection still stands, and if so holds its
// teardown until e.writing.Done. ending is the session whose turn's end is
// written, nil for anything else.
func (e *engineV1) startWriting(ending *session) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cause != nil {
		return false
	}
	if ending != nil {
		ending.posting = true
	}
	e.writing.Add(1)
	return true
}

// enqueue puts an item on the update queue, unless the engine has stopped.
func (e *engineV1) enqueue(u update) bool {
	select {
	case e.updates <- u:
		return true
	case <-e.ctx.Done():
		return false
	}
}

// applyUpdates is the only place session updates are applied, one at a time,
// in the order they arrived.
func (e *engineV1) applyUpdates() {
	for {
		select {
		case <-e.ctx.Done():
			return
		case u := <-e.updates:
			switch {
			case u.register != nil:
				u.registered <- e.register(u.register)
			case u.barrier != nil:
				close(u.barrier)
			case u.caughtUp:
				e.caughtUp()
			default:
				e.applyUpdate(u.n)
			}
		}
	}
}

// register adds a session on the update loop, so that no update can be
// applied between the agent's answer and the session being known: an agent
// commonly reports its commands and options the moment it has answered. What
// came for it before then is applied now, in the order it came.
func (e *engineV1) register(s *session) []*session {
	e.mu.Lock()
	e.sessions.add(s)
	evicted := e.sessions.evict(e.lim.sessions)
	e.mu.Unlock()
	var later []sessionNotification
	for _, n := range e.early {
		if n.SessionID == s.id {
			e.applyUpdate(n)
		} else {
			later = append(later, n)
		}
	}
	e.early = later
	return evicted
}

// holdEarly keeps an update for a session the agent may be about to answer
// for. The oldest goes past maxEarlyUpdates: an agent naming sessions that
// never open cannot grow it.
func (e *engineV1) holdEarly(n sessionNotification) {
	e.early = append(e.early, n)
	if len(e.early) > e.lim.early {
		e.early = append([]sessionNotification(nil), e.early[1:]...)
	}
}

// barrier waits until the update queue has applied everything enqueued before
// this call. The reader enqueues notifications in arrival order and resolves
// responses as they come, so a barrier queued after the prompt's answer comes
// after every update the agent sent before it.
func (e *engineV1) barrier() {
	done := make(chan struct{})
	if e.enqueue(update{barrier: done}) {
		select {
		case <-done:
		case <-e.ctx.Done():
		}
	}
}

// callWithin is a call with the ordinary deadline: everything but a prompt
// and a login, which wait for the agent or a human as long as they take.
func (e *engineV1) callWithin(ctx context.Context, method string, params, result any) error {
	ctx, cancel := context.WithTimeout(ctx, e.lim.call)
	defer cancel()
	return e.peer.call(ctx, method, params, result)
}

// errorText is what a note quotes of an error: the agent's own message when
// the agent answered with one.
func errorText(err error) string {
	var rerr *rpcError
	if errors.As(err, &rerr) {
		return rerr.Message
	}
	return err.Error()
}

// untilRead is agentlink.UntilRead for as long as the connection stands too.
func (e *engineV1) untilRead(ctx context.Context, read func() error) error {
	ctx, end := context.WithCancel(ctx)
	defer end()
	recovery.Go("acp: ending a read", func() {
		select {
		case <-e.c.Done():
			end()
		case <-ctx.Done():
		}
	})
	return agentlink.UntilRead(ctx, e.lim.readWait, e.lim.readMost, read)
}

func (e *engineV1) note(taskID int64, text string) {
	if _, err := e.ws.PostAgentReply(e.ctx, e.linkID, taskID, text); err != nil {
		zlog.Error().Err(err).Int64("task_id", taskID).Msg("acp v1: could not post a turn note")
	}
}

// b62 is a task id as the workspace's payloads spell it, "" for none.
func b62(id int64) string {
	if id == 0 {
		return ""
	}
	return monoflake.ID(id).String()
}
