// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// pendingPermission is a tool call waiting for the human.
type pendingPermission struct {
	sessionID string
	ask       agentlink.PermissionRequest
	options   []permissionOption
	// settle answers once, and is false after that. answerID is "" for a
	// request that nobody answered.
	settle func(o permissionOutcome, answerID string) bool
}

// settled is what ended a request's wait.
type settled struct {
	outcome  permissionOutcome
	answerID string
}

// requestPermission puts a tool call through the workspace's permission
// pipeline — its auto-allow rules, the card, the tool_calls row — and answers
// the agent with the option the verdict picks. It runs on the peer's request
// goroutine and may wait for half an hour, so it never holds e.mu while it
// waits.
func (e *engineV1) requestPermission(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var req requestPermissionRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "the permission request could not be read"}
	}
	cancelled := requestPermissionResponse{Outcome: permissionOutcome{Outcome: "cancelled"}}
	// The tool_call update that names the call usually comes just before the
	// request: let it be applied first.
	e.barrier()
	s := e.sessionByID(req.SessionID)
	if s == nil {
		return cancelled, nil
	}
	known := s.proj.toolCall(req.ToolCall.ToolCallID)
	title, rawInput := describeToolCall(known, req.ToolCall)
	name := deref(req.ToolCall.Name)
	if called, args, ok := providerCall(rawInput); ok {
		rawInput = args
		if name == "" {
			name = called
		}
	}
	if name == "" {
		name = known.name
	}
	kind := deref(req.ToolCall.Kind)
	if kind == "" {
		kind = known.kind
	}
	if _, ours := e.ownTool(title, name); ours {
		return requestPermissionResponse{Outcome: allowOwnTool(req.Options)}, nil
	}
	if e.taskOf(s) == 0 {
		// An idle session has no task to show a card on, so no one could
		// answer it and the agent would wait for ever: it is declined.
		zlog.Info().Str("link", e.linkID).Str("session_id", req.SessionID).Str("tool", title).Msg("acp v1: declined a permission request made with no task")
		return requestPermissionResponse{Outcome: outcomeFor(req.Options, "deny")}, nil
	}
	key := req.SessionID + ":" + req.ToolCall.ToolCallID
	ask := agentlink.PermissionRequest{
		TaskID:   b62(e.taskOf(s)),
		ToolName: toolNameOf(name, kind, title), Description: title, InputPreview: inputPreview(rawInput),
		RuleName: title,
	}
	asks := whatAsks(ask, req.ToolCall)
	ask.RequestID = e.linkID + "." + asks + ":" + key
	row, shown, stopped := e.takeRow(ctx, s, req, asks, agentlink.ToolCall{
		ToolName: ask.ToolName, Description: title, InputPreview: ask.InputPreview, Status: "pending", ID: req.ToolCall.ToolCallID})
	if stopped {
		return cancelled, nil
	}
	defer s.proj.answered(req.ToolCall.ToolCallID, asks)
	ask.ToolCallRowID = row
	answer := make(chan settled, 1)
	var once sync.Once
	p := &pendingPermission{sessionID: req.SessionID, ask: ask, options: req.Options,
		settle: func(o permissionOutcome, answerID string) (first bool) {
			once.Do(func() { answer <- settled{o, answerID}; first = true })
			return first
		}}
	// wait has the verdict on requestID reach this request.
	wait := func(requestID string) {
		e.mu.Lock()
		earlier := e.permissions[requestID]
		e.permissions[requestID] = p
		e.mu.Unlock()
		if earlier != nil {
			// Asked again for the same call: the new question takes the card over.
			earlier.settle(cancelled.Outcome, "")
		}
	}
	open := false // its card is open already
	if turn := e.turnOf(s); turn != nil && isReplayed(ctx) {
		ask.Answered = shown == "allowed" || shown == "denied"
		id, behavior := e.ws.TakenRequest(ctx, e.linkID, *turn, key, ask, wait)
		if behavior != "" {
			o := outcomeFor(req.Options, behavior)
			status := "denied"
			if allows(req.Options, o) {
				status = "allowed"
				s.proj.allow(req.ToolCall.ToolCallID, asks)
			}
			// Nothing lets a closed account's agent run a command: it waits for
			// the account, and is told what stands then.
			if status == "allowed" && e.ws.AccountClosed() {
				ctx, done := e.waiting(ctx, e.taskOf(s))
				defer done()
				e.awaitOpenAccount(ctx)
				if errors.Is(context.Cause(ctx), agentlink.ErrTurnMoves) {
					return cancelled, nil // whoever takes the turn over goes on with the card
				}
				if ctx.Err() != nil {
					s.proj.refuse(req.ToolCall.ToolCallID, asks)
					e.ws.AgentLeftRequest(context.WithoutCancel(ctx), e.linkID, id)
					return cancelled, nil
				}
				// Another may have taken the turn over meanwhile, and it writes
				// what became of the call.
				switch e.holderOf(ctx, *turn) {
				case agentlink.TurnOver, agentlink.TurnOthers:
					return cancelled, nil
				case agentlink.TurnUnread: // nobody else ends it
					if !errors.Is(context.Cause(ctx), agentlink.ErrTurnMoves) {
						s.proj.refuse(req.ToolCall.ToolCallID, asks)
						e.ws.SetToolCallStatus(context.WithoutCancel(ctx), row, "cancelled", "")
						e.ws.AgentLeftRequest(context.WithoutCancel(ctx), e.linkID, id)
					}
					return cancelled, nil
				}
				if now, ok := e.ws.AnswerNow(ctx, e.linkID, id); ok && now != "allow" {
					o, status = outcomeFor(req.Options, now), "denied"
					s.proj.refuse(req.ToolCall.ToolCallID, asks)
				}
			}
			e.ws.SetToolCallStatus(ctx, row, status, "")
			return e.answered(s, id, req, asks, o), nil
		}
		if id != "" {
			ask.RequestID, open = id, true
		} else if e.stoppedReplay(ctx, s) { // stopped while its card was looked for
			e.ws.SetToolCallStatus(context.WithoutCancel(ctx), row, "cancelled", "")
			return cancelled, nil
		}
	}
	requestID := ask.RequestID
	ctx, done := e.waiting(ctx, e.taskOf(s))
	defer done()
	if !open {
		wait(requestID)
	}
	defer func() {
		e.mu.Lock()
		if e.permissions[requestID] == p {
			delete(e.permissions, requestID)
		}
		e.mu.Unlock()
	}()

	if !open {
		e.ws.HandlePermissionRequest(ctx, e.linkID, ask)
	}

	clock, stopClock := context.WithCancel(ctx)
	defer stopClock()
	timeout := e.openLongEnough(clock, e.permissionWait())
	give := func(a settled) any {
		if a.answerID == "" {
			return cancelled // no answer of anybody's, whose arrival would be another's
		}
		if allows(req.Options, a.outcome) {
			s.proj.allow(req.ToolCall.ToolCallID, asks)
		}
		return e.answered(s, a.answerID, req, asks, a.outcome)
	}
	// late is the verdict that came just as the wait ended; none comes after.
	late := func() (settled, bool) {
		e.mu.Lock()
		if e.permissions[requestID] == p {
			delete(e.permissions, requestID)
		}
		e.mu.Unlock()
		select {
		case a := <-answer:
			return a, a.answerID != ""
		default:
			return settled{}, false
		}
	}
	select {
	case a := <-answer:
		return give(a), nil
	case <-timeout:
		if a, ok := late(); ok {
			return give(a), nil
		}
		// The turn is cancelled as well as the call: "cancelled" is the answer
		// a client gives because it cancelled, and answering alone would leave
		// the agent free to carry on and ask again. Having cancelled, the spec
		// has every other request waiting on the session answered "cancelled".
		e.sendCancel(s)
		e.settleAfterCancel(s)
		for _, id := range e.settlePermissions(req.SessionID) {
			if id != requestID {
				e.ws.ClosePermissionRequest(context.WithoutCancel(ctx), id)
			}
		}
		e.ws.ClosePermissionRequest(context.WithoutCancel(ctx), requestID)
		return cancelled, nil
	case <-ctx.Done():
		if errors.Is(context.Cause(ctx), agentlink.ErrTurnMoves) {
			return cancelled, nil // whoever takes the turn over goes on with the card
		}
		if a, ok := late(); ok {
			return give(a), nil // withdrawn: the workspace is told that it was left
		}
		e.mu.Lock()
		now := e.permissions[requestID]
		e.mu.Unlock()
		if now != nil && now != p {
			return cancelled, nil // asked again since, and that one waits on
		}
		// The agent withdrew the request, or the connection ended for good.
		e.ws.ClosePermissionRequest(context.WithoutCancel(ctx), requestID)
		return cancelled, nil
	}
}

// whatAsks marks what a request asks about, with the files and the diff it
// shows. It is in the request's id, "<link>.<whatAsks>:<session>:<tool call>":
// an agent may ask for two calls under one tool call id, even at once, and an
// answer is for one of them. It is in the link's part, which a server of an
// earlier release skips (requestKey).
func whatAsks(p agentlink.PermissionRequest, u toolCallUpdate) string {
	shows, _ := json.Marshal([]any{u.Content, u.Locations}) // plain fields: it cannot fail
	sum := sha256.Sum256(fmt.Appendf(nil, "%q%q%q%q", p.ToolName, p.Description, p.InputPreview, shows))
	return hex.EncodeToString(sum[:8])
}

// answered is the answer to a request, which the workspace may take back until
// the agent's side has it. id is the answer's, or the request's.
func (e *engineV1) answered(s *session, id string, req requestPermissionRequest, asks string, o permissionOutcome) standing {
	return standing{
		shut:   func() bool { return allows(req.Options, o) && e.ws.AccountClosed() },
		result: requestPermissionResponse{Outcome: o},
		now: func(ctx context.Context) any {
			behavior, ok := e.ws.AnswerNow(ctx, e.linkID, id)
			if !ok && e.ws.AccountClosed() {
				behavior, ok = "deny", true
			}
			if ok && behavior != "allow" && allows(req.Options, o) {
				s.proj.refuse(req.ToolCall.ToolCallID, asks)
				return requestPermissionResponse{Outcome: outcomeFor(req.Options, behavior)}
			}
			return requestPermissionResponse{Outcome: o}
		},
		had:  func() { e.ws.AgentHasAnswer(context.WithoutCancel(e.ctx), e.linkID, id) },
		left: func() { e.ws.AgentLeftRequest(context.WithoutCancel(e.ctx), e.linkID, id) },
	}
}

// takeRow gives the request the row of its call, under s.proj.rows: the one
// already recorded for it, else one recorded now, as for a second request that
// asks something else under the id of the first. shown is the status the row
// had when its turn was taken over. It is stopped when the replay it came in
// says so.
func (e *engineV1) takeRow(ctx context.Context, s *session, req requestPermissionRequest, asks string, record agentlink.ToolCall) (row int64, shown string, stopped bool) {
	s.proj.rows.Lock()
	defer s.proj.rows.Unlock()
	callID := req.ToolCall.ToolCallID
	replayed := isReplayed(ctx)
	if replayed {
		// The replay it came in may have caught up since: updates do not wait for it.
		e.mu.Lock()
		past := s.past
		e.mu.Unlock()
		s.proj.adoptFrom(past, callID)
	}
	if e.stoppedReplay(ctx, s) {
		return 0, "", true
	}
	// What the request says of the call (its kind, files, a diff to approve)
	// goes with the card; its status is the request's to decide.
	says := req.ToolCall
	says.Status = nil
	tc, beside := s.proj.request(says, asks, func(c agentlink.TakenCall) bool { return replayed || c.Records(record) })
	if taskID := e.taskOf(s); tc.row == 0 && taskID != 0 {
		if beside {
			record.ID = agentlink.RequestCallID(callID, asks)
		}
		tc.row = e.ws.RecordToolCall(ctx, taskID, record)
		s.proj.setRequestRow(callID, asks, tc.row)
	}
	e.streamActivity(s, tc, false)
	return tc.row, tc.shown, false
}

// openLongEnough is closed once the account has been open for d on end, unless ctx
// ends first: nobody can answer while it is closed, so that time does not
// count. It is never closed for a d of 0.
func (e *engineV1) openLongEnough(ctx context.Context, d time.Duration) <-chan struct{} {
	if d <= 0 {
		return nil
	}
	over := make(chan struct{})
	recovery.Go("acp: timing a permission request", func() {
		t := time.NewTimer(d)
		defer t.Stop()
		for {
			// Told of a closure, however soon the account is open again.
			shut := e.ws.AccountClosing(ctx)
			select {
			case <-ctx.Done():
				return
			case <-shut:
			case <-t.C:
				if !e.ws.AccountClosed() {
					select {
					case <-shut: // closed and opened as the time ran out
					default:
						close(over)
						return
					}
				}
			}
			for e.ws.AccountClosed() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(e.lim.closedLook):
				}
			}
			t.Reset(d)
		}
	})
	return over
}

// permissionWait is how long a tool call waits for the human: the bridge's
// X-AgentRQ-Permission-Timeout when it sent one (0 is for ever), else the
// default.
func (e *engineV1) permissionWait() time.Duration {
	if d := e.c.Meta().PermissionTimeout; d >= 0 {
		return d
	}
	return e.lim.permission
}

// describeToolCall names a call the way the card shows it: the request's own
// title, else what an earlier tool_call update said, else its name, else
// "Unknown Tool" — some agents send the request with nothing but the id.
func describeToolCall(known toolCall, tc toolCallUpdate) (string, json.RawMessage) {
	raw := tc.RawInput
	if len(raw) == 0 || string(raw) == "null" || (string(raw) == "{}" && len(known.rawInput) > 0) {
		raw = known.rawInput
	}
	for _, title := range []string{deref(tc.Title), known.title, deref(tc.Name), known.name} {
		if title != "" {
			return title, raw
		}
	}
	return "Unknown Tool", raw
}

func inputPreview(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}"
	}
	return string(raw)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// allows reports whether an outcome picks an option that grants the call.
func allows(options []permissionOption, o permissionOutcome) bool {
	for _, opt := range options {
		if o.Outcome == "selected" && opt.OptionID == o.OptionID {
			return looksLikeAllow(opt)
		}
	}
	return false
}

// looksLikeAllow is an option that grants the call: by its kind, or by its
// name when the kind is not one ACP defines. A name never overrides a kind.
func looksLikeAllow(o permissionOption) bool {
	if strings.HasPrefix(o.Kind, "reject") {
		return false
	}
	name := strings.ToLower(o.Name)
	return strings.HasPrefix(o.Kind, "allow") || strings.Contains(name, "allow") || strings.Contains(name, "yes") || strings.Contains(name, "approve")
}

var denyWords = regexp.MustCompile(`(?i)deny|reject|\bno\b`)

// looksLikeReject is an option that refuses the call, the same way: an allow
// kind is never one, whatever its name says ("Allow now" is not a "no").
func looksLikeReject(o permissionOption) bool {
	if strings.HasPrefix(o.Kind, "allow") {
		return false
	}
	return strings.HasPrefix(o.Kind, "reject") || denyWords.MatchString(o.Name)
}

// allowOwnTool picks the option for one of the workspace's own tools, as the
// gateway does: the first option that allows, else the first.
func allowOwnTool(options []permissionOption) permissionOutcome {
	if len(options) == 0 {
		return permissionOutcome{Outcome: "cancelled"}
	}
	for _, o := range options {
		if looksLikeAllow(o) {
			return permissionOutcome{Outcome: "selected", OptionID: o.OptionID}
		}
	}
	return permissionOutcome{Outcome: "selected", OptionID: options[0].OptionID}
}

// verdict answers a permission request the link raised; false when that call
// is not waiting: the agent may ask about another under its id.
func (e *engineV1) verdict(asked agentlink.PermissionRequest, behavior string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.permissions[asked.RequestID]
	if p == nil || !p.ask.SameCall(asked) {
		return false
	}
	delete(e.permissions, asked.RequestID)
	return p.settle(outcomeFor(p.options, behavior), cmp.Or(asked.AnswerID, asked.RequestID))
}

var persistentOption = regexp.MustCompile(`(?i)always|remember|don'?t ask`)

// outcomeFor turns the human's verdict on one tool call into one of the
// options the agent offered, the gateway's way. A persistent option is never
// picked: the agent would remember it and stop asking, so later calls would
// never reach the human. An unmatched deny never falls back to an allow
// option; with nothing safe to pick, the request is cancelled.
func outcomeFor(options []permissionOption, behavior string) permissionOutcome {
	var once []permissionOption
	for _, o := range options {
		if !persistentOption.MatchString(o.Kind) && !persistentOption.MatchString(o.Name) {
			once = append(once, o)
		}
	}
	allow := behavior == "allow"
	for _, o := range once {
		if allow && looksLikeAllow(o) || !allow && looksLikeReject(o) {
			return permissionOutcome{Outcome: "selected", OptionID: o.OptionID}
		}
	}
	for _, o := range once {
		if allow || !looksLikeAllow(o) {
			return permissionOutcome{Outcome: "selected", OptionID: o.OptionID}
		}
	}
	return permissionOutcome{Outcome: "cancelled"}
}

// settlePermissions answers every waiting request of a session "cancelled",
// or of every session when acpSessionID is "", and returns their ids.
func (e *engineV1) settlePermissions(acpSessionID string) []string {
	e.mu.Lock()
	var ids []string
	var settle []*pendingPermission
	for id, p := range e.permissions {
		if acpSessionID == "" || p.sessionID == acpSessionID {
			ids = append(ids, id)
			settle = append(settle, p)
			delete(e.permissions, id)
		}
	}
	e.mu.Unlock()
	for _, p := range settle {
		p.settle(permissionOutcome{Outcome: "cancelled"}, "")
	}
	return ids
}
