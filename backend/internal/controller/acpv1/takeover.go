// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// A turn taken over: the agent is in the middle of it, and the connection it
// was prompted on is gone, with this server's older one or another server. The
// bridge kept what the agent sent meanwhile, and all of the turn before: it
// offers the turn, and once told it is taken replays the turn from its start,
// then says it has caught up. The agent is asked nothing and notices nothing.

// methodCaughtUp is the bridge's word that the turn it replayed is now live.
const methodCaughtUp = "agentrq/caughtUp"

// refusal is why an offered turn is not this connection's to take. Any other
// error is a database that did not say.
type refusal string

func (r refusal) Error() string { return string(r) }

const (
	errNoTurnKept  refusal = "the agent cannot take a session up again, so none of its turns is kept"
	errBadOffer    refusal = "the offer names no task, session or turn"
	errOtherTurn   refusal = "the task has no such session"
	errTurnClaimed refusal = "the turn ended, or another connection has it"
	errTooLate     refusal = "the offer came after the connection had gone on without one"
)

// takenTurn is a running turn this engine took over.
type takenTurn struct {
	turn  agentlink.CutTurn
	s     *session
	await func(ctx context.Context, result any) error // the agent's answer to its prompt
	ready chan struct{}                               // closed once the bridge is told
	seq   uint64                                      // its place in the queue
}

// said is a piece of reasoning or a notice, as the task shows it.
type said struct{ kind, text string }

// past is what the task already shows of a turn being replayed. The session's
// proj.rows guards calls; the rest is the update loop's alone.
type past struct {
	calls map[string][]agentlink.TakenCall
	asked map[string]bool // the calls a card asked about
	said  map[said]int
	plan  *agentlink.TelemetryReport // the last plan replayed, not saved yet
	over  bool                       // caught up; only a request of the replay, still on its way in, looks here
}

// offerFrom hands the bridge's word on its agent's running turn to takeOver,
// the first one, and answers one repeated on a new socket as the first was.
func (e *engineV1) offerFrom(ctl control) {
	e.mu.Lock()
	decided, taken := e.offerDecided, e.offerTaken
	if !decided {
		select {
		case e.offers <- ctl:
		default: // the same offer again; the answer goes out on the newest socket
		}
	}
	e.mu.Unlock()
	if !decided {
		return
	}
	if ctl.Turn != "" {
		ok := ctl.Turn == taken
		if !ok {
			zlog.Info().Str("link", e.linkID).Err(errTooLate).Msg("acp v1: did not take a running turn over")
		}
		e.answerOffer(ok)
	}
}

func (e *engineV1) answerOffer(accepted bool) {
	e.c.Control(control{Kind: "turn", Accepted: &accepted})
}

// decideOffer settles what every later offer is answered: the turn taken, ""
// for none. One that came as the wait for it ran out is answered here.
func (e *engineV1) decideOffer(taken string) {
	e.mu.Lock()
	e.offerDecided, e.offerTaken = true, taken
	var late control
	select {
	case late = <-e.offers:
	default:
	}
	e.mu.Unlock()
	if late.Turn != "" {
		e.offerFrom(late)
	}
}

// takeOver waits for the bridge to say what turn its agent is in the middle
// of, and takes that one over, attaching the link. It reports false when there
// is none, or it is not this connection's to take: the connection then starts
// as any other, and a cut turn is carried on.
func (e *engineV1) takeOver() bool {
	defer func() { e.c.replaced = nil }() // kept only to wait for
	if !e.c.takesOver {
		return false
	}
	var offer control
	select {
	case offer = <-e.offers:
	case <-time.After(e.lim.turnOffer):
	case <-e.c.Done():
	}
	if h := e.c.hub; h != nil && offer.ConnectionID != "" {
		// Offered or not, a turn the bridge's last connection still holds here is
		// this one's now: to take over, or to carry on.
		h.supersede(e.c, offer.ConnectionID)
	}
	if offer.Turn == "" {
		e.decideOffer("")
		return false
	}
	t, err := e.claim(offer)
	if err != nil {
		zlog.Info().Str("link", e.linkID).Err(err).Msg("acp v1: did not take a running turn over")
		e.decideOffer("")
		e.answerOffer(false)
		var refused refusal
		if !errors.As(err, &refused) && !e.isOver() {
			e.sayUnread(taskIDOf(offer.TaskID))
		}
		return false
	}
	// Queued before the link is there, or what comes by it would pass them.
	had := e.redeliver(t.turn, nil)
	until := time.Now()
	e.attach()
	e.redeliver(t.turn, &alreadyQueued{had, until})
	// A Stop pressed before the link was there reached nobody: it cleared the
	// mark. One on its way through the server the turn left may still do so.
	e.heedStop(t)
	time.AfterFunc(e.lim.turnOffer, func() {
		defer recovery.Log("acp: heeding a stop", e.c.fail)
		e.heedStop(t)
	})
	e.decideOffer(offer.Turn)
	e.answerOffer(true)
	close(t.ready)
	e.counted(e.deps.OnTakeOver)
	zlog.Info().Str("link", e.linkID).Int64("task_id", t.turn.TaskID).Msg("acp v1: took a running turn over")
	return true
}

// sayUnread tells the task that its turn was given up because it could not be
// read, once anything can be written again.
func (e *engineV1) sayUnread(taskID int64) {
	recovery.Go("acp: telling of a turn not taken over", func() {
		_ = e.untilRead(e.ctx, func() error {
			_, err := e.ws.PostAgentReply(e.ctx, e.linkID, taskID, noteTurnUnread)
			return err
		})
	})
}

// isOver reports whether the connection is gone for good, or going.
func (e *engineV1) isOver() bool {
	select {
	case <-e.c.Done():
		return true
	case <-e.ctx.Done():
		return true
	default:
		return false
	}
}

// taskIDOf reads a task id off the wire, 0 for anything else.
func taskIDOf(b62ID string) int64 {
	if len(b62ID) == 0 || len(b62ID) > 11 {
		return 0
	}
	for _, r := range b62ID {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return 0
		}
	}
	return max(0, monoflake.IDFromBase62(b62ID).Int64())
}

// claim checks an offered turn against what this server's own database says,
// takes it if it is this connection's to take, and sets the engine up as if it
// had started the turn itself. The bridge is believed in nothing: the task must
// be the workspace's and the account's, and the session and the turn the ones
// filed for it.
func (e *engineV1) claim(offer control) (*takenTurn, error) {
	if !e.keepsSessions() {
		return nil, errNoTurnKept
	}
	taskID := taskIDOf(offer.TaskID)
	if taskID == 0 || offer.SessionID == "" {
		return nil, errBadOffer
	}
	kept, ok, err := e.keptSession(e.ctx, taskID)
	if err != nil {
		return nil, err
	}
	if !ok || kept.SessionID != offer.SessionID {
		return nil, errOtherTurn
	}
	var taken agentlink.TakenTurn
	// The bridge holds the turn until it is answered, so a database that is away
	// costs time only. One that lost its socket meanwhile may offer it to
	// another server: the turn is then to be taken as it was first read, not as
	// that one has it.
	tries, known, carryOns, maybe := 0, false, 0, 0
	err = e.untilRead(e.ctx, func() error {
		if tries++; tries > 1 && !e.c.reaches() {
			return errNotReached
		}
		running, err := e.ws.MovableAgentTurns(e.ctx, e.linkID, e.agent.Name)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(running, func(t agentlink.CutTurn) bool { return t.TaskID == taskID && t.Token() == offer.Turn })
		if i >= 0 && !known {
			known, carryOns = true, running[i].CarryOns
		}
		// maybe counts the tries of this connection that may have been written.
		if i < 0 || running[i].CarryOns < carryOns || running[i].CarryOns > carryOns+maybe {
			ok = false
			return nil
		}
		taken, ok, err = e.ws.TakeOverTurn(e.ctx, e.linkID, running[i])
		if errors.Is(err, agentlink.ErrMaybeTaken) {
			maybe++
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errTurnClaimed
	}
	// The session is the agent's, open already; what it said as it opened is
	// only what the pickers show, so one unreadable shows none.
	var opened restoreSessionResponse
	if len(offer.Session) > 0 {
		_ = json.Unmarshal(offer.Session, &opened)
	}
	s := &session{id: kept.SessionID, taskID: taskID, busy: true, modes: opened.Modes, turn: &taken.Turn, taken: true, promptID: json.RawMessage("0"), // takenCallID
		pickModel: kept.Model, pickEffort: kept.Effort,
		proj: newProjector(e.lim.reply, e.lim.thought, e.lim.tool),
		past: &past{calls: taken.Calls, asked: map[string]bool{}, said: map[said]int{}}}
	for key := range taken.Asked {
		if callID, ok := strings.CutPrefix(key, s.id+":"); ok {
			s.past.asked[callID] = true
		}
	}
	for _, r := range taken.Said {
		s.past.said[said{r.Kind, r.Text}]++
	}
	s.configID, s.current, s.models, _ = modelsFrom(opened.ConfigOptions)
	s.effortID, s.effort, s.efforts, _ = effortFrom(opened.ConfigOptions)
	if err := e.registerSession(s); err != nil {
		return nil, err
	}
	t := &takenTurn{turn: taken.Turn, s: s, await: e.peer.adopt(), ready: make(chan struct{})}
	t.seq = e.q.takeOver(t)
	e.mu.Lock()
	s.seq = t.seq // Send now may come before the turn is awaited
	e.mu.Unlock()
	return t, nil
}

// heedStop stops a turn taken over whose mark is gone while it still runs: the
// person pressed Stop where this link could not hear it.
func (e *engineV1) heedStop(t *takenTurn) {
	runs := func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return t.s.busy && t.s.taken && e.cause == nil
	}
	// Looked at again after: it can take long to read, and the session may be
	// at its next turn by then.
	if runs() && e.holderOf(e.ctx, t.turn) == agentlink.TurnOver && runs() {
		// This turn alone: what waits behind it may be newer than the Stop.
		e.q.cancelTurn(t.turn.TaskID, t.seq)
		e.cancelTurn(t.s)
	}
}

// holderOf is who runs the turn, asked until the database says.
func (e *engineV1) holderOf(ctx context.Context, t agentlink.CutTurn) (h agentlink.TurnHolder) {
	_ = e.untilRead(ctx, func() error {
		if h = e.ws.HolderOfTurn(ctx, t); h == agentlink.TurnUnread {
			return errHolderUnread
		}
		return nil
	})
	return h
}

const (
	errHolderUnread err = "who runs the turn could not be read"
	errNotReached   err = "the bridge is not reached"
)

// alreadyQueued is what redeliver has queued, and until when to look for more.
type alreadyQueued struct {
	ids   []int64
	until time.Time
}

// redeliver queues what the person wrote since the agent was prompted, but for
// what had says is queued: it waited behind the turn on a connection that is
// gone, or reached none. It returns the messages queued.
func (e *engineV1) redeliver(t agentlink.CutTurn, had *alreadyQueued) (ids []int64) {
	if had == nil {
		had = &alreadyQueued{until: time.Now()}
	}
	after := t.StartedAt
	if t.CarriedOnAt.After(after) {
		after = t.CarriedOnAt // the prompt that carried it on had what came before
	}
	var written []agentlink.Message
	err := e.untilRead(e.ctx, func() (err error) {
		written, err = e.ws.WrittenSince(e.ctx, t.TaskID, after, had.until)
		return err
	})
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("acp v1: could not read what was written while a turn changed hands")
	}
	for _, m := range written {
		if slices.Contains(had.ids, m.ID) {
			continue
		}
		e.q.deliverWritten(t.TaskID, "[Reply to task "+b62(t.TaskID)+"] "+m.Text, strings.TrimLeft(m.Text, " \t\r\n"), m)
		ids = append(ids, m.ID)
	}
	return ids
}

// isCommand reports whether text, typed in a task, opens with a slash command
// the agent advertised, or one of AgentRQ's own.
func (e *engineV1) isCommand(taskID int64, text string) bool {
	name, ok := strings.CutPrefix(text, "/")
	fields := strings.Fields(name)
	if !ok || len(fields) == 0 || !strings.HasPrefix(name, fields[0]) {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var commands []agentlink.Command
	if e.commands != nil {
		commands = e.commands.Commands
	}
	// An agent that advertises none of its own has AgentRQ's all the same.
	commands = e.withOwnCommands(e.sessions.byTask[taskID], commands)
	return slices.ContainsFunc(commands, func(c agentlink.Command) bool { return c.Name == fields[0] })
}

// stoppedReplay reports whether a request of s comes from the replay of a turn
// that was stopped as it moved: the person is not to be asked it again.
func (e *engineV1) stoppedReplay(ctx context.Context, s *session) bool {
	return isReplayed(ctx) && e.turnOf(s) != nil && e.q.cancelledSince(e.taskOf(s), 0)
}

// runTaken waits for the end of a turn taken over, and ends it as its own.
func (e *engineV1) runTaken(d delivery) {
	t := d.taken
	select {
	case <-t.ready:
	case <-e.ctx.Done():
		return
	}
	if t.s.modes != nil {
		e.settleMode(e.ctx, t.s, "")
	}
	e.awaitTurn(t.s, d, func(ctx context.Context, result any, sent func()) error {
		sent() // its prompt went out on an earlier connection
		return t.await(ctx, result)
	})
}

// replayedCtx marks a request the bridge replayed of a turn taken over.
type replayedCtx struct{}

func isReplayed(ctx context.Context) bool { return ctx.Value(replayedCtx{}) != nil }

// caughtUp ends a replay: from here on the agent's updates are new. What was
// held back meanwhile goes out as it now stands.
func (e *engineV1) caughtUp() {
	e.mu.Lock()
	var s *session
	for _, c := range e.sessions.byID {
		if c.past != nil && !c.past.over {
			s = c
		}
	}
	e.mu.Unlock()
	if s == nil {
		return
	}
	plan := s.past.plan
	running := e.endPast(s)
	if plan != nil {
		e.ws.HandleAgentTelemetry(e.ctx, e.linkID, *plan)
	}
	if running {
		e.openDraft(s)
		if s.proj.replySoFar() != "" {
			e.scheduleDraft(s)
		}
	}
}

// endPast ends the replay of a taken turn's past, and reports whether the
// turn is still running.
func (e *engineV1) endPast(s *session) bool {
	s.proj.rows.Lock()
	defer s.proj.rows.Unlock()
	e.mu.Lock()
	s.past.over = true
	running := s.busy
	e.mu.Unlock()
	for _, tc := range s.proj.running() {
		e.streamActivity(s, tc, false)
	}
	return running
}

// pastOf is what the task shows already of the session's turn while it is
// replayed, nil once it has caught up.
func (e *engineV1) pastOf(s *session) *past {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.past == nil || s.past.over {
		return nil
	}
	return s.past
}

// alreadySaid reports whether the task shows a piece of reasoning or a notice
// from before its turn was taken over, once for each time it does.
func (e *engineV1) alreadySaid(s *session, kind, text string) bool {
	p := e.pastOf(s)
	if p == nil || p.said[said{kind, text}] == 0 {
		return false
	}
	p.said[said{kind, text}]--
	return true
}

// adoptRow gives a replayed call the row it already has. s.proj.rows is held.
func (e *engineV1) adoptRow(s *session, callID string) { s.proj.adoptFrom(e.pastOf(s), callID) }

func (pr *projector) adoptFrom(p *past, callID string) {
	key := agentlink.CallKey(callID)
	if p == nil || len(p.calls[key]) == 0 || pr.toolCall(callID).row != 0 {
		return
	}
	c := p.calls[key][0]
	p.calls[key] = p.calls[key][1:]
	// The id may be used again later in the turn: a row between this use's and
	// the next one's is of another request of this one.
	others, prefix := map[string]agentlink.TakenCall{}, agentlink.RequestCallID(callID, "")
	for k, rows := range p.calls {
		asks, ok := strings.CutPrefix(k, prefix)
		if !ok {
			continue
		}
		for _, r := range rows {
			if r.Row > c.Row && (len(p.calls[key]) == 0 || r.Row < p.calls[key][0].Row) {
				others[asks] = r
			}
		}
	}
	pr.adopt(callID, c, p.asked[callID], others)
}

// leavingTurn decides whether the turn the connection's end cuts off
// goes on elsewhere, and is nobody's here to end: no note, no footer, and its
// cards stay open.
func (e *engineV1) leavingTurn(cause error) *session {
	e.mu.Lock()
	var s *session
	var turn agentlink.CutTurn
	for _, c := range e.sessions.byID {
		if c.busy && !c.restarting && c.turn != nil && !c.posting {
			s, turn = c, *c.turn
		}
	}
	e.mu.Unlock()
	if s == nil || !e.c.takesOver {
		return nil
	}
	moved := errors.Is(cause, errServerShutdown) || errors.Is(cause, errAccountReleased) || errors.Is(cause, errReplaced)
	switch e.ws.HolderOfTurn(context.Background(), turn) {
	case agentlink.TurnOthers:
		return s
	case agentlink.TurnOver: // ended elsewhere, unless it was stopped here
		if !e.q.cancelledSince(turn.TaskID, 0) {
			return s
		}
	case agentlink.TurnMine, agentlink.TurnUnread:
		if moved && e.movable(turn) {
			return s
		}
	}
	return nil
}

// movable reports whether another connection could take the turn over: not
// once somebody has taken its task from the agent, and its end is then ours.
func (e *engineV1) movable(t agentlink.CutTurn) bool {
	running, err := e.ws.MovableAgentTurns(context.Background(), e.linkID, e.agent.Name)
	return err != nil || slices.ContainsFunc(running, func(c agentlink.CutTurn) bool { return c.TaskID == t.TaskID && t.Held(c) })
}

// leaves reports whether the task's turn goes on on another connection.
func (e *engineV1) leaves(taskID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.leaving != nil && e.leaving.taskID == taskID
}

// waiting is ctx for what a session waits on the person for: it ends when ctx
// does, but only the session whose turn goes on elsewhere hears that it moves.
func (e *engineV1) waiting(ctx context.Context, taskID int64) (context.Context, context.CancelFunc) {
	own, end := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		defer recovery.Log("acp: ending a wait", e.c.fail)
		cause := context.Cause(ctx)
		if errors.Is(cause, agentlink.ErrTurnMoves) && !e.leaves(taskID) {
			cause = errPeerClosed
		}
		end(cause)
	})
	return own, func() { stop(); end(nil) }
}

// turnOf is the session's running turn as marked, nil for none.
func (e *engineV1) turnOf(s *session) *agentlink.CutTurn {
	e.mu.Lock()
	defer e.mu.Unlock()
	return s.turn
}

// turnsOf is the running turns of the sessions, as marked.
func (e *engineV1) turnsOf(cut map[int64]*session) []agentlink.CutTurn {
	var turns []agentlink.CutTurn
	for _, s := range cut {
		if t := e.turnOf(s); t != nil {
			turns = append(turns, *t)
		}
	}
	return turns
}
