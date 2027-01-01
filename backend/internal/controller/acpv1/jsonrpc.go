// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// rpcMessage is one JSON-RPC 2.0 message in either direction.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is a JSON-RPC error, ours or the agent's.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("acp error %d: %s", e.Code, e.Message) }

const (
	// errPeerClosed is what every waiting call gets when the connection ends.
	errPeerClosed err = "bridge disconnected"
	// errTooManyCalls refuses a call past maxPendingCalls.
	errTooManyCalls err = "too many requests waiting for the agent"
	// errCancelledByAgent marks a request the agent withdrew.
	errCancelledByAgent err = "the agent withdrew the request"
)

// rpcHandler is the engine, as the peer sees it.
type rpcHandler interface {
	// request answers one agent request on its own goroutine. ctx ends when
	// the agent withdraws the request or the connection closes for good.
	request(ctx context.Context, method string, params json.RawMessage) (any, *rpcError)
	// notification handles one agent notification on the reader goroutine,
	// in arrival order. It must not block.
	notification(method string, params json.RawMessage)
}

// peer is one JSON-RPC conversation: our calls waiting for answers, and the
// agent's calls we are answering. send must not block (the transport queues).
//
// A socket that drops does not close the peer: it lives as long as the logical
// connection, grace window included, so calls in flight are answered after a
// resume.
type peer struct {
	send func([]byte) error
	// sendAnswer is send for an answer that stands only for now, to a request
	// that came when resumes was since; nil sends it as any other.
	sendAnswer func(since int, frame []byte, now func(context.Context) []byte, had func()) error
	resumes    func() int // how often the bridge came back so far; set with sendAnswer
	h          rpcHandler
	ctx        context.Context
	cancel     context.CancelCauseFunc

	mu     sync.Mutex
	nextID int64
	calls  map[int64]chan rpcMessage
	served map[string]context.CancelCauseFunc // by the id's raw JSON
	closed error

	replaying bool // a turn taken over is being replayed
}

func newPeer(send func([]byte) error, h rpcHandler) *peer {
	ctx, cancel := context.WithCancelCause(context.Background())
	return &peer{send: send, h: h, ctx: ctx, cancel: cancel,
		calls: map[int64]chan rpcMessage{}, served: map[string]context.CancelCauseFunc{}}
}

// call sends a request and waits for its answer. Giving up through ctx tells
// the agent with $/cancel_request and returns ctx's error.
func (p *peer) call(ctx context.Context, method string, params, result any) error {
	return p.callAs(ctx, method, params, result, func(json.RawMessage) {}, func() {})
}

// callAs is call, telling as the request's id before it is sent.
func (p *peer) callAs(ctx context.Context, method string, params, result any, as func(id json.RawMessage), sent func()) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if p.closed != nil {
		err := p.closed
		p.mu.Unlock()
		return err
	}
	if len(p.calls) >= maxPendingCalls {
		p.mu.Unlock()
		return errTooManyCalls
	}
	p.nextID++
	id := p.nextID
	ch := make(chan rpcMessage, 1)
	p.calls[id] = ch
	p.mu.Unlock()

	idRaw := json.RawMessage(strconv.FormatInt(id, 10))
	as(idRaw)
	frame, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", ID: idRaw, Method: method, Params: raw})
	if err := p.send(frame); err != nil {
		p.forget(id)
		return err
	}
	sent()
	return p.await(ctx, id, ch, result)
}

// takenCallID is the id a taken over session/prompt is answered under: the
// bridge maps the agent's answer to it. Our own calls count from 1.
const takenCallID = 0

// adopt awaits the answer to a call made on an earlier connection, from now:
// the function returned waits for it as call does.
func (p *peer) adopt() func(ctx context.Context, result any) error {
	ch := make(chan rpcMessage, 1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed != nil {
		close(ch)
	} else {
		p.calls[takenCallID] = ch
		p.replaying = true // nothing of the turn arrives before the bridge is told
	}
	return func(ctx context.Context, result any) error { return p.await(ctx, takenCallID, ch, result) }
}

// await waits for the answer to call id.
func (p *peer) await(ctx context.Context, id int64, ch chan rpcMessage, result any) error {
	select {
	case msg, ok := <-ch:
		if !ok {
			return p.closedErr()
		}
		if msg.Error != nil {
			return msg.Error
		}
		if result == nil || len(msg.Result) == 0 {
			return nil
		}
		return json.Unmarshal(msg.Result, result)
	case <-ctx.Done():
		p.forget(id)
		_ = p.notify(methodCancelRequest, cancelRequestNotification{RequestID: json.RawMessage(strconv.FormatInt(id, 10))})
		return ctx.Err()
	}
}

func (p *peer) notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	frame, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", Method: method, Params: raw})
	return p.send(frame)
}

// receive routes one ACP frame. It runs on the reader goroutine.
func (p *peer) receive(frame []byte) {
	if len(frame) > 0 && frame[0] == '[' {
		p.reply(json.RawMessage("null"), nil, &rpcError{Code: codeInvalidRequest, Message: "batches are not part of ACP v1"})
		return
	}
	var msg rpcMessage
	if err := json.Unmarshal(frame, &msg); err != nil || msg.JSONRPC != "2.0" {
		p.reply(json.RawMessage("null"), nil, &rpcError{Code: codeParseError, Message: "not a JSON-RPC 2.0 message"})
		return
	}
	switch {
	case msg.Method == "" && len(msg.ID) > 0:
		p.answered(msg)
	case msg.Method == methodCancelRequest:
		var n cancelRequestNotification
		if json.Unmarshal(msg.Params, &n) == nil {
			p.mu.Lock()
			cancel := p.served[string(n.RequestID)]
			p.mu.Unlock()
			if cancel != nil {
				cancel(errCancelledByAgent)
			}
		}
	case len(msg.ID) > 0:
		p.serve(msg)
	default:
		if msg.Method == methodCaughtUp {
			p.mu.Lock()
			p.replaying = false
			p.mu.Unlock()
		}
		p.h.notification(msg.Method, msg.Params)
	}
}

func (p *peer) answered(msg rpcMessage) {
	id, err := strconv.ParseInt(string(msg.ID), 10, 64)
	if err != nil {
		return // not an id this peer minted
	}
	p.mu.Lock()
	ch, ok := p.calls[id]
	delete(p.calls, id)
	p.mu.Unlock()
	if ok {
		ch <- msg
	}
}

func (p *peer) serve(msg rpcMessage) {
	key := string(msg.ID)
	ctx, cancel := context.WithCancelCause(p.ctx)
	p.mu.Lock()
	if len(p.served) >= maxServedRequests {
		p.mu.Unlock()
		cancel(nil)
		p.reply(msg.ID, nil, &rpcError{Code: codeInternalError, Message: "too many requests in flight"})
		return
	}
	p.served[key] = cancel
	if p.replaying {
		ctx = context.WithValue(ctx, replayedCtx{}, true)
	}
	p.mu.Unlock()
	since := 0
	if p.resumes != nil {
		since = p.resumes()
	}
	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.served, key)
			p.mu.Unlock()
			cancel(nil)
		}()
		defer recovery.Log("acp: an agent's request", func() {
			p.reply(msg.ID, nil, &rpcError{Code: codeInternalError, Message: recovery.ErrPanicked.Error()})
		})
		result, rerr := p.h.request(ctx, msg.Method, msg.Params)
		if s, ok := result.(standing); ok {
			s.since = since
			result = s
		}
		if errors.Is(context.Cause(ctx), errCancelledByAgent) {
			if s, ok := result.(standing); ok {
				s.left()
			}
			result, rerr = nil, &rpcError{Code: codeCancelled, Message: "request cancelled"}
		}
		p.reply(msg.ID, result, rerr)
	}()
}

// standing is a result that stands only for now: a connection back from a drop
// sends what now says instead, and had is called once the agent's side has it,
// or left when the agent withdrew its request first. shut is whether result may
// not go out even now, so that now is asked for the first send too.
type standing struct {
	shut   func() bool
	result any
	now    func(context.Context) any
	had    func()
	left   func()
	since  int // resumes as its request came
}

func (p *peer) reply(id json.RawMessage, result any, rerr *rpcError) {
	s, ok := result.(standing)
	if ok && rerr == nil && s.shut != nil && s.shut() {
		s.result = s.now(context.Background())
	}
	if !ok || rerr != nil || p.sendAnswer == nil {
		if ok {
			result = s.result
		}
		_ = p.send(encodeReply(id, result, rerr))
		return
	}
	_ = p.sendAnswer(s.since, encodeReply(id, s.result, nil), func(ctx context.Context) []byte { return encodeReply(id, s.now(ctx), nil) }, s.had)
}

func encodeReply(id json.RawMessage, result any, rerr *rpcError) []byte {
	msg := rpcMessage{JSONRPC: "2.0", ID: id, Error: rerr}
	if rerr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			msg.Error = &rpcError{Code: codeInternalError, Message: "could not encode the answer"}
		} else {
			msg.Result = raw
		}
	}
	frame, _ := json.Marshal(msg)
	return frame
}

func (p *peer) forget(id int64) {
	p.mu.Lock()
	delete(p.calls, id)
	p.mu.Unlock()
}

// close ends the conversation for good: waiting calls fail with err, and every
// request we are still answering sees its context end, with cause.
func (p *peer) close(err, cause error) {
	p.mu.Lock()
	if p.closed != nil {
		p.mu.Unlock()
		return
	}
	p.closed = err
	calls := p.calls
	p.calls = map[int64]chan rpcMessage{}
	p.mu.Unlock()
	p.cancel(cause)
	for _, ch := range calls {
		close(ch)
	}
}

// closedErr is the reason a closed peer gave; only a closed peer closes a
// call's channel, so it is always set here.
func (p *peer) closedErr() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}
