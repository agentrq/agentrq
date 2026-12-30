// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/unidiff"
	zlog "github.com/rs/zerolog/log"
)

// truncatedMarker ends a reply or thought cut at its cap.
const truncatedMarker = "\n\n[truncated]"

// terminalOutput is the output of a call whose output went to a terminal:
// AgentRQ claims none, so it stayed in the agent's own.
const terminalOutput = "Output stayed in the agent's terminal."

// toolCall is what is remembered of a call the agent has not finished, for a
// permission request that names it only by id, and for its tool_calls row.
type toolCall struct {
	id, title, name string
	rawInput        json.RawMessage
	given           string          // the name the agent gave; name may be read from the input
	own             string          // our own tool its last request was allowed as: for its row, never for another request
	input           json.RawMessage // as the agent sent it; rawInput is the arguments in it
	mcpCall         bool            // the input came marked as an MCP call
	row             int64           // the tool_calls row recorded for it, 0 for none yet
	gated           bool            // a permission request asked about it, and owns its row
	allowed         bool            // that request was answered with an allow option
	shown           string          // the status its row had when its turn was taken over
	kind            string
	status          string // its last ACP status
	locations       []toolLocation
	content         []toolContent
	rawOutput       json.RawMessage
	activity        *activityStream // shared by every copy of the call
	// asked are the permission requests made under the call's id, by whatAsks,
	// this one too: under "" while no request has claimed it.
	asked map[string]*toolCall
	taken *agentlink.TakenCall // the row it had when its turn was taken over, until a request claims it
	open  int                  // how many of its permission requests still wait for their answer
}

// activityStream is what was streamed of a call's activity, and what waits.
// s.proj.rows guards it.
type activityStream struct {
	sentAt   time.Time
	sentSize int         // the call's contentSize when it was last streamed
	unsent   int         // updates since
	timer    *time.Timer // streams what waits once the window ends; nil when nothing does
}

// contentSize is how much a call has said, to tell when enough more is new.
func (tc toolCall) contentSize() int {
	n := len(tc.rawOutput)
	for _, c := range tc.content {
		n += len(c.Content.Text) + len(c.Path) + len(deref(c.OldText)) + len(c.NewText)
	}
	return n
}

// label names a call the way its permission card would.
func (tc toolCall) label() string {
	for _, l := range []string{tc.title, tc.name} {
		if l != "" {
			return l
		}
	}
	return "Unknown Tool"
}

// toolKindNames names a call by its ACP kind; "other" says nothing.
var toolKindNames = map[string]string{
	"read": "Read", "edit": "Edit", "delete": "Delete", "move": "Move", "search": "Search",
	"execute": "Execute", "think": "Think", "fetch": "Fetch", "switch_mode": "Switch Mode",
}

// toolName names a call's row: the agent's name for the tool, else its kind,
// else its title when that is one word, as an MCP tool's is. A title is often
// the whole command, which the description keeps; it is no name.
func (tc toolCall) toolName() string {
	if tc.name == "" && (!tc.statesInput() || notOurs(tc)) {
		if kind, ok := toolKindNames[tc.kind]; ok {
			return kind
		}
		if strings.Contains(strings.ToLower(tc.title), "agentrq") {
			return "Unknown Tool" // the workspace takes a call by our tool's name for ours
		}
	}
	return toolNameOf(tc.name, tc.kind, tc.title)
}

// statesInput reports whether the agent said what the call was given. Without
// it nothing tells a title that names a tool from one that is a command, or the
// model's words. Our tools take an object, and a command is never empty.
func (tc toolCall) statesInput() bool {
	var in map[string]json.RawMessage
	return json.Unmarshal(tc.input, &in) == nil && (len(in) > 0 || tc.kind != "execute")
}

func toolNameOf(name, kind, title string) string {
	if name != "" {
		return name
	}
	if m := atCall.FindStringSubmatch(title); m != nil {
		return "mcp__" + m[1] + "__" + m[2]
	}
	if m := underscoredCall.FindStringSubmatch(title); m != nil {
		return "mcp__" + m[1] + "__" + m[2]
	}
	if n, ok := toolKindNames[kind]; ok {
		return n
	}
	if title != "" && !strings.ContainsFunc(title, unicode.IsSpace) {
		return title
	}
	if head, ok := titledCall(title); ok {
		return head
	}
	return "Unknown Tool"
}

// projector turns one session's updates into what the human reads: the
// turn's answer, its reasoning, the latest usage, and the calls in flight.
// Its own lock, because the update loop writes while a turn reads.
type projector struct {
	// rows is held while a call's row is decided and written, so a permission
	// request and a status update never both record the same call.
	rows       sync.Mutex
	mu         sync.Mutex
	replyCap   int
	thoughtCap int
	reply      capped
	// called is set by a tool call, so the answer's next text starts a new
	// paragraph instead of running on from the message before the call.
	called    bool
	thought   capped
	usage     *usageUpdate
	toolReply *string // the text the agent last sent through the reply tool, this turn
	callCap   int
	calls     map[string]*list.Element // of *toolCall, by id
	callOrder *list.List               // oldest first, so the oldest is dropped past the cap
}

func newProjector(replyCap, thoughtCap, callCap int) *projector {
	return &projector{replyCap: replyCap, thoughtCap: thoughtCap, callCap: callCap,
		calls: map[string]*list.Element{}, callOrder: list.New()}
}

// capped is a buffer that keeps at most a cap of bytes, then the marker once.
type capped struct {
	b   strings.Builder
	cut bool
}

func (c *capped) add(text string, limit int) {
	if c.cut {
		return
	}
	if room := limit - c.b.Len(); len(text) > room {
		for room > 0 && !utf8.RuneStart(text[room]) {
			room--
		}
		c.b.WriteString(text[:room])
		c.b.WriteString(truncatedMarker)
		c.cut = true
		return
	}
	c.b.WriteString(text)
}

func (c *capped) take() string {
	s := c.b.String()
	c.b.Reset()
	c.cut = false
	return s
}

func (p *projector) appendReply(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.called && p.reply.b.Len() > 0 && strings.TrimSpace(text) != "" {
		text = strings.TrimLeft(text, "\n")
		so := p.reply.b.String()
		text = strings.Repeat("\n", max(0, 2-(len(so)-len(strings.TrimRight(so, "\n"))))) + text
	}
	if strings.TrimSpace(text) != "" {
		p.called = false
	}
	p.reply.add(text, p.replyCap)
}

func (p *projector) appendThought(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.thought.add(text, p.thoughtCap)
}

// takeReply returns the turn's answer, whether it is exactly what the agent
// already sent through the reply tool, and whether it sent one at all; the
// next turn starts afresh.
func (p *projector) takeReply() (reply string, duplicate, toolReplied bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reply = p.reply.take()
	p.called = false
	toolReplied = p.toolReply != nil
	duplicate = toolReplied && *p.toolReply == reply
	p.toolReply = nil
	return reply, duplicate, toolReplied
}

// replySoFar is the turn's answer as it stands.
func (p *projector) replySoFar() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reply.b.String()
}

// thoughtSoFar is the start of the reasoning being written, at most limit
// bytes of it.
func (p *projector) thoughtSoFar(limit int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.thought.b.String()
	if len(s) > limit {
		for !utf8.RuneStart(s[limit]) {
			limit--
		}
		s = s[:limit]
	}
	return s
}

func (p *projector) takeThought() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.thought.take()
}

func (p *projector) setUsage(u usageUpdate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.usage = &u
}

// usageForTurnEnd is the latest usage the session ever reported: re-reported
// at every turn's end, so the footer moves past the human's message even when
// a turn sent none.
func (p *projector) usageForTurnEnd() (usageUpdate, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.usage == nil {
		return usageUpdate{}, false
	}
	return *p.usage, true
}

func (p *projector) recordToolReply(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.toolReply = &text
}

// rememberCall merges an update into what is known of a call and returns the
// merged call. A finished call is forgotten at once; past the cap the oldest
// unfinished one goes.
func (p *projector) rememberCall(u toolCallUpdate) toolCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.called = true
	el := p.calls[u.ToolCallID]
	tc := &toolCall{id: u.ToolCallID, activity: &activityStream{}}
	if el != nil {
		tc = el.Value.(*toolCall)
	}
	tc.merge(u)
	finished := isFinished(u.Status)
	switch {
	case finished && el != nil:
		// Another request still asked keeps the id, and its row: what it
		// reports once allowed is recorded there.
		if next := tc.otherOpen(); next != nil {
			maps.DeleteFunc(tc.asked, func(_ string, r *toolCall) bool { return r == tc })
			el.Value = next
		} else {
			p.callOrder.Remove(el)
			delete(p.calls, tc.id)
		}
	case !finished && el == nil:
		p.keep(tc)
	}
	return *tc
}

// merge takes what an update says of a call.
func (tc *toolCall) merge(u toolCallUpdate) {
	if u.Title != nil {
		tc.title = *u.Title
	}
	if u.Name != nil {
		tc.given = *u.Name
	}
	if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
		tc.input, tc.mcpCall = u.RawInput, u.mcpCall
	}
	tc.readCall()
	if u.Kind != nil {
		tc.kind = *u.Kind
	}
	if u.Status != nil {
		tc.status = *u.Status
	}
	if u.Locations != nil {
		tc.locations = u.Locations
	}
	if u.Content != nil {
		tc.content = u.Content
	}
	if len(u.RawOutput) > 0 && string(u.RawOutput) != "null" {
		tc.rawOutput = u.RawOutput
	}
}

// readCall names a call the agent gave no name by the server and tool its title
// and input state together. Read again at every update, or a request that asks
// for another call under the same id would keep the first one's name.
func (tc *toolCall) readCall() {
	tc.name, tc.rawInput = tc.given, tc.input
	if tc.given != "" {
		return
	}
	read := providerCall
	if tc.mcpCall {
		read = markedCall
	}
	if name, args, ok := read(tc.title, tc.input); ok {
		tc.name, tc.rawInput = name, args
	}
}

// keep remembers a call not yet known; past the cap the oldest one goes.
// p.mu is held.
func (p *projector) keep(tc *toolCall) {
	p.calls[tc.id] = p.callOrder.PushBack(tc)
	if p.callOrder.Len() > p.callCap {
		oldest := p.callOrder.Remove(p.callOrder.Front()).(*toolCall)
		delete(p.calls, oldest.id)
	}
}

// request is the call as a permission request asks about it, with what u says of
// it, and whether another request under its id has a row. The first is the call
// itself; one that asks something else is a call beside it, with a row, content
// and answer of its own. An answered row of a turn taken over is not for a
// request that own says it is not about.
func (p *projector) request(u toolCallUpdate, asks string, own func(agentlink.TakenCall) bool) (tc toolCall, beside bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.called = true
	if p.calls[u.ToolCallID] == nil {
		p.keep(&toolCall{id: u.ToolCallID, activity: &activityStream{}})
	}
	call := p.calls[u.ToolCallID].Value.(*toolCall)
	if call.asked == nil {
		call.asked = map[string]*toolCall{"": call}
	}
	r := call.asked[asks]
	if first := call.asked[""]; r == nil && first != nil && (first.taken == nil || !first.gated || own(*first.taken)) {
		r = first
		delete(call.asked, "")
	}
	if r == nil {
		r = &toolCall{id: call.id, title: call.title, given: call.given, input: call.input, mcpCall: call.mcpCall, kind: call.kind, asked: call.asked, activity: &activityStream{}}
	}
	call.asked[asks] = r
	r.gated, r.taken = true, nil
	r.open++
	r.merge(u)
	for _, o := range call.asked {
		beside = beside || o != r && o.row != 0
	}
	if len(call.asked) > p.callCap {
		call.forgetAsked()
	}
	return *r, beside
}

// forgetAsked forgets the oldest request under a call's id that waits no more,
// but for the one the call is of.
func (tc *toolCall) forgetAsked() {
	oldest := ""
	for asks, r := range tc.asked {
		if r != tc && r.open == 0 && (oldest == "" || r.row < tc.asked[oldest].row) {
			oldest = asks
		}
	}
	delete(tc.asked, oldest)
}

// answered marks that a request waits no more.
func (p *projector) answered(id, asks string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.requestOf(id, asks); r != nil {
		r.open--
	}
}

// otherOpen is the newest of the other requests under a call's id that still
// waits, nil for none.
func (tc *toolCall) otherOpen() (last *toolCall) {
	for _, r := range tc.asked {
		if r != tc && r.open > 0 && (last == nil || r.row > last.row) {
			last = r
		}
	}
	return last
}

// allowedOwn remembers the tool of ours a call was allowed as, "" for a request
// about anything else: what the agent reports of it next may not say.
func (p *projector) allowedOwn(id, tool string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch el := p.calls[id]; {
	case el != nil:
		el.Value.(*toolCall).own = tool
	case tool != "":
		p.keep(&toolCall{id: id, own: tool, activity: &activityStream{}})
	}
}

// setRequestRow remembers the row recorded for a request.
func (p *projector) setRequestRow(id, asks string, row int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.requestOf(id, asks); r != nil {
		r.row = row
	}
}

// requestOf is a call's request, nil once the call is forgotten. p.mu is held.
func (p *projector) requestOf(id, asks string) *toolCall {
	if el := p.calls[id]; el != nil {
		return el.Value.(*toolCall).asked[asks]
	}
	return nil
}

// allow marks a request that lets its call run: what the agent reports of the
// call from now on is about that one.
func (p *projector) allow(id, asks string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.requestOf(id, asks); r != nil {
		r.allowed = true
		if r.row != 0 {
			p.calls[id].Value = r
		}
	}
}

// refuse takes back what allow marked: the call is another allowed request's,
// if there is one.
func (p *projector) refuse(id, asks string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.requestOf(id, asks); r != nil {
		r.allowed = false
		if o := r.lastAllowed(); o != nil {
			p.calls[id].Value = o
		}
	}
}

// lastAllowed is the newest of a call's requests that may run it, nil for none.
func (tc *toolCall) lastAllowed() (last *toolCall) {
	for _, r := range tc.asked {
		if r.allowed && r.row != 0 && (last == nil || r.row > last.row) {
			last = r
		}
	}
	return last
}

// setRow remembers the row recorded for a call still in flight.
func (p *projector) setRow(id string, row int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el := p.calls[id]; el != nil {
		el.Value.(*toolCall).row = row
	}
}

// adopt remembers a call of a turn taken over with the row it has, and those of
// its other requests, by what each asks. A request owns the row unless its
// status is one the agent's own reports give; only an allowed call can have
// failed after one, and is then as good as reported. A cancelled one nobody was
// asked about was closed while its agent was away, and is the agent's again.
func (p *projector) adopt(id string, c agentlink.TakenCall, asked bool, others map[string]agentlink.TakenCall) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.calls[id] == nil {
		p.keep(&toolCall{id: id, activity: &activityStream{}})
	}
	tc := p.calls[id].Value.(*toolCall)
	tc.asked = map[string]*toolCall{"": tc}
	tc.take(c)
	switch {
	case c.Status == "running", c.Status == "completed", c.Status == "failed", c.Status == "cancelled" && !asked:
		tc.gated, tc.allowed = false, false
	}
	for asks, o := range others {
		r := &toolCall{id: id, title: tc.title, name: tc.name, given: tc.given, input: tc.input, mcpCall: tc.mcpCall, kind: tc.kind, asked: tc.asked, activity: &activityStream{}}
		r.take(o)
		tc.asked[asks] = r
	}
	if last := tc.lastAllowed(); last != nil {
		p.calls[id].Value = last
	}
}

// take gives a request the row it had when its turn was taken over.
func (tc *toolCall) take(c agentlink.TakenCall) {
	tc.row, tc.shown, tc.taken = c.Row, c.Status, &c
	tc.gated, tc.allowed = true, c.Status == "allowed" || c.Status == "auto_allowed"
}

// nowShown remembers the status a call's row was given.
func (p *projector) nowShown(id, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el := p.calls[id]; el != nil {
		el.Value.(*toolCall).shown = status
	}
}

// running are the calls still in flight, oldest first, each with the requests
// beside it that were made here.
func (p *projector) running() []toolCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]toolCall, 0, p.callOrder.Len())
	for el := p.callOrder.Front(); el != nil; el = el.Next() {
		tc := el.Value.(*toolCall)
		out = append(out, *tc)
		for _, r := range tc.asked {
			if r != tc && r.taken == nil {
				out = append(out, *r)
			}
		}
	}
	return out
}

// toolCall is what is known of an unfinished call, zero when nothing is.
func (p *projector) toolCall(id string) toolCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el := p.calls[id]; el != nil {
		return *el.Value.(*toolCall)
	}
	return toolCall{}
}

// streaming is the unfinished call, or the request of it, that a streams.
func (p *projector) streaming(id string, a *activityStream) toolCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el := p.calls[id]; el != nil {
		tc := el.Value.(*toolCall)
		if tc.activity == a {
			return *tc
		}
		for _, r := range tc.asked {
			if r.activity == a {
				return *r
			}
		}
	}
	return toolCall{}
}

// runTurn is one delivery: find the task's session, mark the task started,
// prompt, and post what the turn produced.
//
// However the delivery ends, the footer says so, after everything else it
// posted (#1347, #1350): a turn that comes up once the connection is ending
// too, which is skipped without a note. A footer never starts a task, so a
// notstarted one stays for the poller to push to the next agent.
func (e *engineV1) runTurn(d delivery) {
	defer e.q.finish(d.taskID)
	// Every path, a restart's and a taken turn's too. A turn sent from here
	// recovers below, first.
	defer recovery.Log("acp: running a turn", e.c.fail)
	if d.restart {
		e.restartSession(d.taskID) // no footer: it is not a turn the person sent
		return
	}
	if d.taken != nil {
		e.runTaken(d)
		return
	}
	var s *session
	started := d.cut == nil && d.asks == nil // a carry-on not started has no footer: another link may be running it
	ended := false                           // the turn was prompted, and awaitTurn saw to its end
	if d.asks != nil {
		defer func() {
			if e.isEnding() {
				return // to be carried on, teardown tells of it
			}
			e.mu.Lock()
			delete(e.asking, d.taskID)
			e.mu.Unlock()
			if !ended {
				e.ws.EndAgentTurn(e.ctx, *d.asks) // not asked: left marked, it would be carried on
			}
		}()
	}
	defer func() {
		if started && !ended {
			e.markTurnEnd(d.taskID, s)
		}
	}()
	// Before the mark: a turn a panic cut is not one that ended.
	defer recovery.Log("acp: running a turn", func() {
		ended = true
		// The connection's end tells of a busy turn. Nothing else tells of
		// one it does not see so, and the task would take no message.
		if started && !e.cutByTeardown(d.taskID) {
			e.note(d.taskID, noteConnectionLost)
			e.postTurnEnd(d.taskID, s)
		}
		e.c.fail()
	})
	e.awaitOpenAccount(e.ctx)
	if e.isEnding() {
		return
	}
	// However it ends, but by the connection going, the person sees how. Not
	// when it never starts: a Stop drops what waits, and a hand-off keeps it for
	// the next agent.
	skipped := false
	defer func() {
		if len(d.messages) > 0 && !skipped && !e.isEnding() {
			e.ws.AgentHasMessages(e.ctx, d.taskID, d.messages)
		}
	}()
	if skipped = e.q.cancelledSince(d.taskID, d.seq); skipped {
		return // stopped before it started
	}
	if d.asks != nil {
		e.letPersonGoFirst(d)
		if started = !e.isEnding() && e.stillAsks(d); !started {
			return
		}
	}
	if d.command != "" && e.isCommand(d.taskID, d.command) {
		d.content = d.command
	}
	if isLogout(d.content) && supported(e.caps.Auth.Logout) {
		e.logout(d.taskID)
		return
	}
	if d.cut != nil {
		if started = e.startCarryOn(*d.cut); !started {
			return
		}
		defer e.endCarryOn()
	}
	s, fresh, err := e.sessionFor(e.ctx, d.taskID)
	e.sawEnd(err)
	if err != nil {
		if e.isEnding() {
			return // the person has the note from when the turn was cut
		}
		if skipped = e.q.cancelledSince(d.taskID, d.seq); skipped {
			return // stopped while its session opened: it has nothing to have
		}
		if errors.Is(err, errAuthUnavailable) {
			err = e.loginRequired()
		}
		e.note(d.taskID, noteAnsweredWithError(errorText(err)))
		return
	}
	if skipped = e.q.cancelledSince(d.taskID, d.seq); skipped {
		e.setIdle(s)
		return
	}
	if d.asks != nil && !e.stillAsks(d) {
		started = false
		e.setIdle(s)
		return
	}
	if named, ok := modeCommandOf(d.content); ok && e.modeCommand(d.taskID, s, named) {
		e.setIdle(s)
		return
	}
	err = e.ws.MarkTaskOngoing(e.ctx, e.linkID, d.taskID)
	if skipped = errors.Is(err, dataerr.ErrTaskPaused); skipped {
		e.setIdle(s)
		return // offered before it was paused: it waits to be started again
	}
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", d.taskID).Msg("acp v1: could not mark the task ongoing; prompting anyway")
	}
	e.ws.TurnStarted(e.linkID, s.toolsID, d.taskID)
	switch {
	case d.asks != nil:
		e.mu.Lock()
		s.turn = d.asks
		e.mu.Unlock()
	case d.cut == nil:
		e.markTurn(s, agentlink.CutTurn{TaskID: d.taskID, StartedAt: d.at})
		// A marked turn is carried on, its messages with it, should it be cut.
		switch {
		case len(d.messages) == 0:
		case e.turnOf(s) != nil:
			e.ws.AgentHasMessages(e.ctx, d.taskID, d.messages)
			d.messages = nil
		default:
			e.ws.AgentReadsMessages(d.taskID, d.messages)
		}
	default:
		d.content = e.carryOnContent(d.taskID, fresh)
		e.mu.Lock()
		s.turn = e.carrying
		e.mu.Unlock()
	}
	// A command of the agent's goes bare, or it is none. A carry-on tells of
	// it too: its own words leave notes out, and its session can be new.
	if !e.isCommand(d.taskID, d.content) {
		if denial, note := e.ws.StoppedOnDeny(e.ctx, d.taskID); denial.Command != "" {
			_, who, unless := deniedBy(denial.By)
			d.content, d.told = fmt.Sprintf(deniedPrompt, who, denial.Command, unless)+"\n\n"+d.content, note
		}
	}
	// From now, not from when a queued message was written: the turn before
	// had approvals of its own since. A carried on turn counts from its start.
	e.mu.Lock()
	s.since, s.stopSent = time.Time{}, false // a Stop that came late was an earlier turn's
	if d.cut == nil {
		s.since = time.Now()
	}
	e.mu.Unlock()
	// Every turn's start is marked on the footer its end revises: one the
	// person did not start with a message is otherwise invisible to the
	// composer, which then posts into it instead of queuing.
	e.ws.HandleAgentTelemetry(e.ctx, e.linkID, agentlink.TelemetryReport{TaskID: b62(d.taskID), SessionID: s.id, Kind: "turn"})
	e.openDraft(s)
	req := promptRequest{SessionID: s.id, Prompt: promptOf(d)}
	if s.turn != nil && e.c.takesOver {
		req.Meta = &promptMeta{Turn: promptTurn{TaskID: b62(s.turn.TaskID), Turn: s.turn.Token()}}
	}
	ended = true
	e.awaitTurn(s, d, func(ctx context.Context, result any, sent func()) error {
		return e.peer.callAs(ctx, methodSessionPrompt, req, result, func(id json.RawMessage) {
			e.mu.Lock()
			s.promptID = id
			e.mu.Unlock()
		}, sent)
	})
}

// sawEnd takes the connection for ending when err says so, which a call can
// learn before the engine hears: its turn is cut off, to be carried on, and
// has no error of the agent's.
func (e *engineV1) sawEnd(err error) {
	if errors.Is(err, errPeerClosed) {
		e.ending(e.c.Err())
	}
}

// awaitOpenAccount holds a turn, in its slot, or an allow, while the account is
// closed, until ctx ends: a message queued before, or a cut turn's carry-on,
// starts once it is open.
func (e *engineV1) awaitOpenAccount(ctx context.Context) {
	for e.ws.AccountClosed() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(e.lim.closedLook):
		}
	}
}

// awaitTurn waits for the agent's answer to a turn's prompt, and posts what
// the turn produced, its footer last.
func (e *engineV1) awaitTurn(s *session, d delivery, answer func(ctx context.Context, result any, sent func()) error) {
	var resp promptResponse
	turnCtx, stopTurn := context.WithCancel(e.ctx)
	defer stopTurn()
	// Held until the prompt is out: not while the turn before is being
	// cancelled, and a cancel of this one follows its prompt.
	s.turnMu.Lock()
	sent := sync.OnceFunc(s.turnMu.Unlock)
	e.mu.Lock()
	s.stopTurn, s.seq, s.messages = stopTurn, d.seq, d.messages
	e.mu.Unlock()
	err := answer(turnCtx, &resp, sent)
	sent() // for one that failed before
	e.sawEnd(err)
	answered := err == nil // before a Stop's silence or error reads as an end
	e.mu.Lock()
	s.stopTurn = nil
	e.mu.Unlock()
	if err != nil && turnCtx.Err() != nil && e.ctx.Err() == nil {
		// Cancelled, and the agent never answered within cancelSettleWait:
		// the turn ends as cancelled rather than holding its slot for ever.
		resp.StopReason, err = "cancelled", nil
		e.ws.TurnGivenUp(e.linkID, s.toolsID)
	}
	e.barrier() // every update that came before the answer is applied now
	if err != nil && e.q.cancelledSince(d.taskID, d.seq) {
		// The human's Stop, answered with an error: still their own Stop.
		resp.StopReason, err = "cancelled", nil
		e.mu.Lock()
		s.stopSent = true // Send now, too late for the turn, left it unsaid
		e.mu.Unlock()
	}
	streamed := e.endDraft(s)
	if e.startWriting(s) {
		defer e.writing.Done()
		ours, last := e.endTurn(s, d.taskID, resp.StopReason, err)
		if !ours {
			e.ws.LeaveTurn(e.linkID, d.taskID)
			return
		}
		// Only a prompt that was answered told the agent anything, and only
		// once the turn's end is this link's: one cut off before is carried on.
		// A turn taken over cannot say what its prompt held: it is told again.
		if answered && d.told != 0 {
			e.ws.ToldOfDeny(e.ctx, d.taskID, d.told)
		}
		e.postTurnEnd(d.taskID, s)
		// Last: a task that reads blocked with its footer still to come lets the
		// composer send a message, and the footer then a second one.
		if last != nil {
			last()
		}
	} else if e.leaves(d.taskID) {
		return // counted where it ends
	}
	// A turn cut off is still busy: teardown sees to it.
	if streamed {
		e.counted(e.deps.OnStreamed)
	}
	e.counted(e.deps.OnTurn)
}

// markTurn records a turn starting on a task's kept session, so a turn cut off by the connection, the server or the agent going is known to
// the next connection. Only a session the agent can take up again is kept.
func (e *engineV1) markTurn(s *session, t agentlink.CutTurn) {
	if e.keepsSessions() && e.ws.MarkAgentTurn(e.ctx, t.TaskID, t.StartedAt) {
		e.mu.Lock()
		s.turn = &t
		e.mu.Unlock()
	}
}

// carryOn hands the agent back the ongoing tasks whose turn was cut off
// before it could end, and that no other link is running. Nothing is posted in
// the chat. The mark stays until the carrying on ends, so one cut off too, by a
// second server move say, is handed back again. One cut off too often waits
// first (carryOnWaits). It looks again until none is marked any more.
func (e *engineV1) carryOn() {
	e.carryOnOf(func(agentlink.CutTurn) bool { return true }, e.carryOn)
}

// carryOnLost is carryOn for the turns a lost connection had, as it had them:
// one that was taken over since runs on another server.
func (e *engineV1) carryOnLost(lost []agentlink.CutTurn) {
	e.mu.Lock()
	looked := e.looked
	e.mu.Unlock()
	if !looked {
		return // its own first look, after any turn it takes over, finds them
	}
	again := func() { e.carryOnLost(lost) }
	if !e.c.reaches() {
		// Asked for the task's session now, the agent could not answer in time,
		// and the task would lose it.
		e.lookAgain(e.lim.carryOnLook, again)
		return
	}
	e.carryOnOf(func(t agentlink.CutTurn) bool {
		return slices.ContainsFunc(lost, func(l agentlink.CutTurn) bool { return l.TaskID == t.TaskID && l.Held(t) })
	}, again)
}

func (e *engineV1) carryOnOf(ours func(agentlink.CutTurn) bool, again func()) {
	if !e.keepsSessions() {
		return
	}
	cut, err := e.ws.CutAgentTurns(e.ctx, e.linkID, e.agent.Name)
	cut = slices.DeleteFunc(cut, func(t agentlink.CutTurn) bool { return !ours(t) })
	if err == nil && len(cut) == 0 {
		return
	}
	next := e.lim.carryOnLook
	if err != nil {
		next = min(next, e.lim.carryOnUnread)
	}
	for _, t := range cut {
		if e.q.owns(t.TaskID) {
			continue // a message's turn is running or queued: it goes on in that
		}
		if wait := e.carryOnWait(t); wait > 0 {
			next = min(next, wait)
			continue
		}
		e.q.carryOn(t)
	}
	e.lookAgain(next, again)
}

func (e *engineV1) lookAgain(wait time.Duration, look func()) {
	go func() {
		defer recovery.Log("acp: carrying a turn on", e.c.fail)
		select {
		case <-e.ctx.Done():
		case <-time.After(wait):
			look()
		}
	}()
}

// carryOnWait is how long a cut turn still waits to be carried on, 0 or less
// for not at all. It counts from the last carry-on's start, so one that ran
// for longer than the wait is no loop, and waits for nothing.
func (e *engineV1) carryOnWait(t agentlink.CutTurn) time.Duration {
	if t.CarryOns < quickCarryOns {
		return 0
	}
	wait := e.lim.carryOns[min(t.CarryOns-quickCarryOns, len(e.lim.carryOns)-1)]
	return wait - time.Since(t.CarriedOnAt)
}

// carryOnContent is the prompt that carries a task on, in its own session or a
// fresh one. The task goes in it as it is when the turn starts, so the agent
// has no call to make and nothing to have missed.
func (e *engineV1) carryOnContent(taskID int64, fresh bool) string {
	prompt, id := carryOnPrompt, b62(taskID)
	if fresh {
		prompt = carryOnAfreshPrompt
	}
	task, err := e.ws.CarryOnTask(e.ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("acp v1: could not read the task to carry on; the agent is told to")
		return fmt.Sprintf(prompt, id, fmt.Sprintf(readTaskFirst, id))
	}
	return fmt.Sprintf(prompt, id, fmt.Sprintf(taskBelow, id)) + "\n\n" + task
}

// startCarryOn counts a carry-on as it starts, before the agent is asked
// anything, so one that takes the agent or the server down is counted too. It
// reports false for one not to be run.
func (e *engineV1) startCarryOn(t agentlink.CutTurn) bool {
	now := time.Now().UTC().Truncate(time.Microsecond) // as every database keeps it
	if !e.ws.StartCarryOn(e.ctx, t, now) {
		return false
	}
	e.ws.CloseCutTurn(e.ctx, t, false) // nobody took it over, so nobody waits on its cards
	e.mu.Lock()
	e.carrying = &agentlink.CutTurn{TaskID: t.TaskID, StartedAt: t.StartedAt, CarryOns: t.CarryOns + 1, CarriedOnAt: now}
	e.mu.Unlock()
	return true
}

// endCarryOn is a carry-on that ended, not one cut off, which teardown reads.
func (e *engineV1) endCarryOn() {
	e.mu.Lock()
	if e.cause == nil {
		e.carrying = nil
	}
	e.mu.Unlock()
}

// slowCarryOn is the task of the carry-on the connection's end cut off and how
// long it now waits, 0 for a task that does not. An agent whose process exited
// has used up its quick ones: the task may be what took it down.
func (e *engineV1) slowCarryOn(exited bool) (int64, time.Duration) {
	e.mu.Lock()
	carrying := e.carrying
	e.mu.Unlock()
	if carrying == nil {
		return 0, 0
	}
	t := *carrying
	if exited && t.CarryOns < quickCarryOns {
		t.CarryOns = quickCarryOns
		e.ws.RaiseCarryOns(e.ctx, t.TaskID, quickCarryOns)
	}
	wait := e.carryOnWait(t)
	if wait <= 0 {
		return 0, 0
	}
	return t.TaskID, wait
}

// promptOf is a delivery as prompt content: its text, then each file it
// carries as a resource_link to its public URL. A link is baseline ACP, so no
// capability gates it, and the agent fetches only what it needs.
func promptOf(d delivery) []contentBlock {
	prompt := []contentBlock{{Type: "text", Text: d.content}}
	for _, a := range d.attachments {
		prompt = append(prompt, contentBlock{Type: "resource_link", URI: a.URL, Name: a.Name, MimeType: a.MimeType})
	}
	return prompt
}

func (e *engineV1) isEnding() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cause != nil
}

// settleAfterCancel gives a cancelled turn cancelSettleWait for the agent to
// answer its prompt, then stops waiting for it.
func (e *engineV1) settleAfterCancel(s *session) {
	e.mu.Lock()
	stop := s.stopTurn
	e.mu.Unlock()
	if stop != nil {
		time.AfterFunc(e.lim.cancelSettle, func() {
			defer recovery.Log("acp: stopping a cancelled turn", e.c.fail)
			stop()
		})
	}
}

func (e *engineV1) setIdle(s *session) {
	e.mu.Lock()
	s.busy, s.restarting, s.stopSent = false, false, false
	e.mu.Unlock()
}

// endTurn posts what the turn produced, in the order the human reads it:
// reasoning, the answer, then why the turn ended early. It reports false, and
// posts nothing, for a turn another connection took over or carried on. last is
// what is left to do once the footer is posted, nil for nothing.
func (e *engineV1) endTurn(s *session, taskID int64, stopReason string, err error) (ours bool, last func()) {
	e.mu.Lock()
	turn, taken, since, stopSent, seq := s.turn, s.taken, s.since, s.stopSent, s.seq
	s.busy, s.turn, s.taken, s.posting, s.promptID, s.stopSent = false, nil, false, false, nil, false
	e.mu.Unlock()
	if since.IsZero() && turn != nil {
		since = turn.Since() // carried on or taken over
	}
	ours, marked := true, false
	if turn != nil {
		ours, marked = e.ws.EndAgentTurn(e.ctx, *turn)
	}
	switch {
	case !ours:
		s.proj.takeReply()
		s.proj.takeThought()
		return false, nil
	case turn != nil && taken:
		e.ws.CloseCutTurn(e.ctx, *turn, false) // cards of requests the agent withdrew as the turn moved
	case turn == nil && e.keepsSessions():
		e.ws.MarkAgentTurn(e.ctx, taskID, time.Time{}) // one that could not be marked leaves no older mark
	}
	e.flushThought(s)
	reply, duplicate, toolReplied := s.proj.takeReply()
	if reply != "" && !duplicate {
		if _, perr := e.ws.PostAgentReply(e.ctx, e.linkID, taskID, reply); perr != nil {
			zlog.Error().Err(perr).Int64("task_id", taskID).Msg("acp v1: could not post the agent's reply")
		}
	}
	switch {
	case err != nil:
		last = e.brokeOff(s, taskID, err, reply != "" || toolReplied, since)
	case stopReason == "cancelled" && !stopSent:
		// The agent ended it itself: over the person's no, nobody works on the
		// task until they say what to do instead.
		if denial := e.ws.DeniedCommand(e.ctx, taskID, since); denial.Command != "" {
			last = e.waitAfterDeny(taskID, denial, since)
		}
	case stopNote(stopReason) != "":
		e.note(taskID, stopNote(stopReason))
	case stopReason == "end_turn" && taken && marked && !turn.Asked:
		last = func() { e.askAfterOutage(taskID, seq) }
	}
	return true, last
}

// brokeOff tells of a turn that ended with an error, and returns what blocks
// its task, nil for one that is not to be. What the agent said before is no
// sign that it was done: an opening line and a closing answer look the same in
// the protocol. Its task's status is.
func (e *engineV1) brokeOff(s *session, taskID int64, err error, replied bool, since time.Time) func() {
	ongoing := e.ws.TaskOngoing(e.ctx, taskID)
	if replied && !ongoing {
		// The work is answered; the error after it is a detail for the
		// trajectory, not a warning in the thread.
		detail := errorText(err)
		e.sendNotice(s, notice{Severity: "warning", Title: "The agent hit an error after replying", Description: &detail})
		return nil
	}
	note := noteAnsweredWithError(errorText(err))
	// A message already waiting for the agent is its next turn: the task goes
	// on with it, and starting that turn would not take a block back.
	waits, here := e.queuedBehind(taskID)
	if waits || !ongoing {
		e.note(taskID, note)
		return nil
	}
	e.note(taskID, note+noteReplyToRestart)
	return func() {
		// Nobody knows what was done already, so the agent is not started
		// again by itself, by a status check neither. An error such as a lost
		// login is the person's to fix, too: their next message resumes it.
		e.q.dropChecks(taskID)
		if _, err := e.ws.BlockAfterDeny(e.ctx, e.linkID, taskID, since, here); err != nil {
			zlog.Error().Err(err).Int64("task_id", taskID).Msg("acp v1: could not mark the task blocked after the agent's error")
		}
	}
}

// askAfterOutage asks the agent, once, about a task its turn seq left
// unfinished. The turn was taken over, so it ran while AgentRQ was away: what
// the agent sent its tools then, that the task is completed say, was refused,
// and nobody would look at the task again before the hourly status check.
func (e *engineV1) askAfterOutage(taskID int64, seq uint64) {
	turn, question, ok := e.ws.AskAfterOutage(e.ctx, taskID)
	if !ok {
		return
	}
	if len(e.q.behind(taskID)) > 0 {
		e.ws.EndAgentTurn(e.ctx, turn) // the agent goes on with that
		return
	}
	e.mu.Lock()
	if e.asking == nil {
		e.asking = map[int64]agentlink.CutTurn{}
	}
	e.asking[taskID] = turn
	e.mu.Unlock()
	asked := e.q.queue(delivery{taskID: taskID, content: question, at: turn.StartedAt, check: true, asks: &turn})
	if e.q.cancelledSince(taskID, seq) {
		e.q.cancelTurn(taskID, asked) // a Stop pressed since the turn ended is of this one too
	}
}

// letPersonGoFirst holds the question d a moment, in its slot: the footer just
// posted has the composer send what the person queued during the turn, and
// that goes to the agent instead.
func (e *engineV1) letPersonGoFirst(d delivery) {
	const looks = 20
	for range looks {
		if len(e.q.behind(d.taskID)) > 0 || e.q.cancelledSince(d.taskID, d.seq) {
			return
		}
		select {
		case <-e.ctx.Done():
			return
		case <-time.After(e.lim.askAfter / looks):
		}
	}
}

// stillAsks reports whether the question d is still to be put: the task may
// have moved on since it was queued. Its mark is gone after a Stop handled by
// another server, or a message's turn that came first.
func (e *engineV1) stillAsks(d delivery) bool {
	if e.q.cancelledSince(d.taskID, d.seq) || len(e.q.behind(d.taskID)) > 0 || !e.ws.LeftUnfinished(e.ctx, d.taskID) {
		return false
	}
	h := e.ws.HolderOfTurn(e.ctx, *d.asks)
	return h == agentlink.TurnMine || h == agentlink.TurnUnread
}

// waitAfterDeny posts the note of a turn the agent ended over a no, and
// returns what blocks the task, nil for one that is not to be.
func (e *engineV1) waitAfterDeny(taskID int64, denial agentlink.Denial, since time.Time) func() {
	// A message already waiting for the agent is its next turn: nothing waits
	// for the person.
	waits, here := e.queuedBehind(taskID)
	note := noteDenied
	if waits {
		note = noteDeniedQueued
	}
	who, _, _ := deniedBy(denial.By)
	if err := e.ws.PostDeniedNote(e.ctx, e.linkID, taskID, fmt.Sprintf(note, who), denial); err != nil {
		zlog.Error().Err(err).Int64("task_id", taskID).Msg("acp v1: could not post a turn note")
	}
	if waits {
		return nil
	}
	return func() {
		// A status check would put the denial to an agent that waits.
		e.q.dropChecks(taskID)
		if _, err := e.ws.BlockAfterDeny(e.ctx, e.linkID, taskID, since, here); err != nil {
			zlog.Error().Err(err).Int64("task_id", taskID).Msg("acp v1: could not mark the task blocked after the agent stopped on a no")
		}
	}
}

// queuedBehind reports whether a message queued behind the task's turn is work for
// the agent, and lists the messages of those the engine answers itself.
func (e *engineV1) queuedBehind(taskID int64) (waits bool, here []int64) {
	for _, d := range e.q.behind(taskID) {
		switch {
		case d.check: // the server's own question, which nobody waits for
		case e.answeredHere(d):
			here = append(here, d.messages...)
		default:
			waits = true
		}
	}
	return waits, here
}

// answeredHere reports whether runTurn answers d without prompting the agent.
func (e *engineV1) answeredHere(d delivery) bool {
	content := d.content
	if d.command != "" && e.isCommand(d.taskID, d.command) {
		content = d.command
	}
	if isLogout(content) && supported(e.caps.Auth.Logout) {
		return true
	}
	if _, ok := modeCommandOf(content); !ok {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions.byTask[d.taskID]
	return s != nil && s.modes != nil && len(pickableModes(s.modes)) > 1
}

// cutByTeardown reports whether the connection's end posts the task's note
// and turn end.
func (e *engineV1) cutByTeardown(taskID int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions.byTask[taskID]
	return s != nil && s.busy && !s.restarting && !s.posting
}

// markTurnEnd revises the task's usage footer, whose reportedAt is what tells
// the composer a turn is over: with the session's latest usage, or with none
// when the agent never reported any, which the composer draws no ring for.
// Every delivery ends with it, whatever else it posted (#1347, #1350).
func (e *engineV1) markTurnEnd(taskID int64, s *session) {
	e.mu.Lock()
	// Teardown marks the turns it cut off: a session still busy once the
	// connection is ending. Every other delivery is marked here, ending or not.
	cut := e.cause != nil && s != nil && s.busy
	e.mu.Unlock()
	if !cut {
		e.postTurnEnd(taskID, s)
	}
}

func (e *engineV1) postTurnEnd(taskID int64, s *session) {
	if s == nil {
		e.mu.Lock()
		s = e.sessions.byTask[taskID]
		e.mu.Unlock()
	}
	r := agentlink.TelemetryReport{TaskID: b62(taskID), Kind: "usage", Data: map[string]any{}}
	if s != nil {
		r.SessionID = s.id
		if u, ok := s.proj.usageForTurnEnd(); ok {
			r.Text, r.Data = formatUsage(u), usageData(u)
		}
	}
	e.ws.HandleAgentTelemetry(e.ctx, e.linkID, r)
}

// taskOf is the session's task, 0 while it is idle.
func (e *engineV1) taskOf(s *session) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return s.taskID
}

// flushThought posts the reasoning so far as one block, when the session has
// a task to post it to; the gateway drops an idle session's reasoning too.
func (e *engineV1) flushThought(s *session) {
	thought := s.proj.takeThought()
	taskID := e.taskOf(s)
	if strings.TrimSpace(thought) == "" || taskID == 0 || e.alreadySaid(s, "thought", thought) {
		return
	}
	e.ws.HandleAgentTelemetry(e.ctx, e.linkID, agentlink.TelemetryReport{
		TaskID: b62(taskID), SessionID: s.id, Kind: "thought", Text: thought, Data: map[string]any{}})
}

// sendPlan closes the reasoning block and posts a plan, for a session with a
// task.
func (e *engineV1) sendPlan(s *session, text string, data map[string]any) {
	e.flushThought(s)
	if taskID := e.taskOf(s); taskID != 0 {
		r := agentlink.TelemetryReport{TaskID: b62(taskID), SessionID: s.id, Kind: "plan", Text: text, Data: data}
		if p := e.pastOf(s); p != nil {
			p.plan = &r // the task shows a later one already, maybe: only the last goes out
			return
		}
		e.ws.HandleAgentTelemetry(e.ctx, e.linkID, r)
	}
}

// applyUpdate is one session/update, as spec §5.8's v1 column says.
func (e *engineV1) applyUpdate(n sessionNotification) {
	s := e.sessionByID(n.SessionID)
	if s == nil {
		e.holdEarly(n)
		return
	}
	kind := kindOf(n.Update)
	if e.replayed(s, kind) {
		return
	}
	switch kind {
	case "agent_message_chunk":
		var c contentChunk
		if lenient(n.Update, &c) && c.Content.Type == "text" {
			e.flushThought(s) // the agent has stopped thinking and started answering
			s.proj.appendReply(c.Content.Text)
			e.scheduleDraft(s)
		}
	case "agent_thought_chunk":
		var c contentChunk
		if lenient(n.Update, &c) && c.Content.Type == "text" {
			s.proj.appendThought(c.Content.Text)
			e.draftThought(s)
		}
	case "tool_call":
		e.flushThought(s) // reasoning that explains a call belongs in front of it
		e.toolCallUpdate(s, n.Update)
	case "tool_call_update":
		e.toolCallUpdate(s, n.Update)
	case "plan":
		var p legacyPlan
		lenient(n.Update, &p)
		plan := planContent{Type: "items", Entries: p.Entries}
		e.sendPlan(s, formatPlan(plan), nil)
	case "plan_update":
		var p planUpdate
		lenient(n.Update, &p)
		e.sendPlan(s, formatPlan(p.Plan), nil)
	case "plan_removed":
		e.sendPlan(s, "Plan withdrawn.", map[string]any{"removed": true})
	case "available_commands_update":
		var u commandsUpdate
		lenient(n.Update, &u)
		e.setCommands(s, normalizeCommands(u.AvailableCommands))
	case "current_mode_update":
		var u currentModeUpdate
		if lenient(n.Update, &u) {
			e.reenforceMode(s, u.CurrentModeID)
		}
	case "config_option_update":
		var u configOptionUpdate
		lenient(n.Update, &u)
		e.setModelOptions(s, u.ConfigOptions)
		e.setEffortOptions(s, u.ConfigOptions)
	case "usage_update":
		var u usageUpdate
		if lenient(n.Update, &u) {
			s.proj.setUsage(u)
		}
	case "notice":
		var u notice
		if lenient(n.Update, &u) && strings.TrimSpace(u.Title) != "" {
			e.sendNotice(s, u)
		}
	}
}

// sendNotice files a notice under the session's task. An idle session's
// notice reaches nobody, which the spec allows: a notice is never relied on.
func (e *engineV1) sendNotice(s *session, u notice) {
	taskID := e.taskOf(s)
	if taskID == 0 {
		return
	}
	description := deref(u.Description)
	text := u.Title
	if description != "" {
		text += "\n\n" + description
	}
	if e.alreadySaid(s, "notice", text) {
		return
	}
	e.ws.HandleAgentTelemetry(e.ctx, e.linkID, agentlink.TelemetryReport{
		TaskID: b62(taskID), SessionID: s.id, Kind: "notice", Text: text,
		Data: map[string]any{"severity": u.Severity, "title": u.Title, "description": description}})
}

// toolCallUpdate remembers a call and keeps its tool_calls row, and records a
// completed reply the agent sent to the session's own task through the
// workspace's reply tool, so the same text is not posted a second time when
// the turn ends.
func (e *engineV1) toolCallUpdate(s *session, raw json.RawMessage) {
	var u toolCallUpdate
	if !lenient(raw, &u) || u.ToolCallID == "" {
		return
	}
	tc, tool, ours := e.keepCall(s, u)
	if !ours || u.Status == nil || *u.Status != "completed" {
		return
	}
	if taskID, text, ok := agentReply(tool, tc.rawInput); ok && taskID == b62(e.taskOf(s)) {
		s.proj.recordToolReply(text)
	}
}

// isFinished is whether an ACP status ends its call.
func isFinished(status *string) bool {
	return deref(status) == "completed" || deref(status) == "failed"
}

// rowStatus is what a call's row shows for its ACP status: "" until it runs.
// A pending call may yet be put to the human, whose request records it.
func rowStatus(status *string) string {
	switch deref(status) {
	case "in_progress":
		return "running"
	case "completed", "failed":
		return *status
	}
	return ""
}

// recordCall writes a call the agent runs without asking as its task's
// tool_calls row once it starts, and moves the row on as it finishes, and
// returns the call's row. A call a permission request asked about is left to
// that request's row, whose verdict says more than how it ended, unless it
// was allowed and then failed. Only a failed call's row keeps what it said.
// s.proj.rows is held.
func (e *engineV1) recordCall(s *session, tc toolCall, status string) int64 {
	taskID := e.taskOf(s)
	var output string
	if status == "failed" {
		output = outputOf(tc)
	}
	switch {
	case tc.gated:
		if tc.allowed && tc.row != 0 && status == "failed" && status != tc.shown {
			e.ws.SetToolCallStatus(e.ctx, tc.row, status, output)
		}
	case status == "" || taskID == 0:
	case tc.row == 0:
		row := e.ws.RecordToolCall(e.ctx, taskID, agentlink.ToolCall{
			ToolName: tc.toolName(), Description: tc.label(), InputPreview: inputPreview(tc.rawInput), Status: status, Output: output, ID: tc.id})
		s.proj.setRow(tc.id, row)
		return row
	case tc.shown == "cancelled":
		e.ws.SetToolCallStatus(e.ctx, tc.row, status, output)
		s.proj.nowShown(tc.id, status)
	case status != "running" && status != tc.shown:
		e.ws.SetToolCallStatus(e.ctx, tc.row, status, output)
	}
	return tc.row
}

// streamActivity streams what a recorded call shows to the pages open on its
// task: at most once a lim.activity, unless its content grew
// toolActivityGrowth bytes or toolActivityUpdates updates came since. Its end
// goes at once, and what waits goes when the window ends. s.proj.rows is held.
func (e *engineV1) streamActivity(s *session, tc toolCall, final bool) {
	a := tc.activity
	if tc.row == 0 || a == nil || e.pastOf(s) != nil {
		return // the pages have what a replay says
	}
	a.unsent++
	since := time.Since(a.sentAt)
	if !final && !a.sentAt.IsZero() && since < e.lim.activity &&
		tc.contentSize()-a.sentSize < toolActivityGrowth && a.unsent < toolActivityUpdates {
		if a.timer == nil {
			id := tc.id
			a.timer = time.AfterFunc(e.lim.activity-since, func() {
				defer recovery.Log("acp: streaming a tool call", e.c.fail)
				e.flushActivity(s, id, a)
			})
		}
		return
	}
	e.sendActivity(s, tc)
}

// keepCall records what an update says of a tool call, under s.proj.rows.
func (e *engineV1) keepCall(s *session, u toolCallUpdate) (toolCall, string, bool) {
	s.proj.rows.Lock()
	defer s.proj.rows.Unlock()
	e.adoptRow(s, u.ToolCallID)
	tc := s.proj.rememberCall(u)
	tool, ours := e.ownTool(tc)
	if !ours && tc.own != "" {
		tool, ours = tc.own, true
	}
	if !ours || tc.row != 0 { // one that has a row, from before it said so, is seen to its end
		tc.row = e.recordCall(s, tc, rowStatus(u.Status))
		e.streamActivity(s, tc, isFinished(u.Status))
	}
	return tc, tool, ours
}

// flushActivity streams the activity of a call still waiting when its window
// ends; a call that ended, or was streamed since, has nothing waiting.
func (e *engineV1) flushActivity(s *session, id string, a *activityStream) {
	s.proj.rows.Lock()
	defer s.proj.rows.Unlock()
	if tc := s.proj.streaming(id, a); tc.activity != nil && a.timer != nil && e.ctx.Err() == nil {
		e.sendActivity(s, tc)
	}
}

// sendActivity streams a call's activity now. s.proj.rows is held.
func (e *engineV1) sendActivity(s *session, tc toolCall) {
	a := tc.activity
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	a.sentAt, a.sentSize, a.unsent = time.Now(), tc.contentSize(), 0
	act := activityOf(tc)
	taskID := e.taskOf(s)
	if taskID == 0 {
		return
	}
	e.ws.StreamToolCall(e.ctx, taskID, tc.row, act)
}

// activityOf is what a call shows: its kind, whether it still runs, the
// files it touches, what it said, and the diff of the files it changed, each
// cut at its cap. A gated call's row keeps its verdict, so only this says it
// runs.
func activityOf(tc toolCall) agentlink.ToolActivity {
	status := "running"
	if isFinished(&tc.status) {
		status = tc.status
	}
	a := agentlink.ToolActivity{Kind: tc.kind, Status: status, Output: outputOf(tc)}
	for _, l := range tc.locations {
		if l.Path != "" && len(a.Locations) < maxToolLocations {
			a.Locations = append(a.Locations, agentlink.Location{Path: l.Path, Line: l.Line})
		}
	}
	var diff strings.Builder
	for _, c := range tc.content {
		if c.Type != "diff" || c.Path == "" {
			continue
		}
		d, added, removed := unidiff.Unified(c.Path, c.OldText, c.NewText)
		diff.WriteString(d)
		a.Added += added
		a.Removed += removed
	}
	a.Diff = clip(diff.String(), maxToolDiffBytes, true)
	return a
}

// outputTexts are the fields an agent's raw output object keeps its text in,
// most telling first: a command's object carries its line, its folder and its
// exit code too, which say nothing a person reads it for.
var outputTexts = []string{"combinedOutput", "output", "stdout", "stderr", "formattedOutput", "formatted_output", "result", "text"}

// rawOutputText is a call's raw output as text: a JSON string as it is, an
// object by its first text field, else the JSON itself.
func rawOutputText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		for _, key := range outputTexts {
			if json.Unmarshal(fields[key], &text) == nil && strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return string(raw)
}

// outputOf is what a call said: the text of its content, else its raw
// output, else that its output stayed in the agent's terminal; cut at
// maxToolOutputBytes.
func outputOf(tc toolCall) string {
	var texts []string
	terminal := false
	for _, c := range tc.content {
		switch {
		case c.Type == "content" && c.Content.Type == "text" && strings.TrimSpace(c.Content.Text) != "":
			texts = append(texts, c.Content.Text)
		case c.Type == "terminal":
			terminal = true
		}
	}
	var text string
	switch {
	case len(texts) > 0:
		text = strings.Join(texts, "\n")
	case len(tc.rawOutput) > 0:
		text = rawOutputText(tc.rawOutput)
	}
	if text == "" && terminal {
		return terminalOutput
	}
	return clip(text, maxToolOutputBytes, false)
}

// clip cuts text past limit bytes, at a whole line when lines is set, else at
// a whole character, and marks the cut.
func clip(text string, limit int, lines bool) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	if i := strings.LastIndexByte(text[:limit], '\n'); lines && i >= 0 {
		cut = i + 1
	}
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + strings.TrimPrefix(truncatedMarker, "\n")
}

// normalizeCommands is the gateway's: names trimmed, nameless commands
// dropped, a repeated name's last entry kept in the first one's place.
func normalizeCommands(in []availableCommand) []agentlink.Command {
	out := []agentlink.Command{}
	at := map[string]int{}
	for _, c := range in {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		cmd := agentlink.Command{Name: name, Description: strings.TrimSpace(c.Description)}
		if c.Input != nil {
			cmd.Hint = strings.TrimSpace(c.Input.Hint)
		}
		if i, seen := at[name]; seen {
			out[i] = cmd
			continue
		}
		at[name] = len(out)
		out = append(out, cmd)
	}
	return out
}

// setCommands keeps the agent's slash commands for attach to report, and
// reports them now when the link is up. An empty list withdraws the menu.
func (e *engineV1) setCommands(s *session, commands []agentlink.Command) {
	e.mu.Lock()
	p := agentlink.CommandsReport{TaskID: b62(s.taskID), SessionID: s.id, Commands: e.withOwnCommands(s, commands)}
	e.commands = &p
	attached := e.attached
	e.mu.Unlock()
	if attached {
		e.ws.HandleAgentCommands(e.ctx, e.linkID, p)
	}
}
