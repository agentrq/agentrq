// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// bridgeSubprotocol names the control protocol this endpoint shares with
// acp-gateway's native mode. A change to the control frames is a new name.
const bridgeSubprotocol = "agentrq.bridge.1"

// takeoverSubprotocol is bridgeSubprotocol with a "turn" frame each way after a
// welcome that resumed nothing: the bridge says what turn its agent is in the
// middle of, if any, and the server whether it takes that turn over. A bridge
// offers both names, and either side falls back to the older one.
const takeoverSubprotocol = "agentrq.bridge.2"

// controlPrefix starts every control frame and no ACP frame. AgentRQ writes
// its ACP frames with "jsonrpc" first, and the bridge refuses to forward an
// agent line that starts with this prefix, so the agent cannot forge one.
var controlPrefix = []byte(`{"agentrqBridge":`)

func isControl(frame []byte) bool { return bytes.HasPrefix(frame, controlPrefix) }

// frameReadLimit is maxFrameBytes as a variable, so that a test can shrink it.
var frameReadLimit int64 = maxFrameBytes

// Close codes, spec §5.3.
const (
	closeRestart      = 4000
	closeGraceOrGone  = 4001
	closeVersion      = 4002
	closeAuthRequired = 4003
)

// control is one control frame. Field order is the wire order: the kind first.
type control struct {
	Kind         string   `json:"agentrqBridge"`
	ConnectionID string   `json:"connectionId,omitempty"`
	Resumed      *bool    `json:"resumed,omitempty"`
	Received     *int64   `json:"received,omitempty"`
	GraceSeconds int      `json:"graceSeconds,omitempty"`
	Lines        []string `json:"lines,omitempty"`
	Code         *int     `json:"code,omitempty"`
	Signal       *string  `json:"signal,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	Error        string   `json:"error,omitempty"`
	Message      string   `json:"message,omitempty"`

	// On a "turn" frame. From the bridge, the turn: the task, the agent's
	// session, the server's name for the turn, and what the agent answered as
	// the session opened. From the server, whether it took the turn over.
	TaskID    string          `json:"taskId,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Turn      string          `json:"turn,omitempty"`
	Session   json.RawMessage `json:"session,omitempty"`
	Accepted  *bool           `json:"accepted,omitempty"`
}

func encodeControl(c control) []byte { b, _ := json.Marshal(c); return b }

func decodeControl(frame []byte) (control, error) {
	var c control
	err := json.Unmarshal(frame, &c)
	return c, err
}

// ring keeps the ACP frames one side sent that the other has not yet
// acknowledged, oldest first, so that a resume can send them again. Frames
// expiring in the order they were sent make a FIFO the right shape: an ack
// pops from the head in amortised O(1), and the slice is compacted once half
// of it is spent.
type ring struct {
	frames []*kept
	head   int
	first  int64 // sequence number of frames[head]
	bytes  int
	sent   int64 // frames ever pushed
	broken bool  // overflowed: a resume would leave a gap, so none is allowed

	// waiting is the answers whose arrival nobody was told of yet, oldest
	// first. An overflow takes their frames, not the word that they arrived.
	waiting []arrival
}

// arrival is what to call once the peer has the frame seq.
type arrival struct {
	seq int64
	had func()
}

func newRing() ring { return ring{first: 1} }

// kept is a frame the bridge may not have. An answer that stands only for now
// has the other two: now is it as it stands when it is to be sent again, and
// had is called once the bridge has it.
type kept struct {
	frame []byte
	now   func(context.Context) []byte
	had   func()
}

func (r *ring) push(k *kept) {
	f := k.frame
	r.sent++
	if k.had != nil {
		r.waiting = append(r.waiting, arrival{r.sent, k.had})
	}
	if r.broken {
		return
	}
	r.frames = append(r.frames, k)
	r.bytes += len(f)
	if len(r.frames)-r.head > replayMaxFrames || r.bytes > replayMaxBytes {
		r.broken, r.frames, r.head, r.bytes = true, nil, 0, 0
	}
}

func (r *ring) ack(received int64) {
	r.has(received)
	for r.head < len(r.frames) && r.first <= received {
		r.bytes -= len(r.frames[r.head].frame)
		r.frames[r.head] = nil
		r.head++
		r.first++
	}
	if r.head > 0 && r.head*2 >= len(r.frames) {
		r.frames = append([]*kept(nil), r.frames[r.head:]...)
		r.head = 0
	}
}

// has tells the answers among the first received frames that the bridge has
// them, each once.
func (r *ring) has(received int64) {
	for len(r.waiting) > 0 && r.waiting[0].seq <= received {
		recovery.Go("acp: an answer arrived", r.waiting[0].had)
		r.waiting = r.waiting[1:]
	}
}

// standing is the kept answers past the peer's count that stand only for now.
func (r *ring) standing(received int64) (answers []*kept) {
	for i, k := range r.frames[r.head:] {
		if r.first+int64(i) > received && k.now != nil {
			answers = append(answers, k)
		}
	}
	return answers
}

// after returns the frames past the peer's count, or false when they are no
// longer all here: acknowledged already, never sent, or lost to an overflow.
func (r *ring) after(received int64) ([]*kept, bool) {
	switch {
	case r.broken, received > r.sent, received+1 < r.first:
		return nil, false
	case received == r.sent:
		return nil, true
	}
	start := r.head + int(received+1-r.first)
	return append([]*kept(nil), r.frames[start:]...), true
}

const (
	errGraceExpired err = "the bridge did not come back within the grace window"
	errBridgeBye    err = "the bridge shut down"
	errReplaced     err = "the bridge started over on a new connection"
	// errGatewayGone is errBridgeBye said by the bridge's machine: a killed
	// one says no goodbye.
	errGatewayGone err = "the machine says the bridge has ended"
	// errServerShutdown ends every connection when this server goes away:
	// the bridge reconnects to the next one, so nothing it held is over.
	errServerShutdown err = "the server is shutting down"
	// errAccountReleased ends an account's connections when the account
	// moves to another instance, which carries its tasks on: like a
	// shutdown, nothing it held is over, and nothing is said in its tasks.
	errAccountReleased err = "the account moved to another instance"
	errNotResumable    err = "too much was sent while the bridge was away to resume"
	errSlowBridge      err = "the bridge stopped reading"
	errNewSocket       err = "the bridge resumed on a new socket"
	errTextFramesOnly  err = "text frames only"
)

// engine is the ACP side of one connection (Task 5). run returns when the
// connection is over, and its error is the reason kept.
type engine interface {
	run(ctx context.Context, c *connection) error
}

// bridgeMeta is what the bridge said about itself in its upgrade headers.
type bridgeMeta struct {
	BridgeVersion, Agent, Model, Effort, Mode, AuthMethod, Platform string
	PermissionTimeout                                               time.Duration // <0 means the default; 0 means none
	// member is who the bridge's token was made for, empty for the account's
	// own: from the token, never a header.
	member string
}

// timing is a connection's copy of the package's timings, taken when it is
// created, so that a test shrinking one never races an older connection.
type timing struct {
	grace, ping, pong, ack time.Duration
	readLimit              int64
}

// connection is one logical bridge connection. It outlives the sockets that
// carry it by up to graceWindow between them, so a network blip costs nothing:
// frames sent meanwhile wait in the ring and are replayed on resume.
//
// Lock order: deliverMu, then mu. Nothing is called back while mu is held.
type connection struct {
	id          string
	workspaceID int64
	userID      string
	token       string // the bridge's bearer token: handed to the agent, never logged
	meta        bridgeMeta
	timing      timing
	hubClosing  <-chan struct{} // the hub's, closed as the server shuts down
	hub         *Hub            // the hub that admitted it; nil in tests that build one
	takesOver   bool            // the bridge speaks takeoverSubprotocol
	replaced    *connection     // the connection this one was put in the place of

	// deliverMu makes counting a frame and handing it to the engine one step,
	// which a resume waits for: a frame read on a dropping socket is either
	// counted before the welcome reports the count, or never delivered at all.
	deliverMu sync.Mutex

	mu        sync.Mutex
	ws        *websocket.Conn
	out       chan outgoing
	sent      ring
	received  int64
	unacked   int
	grace     *time.Timer
	graceGen  int         // which detach the running grace timer belongs to
	gone      *goneBridge // set while the bridge may be one that has ended
	resumes   int         // how often a socket was put under it
	attached  bool        // the state onState last learned, or is about to
	ended     bool
	err       error
	closeCode int // written by the writer once it has sent what was queued
	closeText string
	stopped   chan struct{} // closed once its engine has torn down; nil before one starts
	done      chan struct{}
	stateKick chan struct{}
	onFrame   func([]byte)
	onControl func(control)
	onState   func(bool)
	onLost    func([]agentlink.CutTurn)
}

func newConnection(id string, workspaceID int64, userID string, meta bridgeMeta) *connection {
	c := &connection{id: id, workspaceID: workspaceID, userID: userID, meta: meta,
		timing: timing{grace: graceWindow, ping: pingEvery, pong: pongWait, ack: ackEvery, readLimit: frameReadLimit},
		sent:   newRing(), done: make(chan struct{}), stateKick: make(chan struct{}, 1),
		onFrame: func([]byte) {}, onControl: func(control) {}, onState: func(bool) {}}
	go c.dispatchState()
	return c
}

func (c *connection) ID() string         { return c.id }
func (c *connection) Meta() bridgeMeta   { return c.meta }
func (c *connection) WorkspaceID() int64 { return c.workspaceID }
func (c *connection) UserID() string     { return c.userID }
func (c *connection) Token() string      { return c.token }

// serverClosing reports whether the server has begun shutting down.
func (c *connection) serverClosing() bool {
	select {
	case <-c.hubClosing:
		return true
	default:
		return false
	}
}

// accountReleases counts the releases of the connection's account so far,
// for a timer to tell whether the account moved while it waited.
func (c *connection) accountReleases() uint64 {
	if c.hub == nil {
		return 0
	}
	return c.hub.releasesOf(c.userID)
}

// engineRunning gives the connection the channel its engine closes once it
// has torn down.
func (c *connection) engineRunning() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = make(chan struct{})
	return c.stopped
}

// engineStopped is closed once the connection's engine has torn down, and is
// nil if none was started.
func (c *connection) engineStopped() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

func (c *connection) OnFrame(fn func([]byte))    { c.onFrame = fn }
func (c *connection) OnControl(fn func(control)) { c.onControl = fn }
func (c *connection) Done() <-chan struct{}      { return c.done }

// OnLost is told the turns another of the workspace's connections had when it
// did not come back within its grace window, once its engine has torn down.
func (c *connection) OnLost(fn func([]agentlink.CutTurn)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onLost = fn
}

// tellLost tells the workspace's other connections that this one did not come
// back, with the turns it had.
func (c *connection) tellLost(turns []agentlink.CutTurn) {
	if c.hub == nil || len(turns) == 0 {
		return
	}
	for _, o := range c.hub.others(c) {
		o.mu.Lock()
		fn := o.onLost
		o.mu.Unlock()
		if fn != nil {
			recovery.Go("acp: telling of a lost connection", func() { fn(turns) })
		}
	}
}

// OnState is told when a socket attaches (true) and when one drops into the
// grace window (false), in order and from one goroutine. A drop and a resume
// close together may be told as nothing at all.
func (c *connection) OnState(fn func(bool)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onState = fn
}

func (c *connection) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// reaches reports whether a frame sent now goes out on a socket.
func (c *connection) reaches() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.ended && c.ws != nil
}

// outgoing is a frame for the socket's writer. One with a seq is an answer the
// workspace waits to know the arrival of: a ping goes after it, whose pong
// says that the bridge has everything up to that ACP frame.
type outgoing struct {
	frame []byte
	seq   int64
}

// Send queues one ACP frame for the bridge. It never blocks: while detached the
// frame waits in the ring, and a socket that cannot keep up is dropped into
// the grace window rather than allowed to stall the engine.
func (c *connection) Send(frame []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendLocked(&kept{frame: frame})
}

// Resumes is how often a socket was put under the connection so far.
func (c *connection) Resumes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resumes
}

// SendAnswer is Send for an answer that stands only for now: see kept. since is
// what Resumes was before frame was settled. If the bridge came back meanwhile,
// renew has not seen the answer, and what it stands on may have gone while the
// line was down: now is asked first.
func (c *connection) SendAnswer(since int, frame []byte, now func(context.Context) []byte, had func()) error {
	for {
		c.mu.Lock()
		if c.resumes == since || c.ended {
			defer c.mu.Unlock()
			return c.sendLocked(&kept{frame: frame, now: now, had: had})
		}
		since = c.resumes
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), renewWithin)
		frame = now(ctx)
		cancel()
	}
}

func (c *connection) sendLocked(k *kept) error {
	if c.ended {
		return errPeerClosed
	}
	c.sent.push(k)
	if c.ws == nil {
		if c.sent.broken {
			c.endLocked(errNotResumable)
		}
		return nil
	}
	select {
	case c.out <- outgoingOf(k, c.sent.sent):
	default:
		c.detachLocked(errSlowBridge)
	}
	return nil
}

func outgoingOf(k *kept, seq int64) outgoing {
	if k.had == nil {
		seq = 0
	}
	return outgoing{frame: k.frame, seq: seq}
}

// Control sends a control frame on the current socket, if there is one.
func (c *connection) Control(ctl control) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws == nil || c.ended {
		return
	}
	select {
	case c.out <- outgoing{frame: encodeControl(ctl)}:
	default:
		c.detachLocked(errSlowBridge)
	}
}

// attach puts a socket under the connection: the welcome first, then every
// frame the bridge has not received, then whatever comes next — in that
// order, because nothing else can be queued while the lock is held. A socket
// still attached is dropped first: the bridge has given up on it.
func (c *connection) attach(ws *websocket.Conn, peerReceived int64, resumed bool) error {
	if err := c.renew(peerReceived); err != nil {
		return err
	}
	c.deliverMu.Lock()
	defer c.deliverMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return errPeerClosed
	}
	replay, ok := c.sent.after(peerReceived)
	if !ok {
		return errNotResumable
	}
	c.sent.ack(peerReceived)
	if c.ws != nil {
		zlog.Info().Str("connection", c.id).Msg("acp v1: " + errNewSocket.Error() + "; dropping the old one")
		c.releaseLocked()
	}
	if c.grace != nil {
		c.grace.Stop()
		c.grace = nil
	}
	c.gone = nil // it is there after all
	c.ws = ws
	c.out = make(chan outgoing, outboundQueueCap+len(replay)+1)
	received := c.received
	c.out <- outgoing{frame: encodeControl(control{Kind: "welcome", ConnectionID: c.id, Resumed: &resumed,
		Received: &received, GraceSeconds: int(c.timing.grace / time.Second)})}
	for i, k := range replay {
		c.out <- outgoingOf(k, peerReceived+int64(i)+1)
	}
	c.unacked = 0
	go c.writer(ws, c.out)
	go c.reader(ws)
	c.setStateLocked(true)
	return nil
}

// renewWithin is how long a bridge that is back waits for its answers to be
// looked at again, all of them together: what is not known by then is a no.
var renewWithin = 2 * time.Second

// renew has every answer the bridge has not received, and is about to be sent
// again, say what stands now. It is asked without the lock: it reads the
// database, and the bridge is back, so its grace ends first.
func (c *connection) renew(peerReceived int64) error {
	c.mu.Lock()
	_, ok := c.sent.after(peerReceived)
	switch {
	case c.ended:
		c.mu.Unlock()
		return errPeerClosed
	case !ok:
		c.mu.Unlock()
		return errNotResumable
	case c.grace != nil:
		c.grace.Stop()
		c.grace = nil
		c.graceGen++ // it may have fired already
	}
	c.resumes++
	c.mu.Unlock()
	defer recovery.Log("acp: looking at the answers kept for an agent", c.fail)
	ctx, cancel := context.WithTimeout(context.Background(), renewWithin)
	defer cancel()
	asked := map[*kept]bool{}
	for {
		c.mu.Lock()
		answers := slices.DeleteFunc(c.sent.standing(peerReceived), func(k *kept) bool { return asked[k] })
		c.mu.Unlock()
		if len(answers) == 0 {
			return nil
		}
		for _, k := range answers {
			asked[k] = true
			frame := k.now(ctx)
			c.mu.Lock()
			if slices.Contains(c.sent.frames, k) {
				c.sent.bytes += len(frame) - len(k.frame)
			}
			k.frame = frame
			c.mu.Unlock()
		}
	}
}

func (c *connection) reader(ws *websocket.Conn) {
	defer recovery.Log("acp: reading from an agent", c.fail)
	ws.SetReadLimit(c.timing.readLimit)
	_ = ws.SetReadDeadline(time.Now().Add(c.timing.pong))
	ws.SetPongHandler(func(seq string) error {
		if n, err := strconv.ParseInt(seq, 10, 64); err == nil {
			c.mu.Lock()
			if c.ws == ws {
				c.sent.has(n)
			}
			c.mu.Unlock()
		}
		return ws.SetReadDeadline(time.Now().Add(c.timing.pong))
	})
	for {
		kind, frame, err := ws.ReadMessage()
		if err != nil {
			c.detach(ws, err)
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(c.timing.pong))
		switch {
		case kind != websocket.TextMessage:
			c.closeSocket(ws, websocket.CloseUnsupportedData, errTextFramesOnly)
			return
		case isControl(frame):
			c.handleControl(frame)
		default:
			c.deliver(ws, frame)
		}
	}
}

// deliver counts one ACP frame from the bridge and hands it to the engine,
// unless ws is no longer the connection's socket: then it was closed, and its
// reader's next read fails.
func (c *connection) deliver(ws *websocket.Conn, frame []byte) {
	c.deliverMu.Lock()
	defer c.deliverMu.Unlock()
	c.mu.Lock()
	if c.ws != ws {
		c.mu.Unlock()
		return
	}
	c.received++
	c.unacked++
	ack := c.unacked >= ackEveryFrames
	if ack {
		c.unacked = 0
	}
	received := c.received
	c.mu.Unlock()
	c.onFrame(frame)
	if ack {
		c.Control(control{Kind: "ack", Received: &received})
	}
}

func (c *connection) handleControl(frame []byte) {
	ctl, err := decodeControl(frame)
	if err != nil {
		zlog.Warn().Str("connection", c.id).Msg("acp v1: a control frame that is not JSON; ignoring it")
		return
	}
	switch ctl.Kind {
	case "ack":
		if ctl.Received != nil {
			c.acked(*ctl.Received)
		}
	case "bye":
		c.End(errBridgeBye)
	default:
		c.onControl(ctl)
	}
}

func (c *connection) acked(received int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent.ack(received)
}

// fail ends the connection after a panic in its work: what the engine holds
// may be half changed, and only this connection has it.
func (c *connection) fail() { c.End(recovery.ErrPanicked) }

// writer is the socket's only writer, as gorilla requires; WriteControl is
// the one call allowed from elsewhere. Once out is closed it sends the close
// End asked for, after everything queued before it.
func (c *connection) writer(ws *websocket.Conn, out chan outgoing) {
	defer recovery.Log("acp: writing to an agent", c.fail)
	ping := time.NewTicker(c.timing.ping)
	acks := time.NewTicker(c.timing.ack)
	defer func() {
		ping.Stop()
		acks.Stop()
		_ = ws.Close()
	}()
	for {
		var err error
		select {
		case o, open := <-out:
			if !open {
				c.mu.Lock()
				code, text := c.closeCode, c.closeText
				c.mu.Unlock()
				if code != 0 {
					_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(writeWait))
				}
				return
			}
			_ = ws.SetWriteDeadline(time.Now().Add(writeWait))
			err = ws.WriteMessage(websocket.TextMessage, o.frame)
			if err == nil && o.seq != 0 {
				err = ws.WriteControl(websocket.PingMessage, strconv.AppendInt(nil, o.seq, 10), time.Now().Add(writeWait))
			}
		case <-ping.C:
			err = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait))
		case <-acks.C:
			c.ackPending()
		}
		if err != nil {
			c.detach(ws, err)
			return
		}
	}
}

// ackPending acknowledges what arrived since the last ack, if anything did.
func (c *connection) ackPending() {
	c.mu.Lock()
	pending, received := c.unacked > 0, c.received
	c.unacked = 0
	c.mu.Unlock()
	if pending {
		c.Control(control{Kind: "ack", Received: &received})
	}
}

// detach drops one socket (if it is still the current one) into the grace
// window.
func (c *connection) detach(ws *websocket.Conn, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws != ws {
		return
	}
	c.detachLocked(err)
}

// goneBridge is a bridge whose machine says it has ended: one connection's,
// the first of those it may be that has lost its socket.
type goneBridge struct {
	until time.Time
	taken atomic.Bool
}

func (g *goneBridge) take() bool {
	return g != nil && time.Now().Before(g.until) && g.taken.CompareAndSwap(false, true)
}

// bridgeGone ends the connection if its socket is lost, or else as it is: its
// machine's word may come first.
func (c *connection) bridgeGone(g *goneBridge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.grace == nil {
		c.gone = g
	} else if g.take() {
		c.endLocked(errGatewayGone)
	}
}

func (c *connection) detached() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.grace != nil
}

// detachLocked needs a socket attached, as every caller has checked.
func (c *connection) detachLocked(err error) {
	if c.gone.take() {
		c.releaseLocked()
		c.endLocked(errGatewayGone)
		return
	}
	zlog.Info().Str("connection", c.id).Err(err).Msg("acp v1: bridge socket lost; holding the connection for its grace window")
	c.releaseLocked()
	if c.sent.broken {
		c.endLocked(errNotResumable)
		return
	}
	c.graceGen++
	gen := c.graceGen
	c.grace = time.AfterFunc(c.timing.grace, func() { c.expireGrace(gen) })
	c.setStateLocked(false)
}

// releaseLocked closes the current socket at once; the frames still queued
// for it are in the ring.
func (c *connection) releaseLocked() {
	_ = c.ws.Close()
	close(c.out)
	c.ws, c.out = nil, nil
}

// expireGrace ends the connection, unless the grace timer of detach gen was
// overtaken by a resume after it had already fired.
func (c *connection) expireGrace(gen int) {
	defer recovery.Log("acp: ending a connection after its grace")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ws != nil || c.graceGen != gen {
		return
	}
	c.endLocked(errGraceExpired)
}

func (c *connection) closeSocket(ws *websocket.Conn, code int, reason error) {
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason.Error()), time.Now().Add(writeWait))
	c.detach(ws, reason)
}

// setStateLocked records the attached state and wakes dispatchState, which
// tells onState outside the lock.
func (c *connection) setStateLocked(attached bool) {
	c.attached = attached
	select {
	case c.stateKick <- struct{}{}:
	default:
	}
}

func (c *connection) dispatchState() {
	defer recovery.Log("acp: telling of a connection", c.fail)
	told := false
	for {
		select {
		case <-c.done:
			return
		case <-c.stateKick:
		}
		c.mu.Lock()
		attached, fn := c.attached, c.onState
		c.mu.Unlock()
		if attached != told {
			told = attached
			fn(attached)
		}
	}
}

// End finishes the logical connection: the grace timer goes, the socket is
// closed once what was queued for it is written, and Done closes. The first
// reason given is the one kept.
func (c *connection) End(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endLocked(err)
}

func (c *connection) endLocked(err error) {
	code, text := websocket.CloseNormalClosure, "bye"
	if errors.Is(err, errGraceExpired) || errors.Is(err, errReplaced) {
		code, text = closeGraceOrGone, err.Error()
	}
	c.endWithLocked(code, text, err)
}

// endWith is End with the close code given rather than the one err implies.
func (c *connection) endWith(code int, text string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endWithLocked(code, text, err)
}

func (c *connection) endWithLocked(code int, text string, err error) {
	if c.ended {
		return
	}
	c.ended, c.err = true, err
	if c.grace != nil {
		c.grace.Stop()
		c.grace = nil
	}
	if c.ws != nil {
		c.closeCode, c.closeText = code, text
		close(c.out)
		c.ws, c.out = nil, nil
	}
	close(c.done)
}
