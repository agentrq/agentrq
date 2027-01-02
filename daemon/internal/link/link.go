// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// Dialer opens the socket. An interface so a test can supply one without TLS,
// and so the insecure case is a decision made once, at construction.
type Dialer interface {
	Dial(url string, h http.Header) (*websocket.Conn, *http.Response, error)
}

// Link runs one profile's connection to the backend, for as long as it is
// asked to.
//
// It reconnects rather than exiting. A machine daemon that stopped when the
// server restarted would need somebody to walk over to that machine, which is
// the one thing this whole system exists to avoid.
type Link struct {
	Profile  string
	URL      string
	Identity Identity
	Dialer   Dialer
	// KeepToken stores the token the server replaces Identity's with; nil,
	// this daemon keeps the one it has.
	KeepToken func(token string) error
	// KeepAccount stores the account the server says the machine is in now;
	// nil, this daemon goes on naming the one it has.
	KeepAccount func(userID string) error
	Supervisor  *supervisor.Supervisor
	Log         *slog.Logger

	// Rand is the jitter source, injected so backoff can be tested.
	Rand func() float64
	// After is the reconnect loop's clock, injected for the same.
	After func(time.Duration) <-chan time.Time
	// PingEvery is how often the socket is pinged.
	PingEvery time.Duration

	// Updater replaces this daemon's binary when somebody approves it. Nil in
	// a build that cannot update itself, which then simply refuses.
	Updater *Updater

	// Restarter restarts this daemon when somebody asks, bringing its agents
	// back. Nil when the binary's own path cannot be resolved.
	Restarter *Restarter

	// Pending are sessions an update stopped, to be started again on the first
	// connection. Each link takes only its own profile's.
	Pending []restore.Session

	// Metrics is the machine's last measurement, and whether there has been
	// one. Read rather than measured: a heartbeat that waited on a disk that
	// had gone away would stop being a heartbeat at exactly the moment it was
	// most informative.
	Metrics func() (wire.Heartbeat, bool)
	// HeartbeatEvery is how often one is sent. Well under the backend's
	// threshold for calling a machine offline, so a machine has to miss
	// several beats before anybody is told it is gone.
	HeartbeatEvery time.Duration

	// ListAcpAgents and ListAcpModels ask the gateway what it can run,
	// injected so a dispatch test does not have to shell out to npx. Nil
	// defaults to the supervisor package's real implementation.
	ListAcpAgents func(ctx context.Context, profile string) []wire.AcpAgent
	ListAcpModels func(ctx context.Context, profile, dir, agent string) wire.AcpModelsList
	// ListAgentSignIn and SaveAgentKey sign agents in; nil is the supervisor
	// package's own.
	ListAgentSignIn func(ctx context.Context, profile, agent string) wire.AgentSignIn
	SaveAgentKey    func(ctx context.Context, profile string, req wire.SaveAgentKey) (wire.AgentSignIn, error)

	// siblings are the daemon's links; nil for one on its own.
	siblings *Siblings
	// owed are sessions to start again on the next connection, under mu.
	owed []restore.Session

	streams *streams
	unheard *unheard
	viewers *viewerCount
	// answered is whether the last connection's server answered a keepalive.
	// Run's goroutine only, which is also the one that reads the socket.
	answered bool
	switches typedSwitches
	// interrupting are the sessions with an Esc not yet read.
	interrupting sync.Map
	// beat asks for a heartbeat now, so the panel hears a new cap at once.
	beat chan struct{}

	// mu guards live, the connection held now: nil between connections.
	mu   sync.Mutex
	live *liveConn
}

// New builds a link.
func New(profile, url string, id Identity, d Dialer, s *supervisor.Supervisor, log *slog.Logger) *Link {
	return &Link{
		Profile:        profile,
		URL:            url,
		Identity:       id,
		Dialer:         d,
		Supervisor:     s,
		Log:            log,
		Rand:           rand.Float64,
		After:          time.After,
		PingEvery:      pingPeriod,
		HeartbeatEvery: DefaultHeartbeat,
		streams:        newStreams(),
		unheard:        newUnheard(),
		viewers:        newViewerCount(),
		beat:           make(chan struct{}, 1),
	}
}

// Run connects, serves, and reconnects until the context ends.
func (l *Link) Run(ctx context.Context) error {
	attempt, sentOn := 0, false
	for {
		l.answered = false
		err := l.once(ctx)
		if ctx.Err() != nil {
			return nil
		}

		attempt++
		wait := Backoff(attempt, l.Rand)
		// The first ping goes out PingEvery after the dial, so an answer means
		// the server kept this daemon that long and was still there. One that
		// refuses it, or stays silent, is backed off as before. One that sends
		// it elsewhere (1001) may do so sooner, and worked too: once, or two
		// that disagree on whose machine it is are dialled for ever.
		again := sentOn
		sentOn = websocket.IsCloseError(err, websocket.CloseGoingAway)
		if l.answered || sentOn && !again {
			attempt, wait = 1, Resume(l.Rand)
		}
		// Logged at the level it deserves: a machine that cannot reach its
		// backend is something the owner of that machine wants to find in the
		// journal, not a debug line.
		// The profile is already on the logger the caller handed in; naming it
		// again here is how a log line ends up saying it twice.
		l.Log.Warn("disconnected from the backend",
			"error", err, "retry_in", wait, "attempt", attempt)

		select {
		case <-ctx.Done():
			return nil
		case <-l.After(wait):
		}
	}
}

// once holds a single connection until it ends.
func (l *Link) once(ctx context.Context) error {
	ws, resp, err := l.Dialer.Dial(l.URL, l.Identity.Headers())
	if err != nil {
		if resp != nil {
			// The status is the difference between "the server is down" and
			// "this machine has been disabled", and the person reading the
			// log needs to be able to tell those apart.
			return fmt.Errorf("dial: %w (http %s)", err, resp.Status)
		}
		return fmt.Errorf("dial: %w", err)
	}

	conn := newConn(ws, l.PingEvery)
	conn.lastScreen = l.streams.lastScreen
	conn.keepScreen = l.streams.keepScreen
	conn.unheard = l.unheard
	conn.waiting = l.waiting
	conn.live = func() *Conn {
		if live := l.current(); live != nil {
			return live.conn
		}
		return nil
	}
	defer func() {
		l.setLive(nil)
		_ = conn.Close()
		// The viewers go; the pumps and the sessions do not. A daemon that
		// killed its agents every time the network blinked would be worse than
		// no daemon — and a pump is not the connection's to throw away either:
		// it holds the screen, and it is reading a terminal that is still
		// running.
		l.streams.detachAll()
	}()

	ws.SetReadLimit(maxFrame)
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(data string) error {
		// A peer may send a pong unasked, at any time: it is no answer.
		if data == keepalive {
			l.answered = true
			// A server that holds the machine reads its reports and drops them.
			if at := conn.pinged.Swap(0); at != 0 && !l.waiting() {
				l.unheard.heard(time.Unix(0, at))
			}
		}
		_ = ws.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-connCtx.Done()
		_ = conn.Close()
	}()

	// Before the hello, at which the backend forgets the sessions it does not list.
	// A server that says when it takes the machine is told then what runs.
	waiting := resp != nil && resp.Header.Get(wire.AcceptsHeader) != ""
	sayable := func(k unheardState) bool { return !waiting || ended(k) }
	l.sayAgain(conn, sayable)

	hostname, _ := os.Hostname()
	if err := conn.Control(wire.Control{Op: wire.OpHello, Body: mustJSON(wire.Hello{
		Version:  l.Identity.Version,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Hostname: hostname,
		// What this daemon is actually supervising. Empty after a restart,
		// which is how the backend learns that rows it thinks are running
		// are not.
		Sessions:     l.Supervisor.Running(l.Profile),
		Capabilities: l.capabilities(),
	})}); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	l.Log.Info("connected to the backend")
	// A server that says when the machine is accepted is waited for: nothing
	// saved is started on a machine it holds.
	l.setLive(&liveConn{ctx: connCtx, conn: conn, waiting: waiting})
	// Reported since, with no connection live.
	l.sayAgain(conn, func(k unheardState) bool { return k.at.IsZero() && sayable(k) })

	// The sessions that lived through the gap have pumps pointing at the
	// socket that went. They are moved onto this one, and anything somebody is
	// still watching is repainted — the browser never disconnected, so nobody
	// is going to ask to attach again on its behalf.
	for _, err := range l.streams.rebind(conn, func(id uint64) bool { return l.viewers.get(id) > 0 }) {
		l.Log.Warn("could not repaint a terminal after reconnecting", "error", err)
	}

	go l.heartbeat(connCtx, conn)
	go l.watchQuestions(connCtx, conn)
	if l.Updater != nil {
		go l.Updater.Watch(connCtx, conn)
	}

	if !waiting {
		l.bringPending(connCtx, conn)
	}

	return l.serve(connCtx, ws, conn)
}

// bringPending starts the agents waiting for a connection the server takes.
func (l *Link) bringPending(ctx context.Context, conn *Conn) {
	// Marked before they are taken, so no restart begins in between and leaves
	// them out of its note. With one claimed, they are left for the note, and
	// taken should it not happen.
	done, ok := l.Supervisor.RestoringUnlessRestarting()
	if !ok {
		l.Supervisor.AfterRestart(func() { l.bringBack(l.takeOwed()) })
		return
	}
	defer done()
	// Taken once: a reconnect is not a restart, and restoring again would start
	// a second copy of everything.
	for _, s := range l.takeOwed() {
		l.Restore(ctx, conn, s)
	}
}

// DefaultHeartbeat is how often the machine reports itself.
const DefaultHeartbeat = 15 * time.Second

// heartbeat reports the machine until the connection ends.
//
// Nothing is sent until there is a measurement to send. An empty heartbeat
// would land on the row as a snapshot of zero memory and an idle CPU, which is
// a confident lie where "we have not heard yet" is the truth — and it would
// defeat the nullable field that exists to tell those apart.
//
// Liveness does not depend on this. The connection's own ping and pong is what
// keeps a machine online, and the backend counts every pong.
func (l *Link) heartbeat(ctx context.Context, conn *Conn) {
	every := l.HeartbeatEvery
	if every <= 0 {
		every = DefaultHeartbeat
	}
	send := func() bool {
		if l.Metrics == nil {
			return false
		}
		hb, ok := l.Metrics()
		if !ok {
			return false
		}
		hb.Sessions = l.Supervisor.Running(l.Profile)
		hb.Activity = l.streams.activity(hb.Sessions)
		hb.Caps = l.caps()
		if err := conn.Control(wire.Control{Op: wire.OpHeartbeat, Body: mustJSON(hb)}); err != nil {
			l.Log.Debug("heartbeat not sent", "error", err)
		}
		return true
	}

	// Connecting and taking the first measurement race, and connecting
	// usually wins. Looking again shortly rather than waiting out a whole
	// interval is what stops a machine showing no metrics at all for the first
	// quarter of a minute after it appears.
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
			if send() {
				next.Reset(every)
			} else {
				next.Reset(WaitingForMetrics)
			}
		case <-l.beat:
			send()
		}
	}
}

// WaitingForMetrics is how often the heartbeat looks again while the first
// measurement is still being taken.
const WaitingForMetrics = 500 * time.Millisecond

// serve reads frames until the connection ends.
func (l *Link) serve(ctx context.Context, ws *websocket.Conn, conn *Conn) error {
	for {
		typ, data, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		if typ != websocket.BinaryMessage {
			// The protocol is binary. A text frame is a peer that has
			// misunderstood it, and continuing would mean guessing.
			return errors.New("link: non-binary frame from the backend")
		}
		f, err := wire.Decode(data)
		if err != nil {
			return fmt.Errorf("link: undecodable frame: %w", err)
		}
		l.dispatch(ctx, conn, f)
	}
}

// dispatch acts on one frame.
//
// Nothing here returns an error to the caller, and that is deliberate: a bad
// frame must not cost the connection, because every other session on this
// machine is on it.
func (l *Link) dispatch(ctx context.Context, conn *Conn, f wire.Frame) {
	if f.Type != wire.TypeControl {
		if f.Type == wire.TypeResize {
			l.resizeScreen(f)
		}
		if l.holdSwitch(f) {
			return // typed in its turn, once no question is open
		}
		if err := l.Supervisor.HandleFrame(l.Profile, f); err != nil {
			l.Log.Warn("could not deliver a frame to its session",
				"type", f.Type.String(), "session", f.SessionID, "error", err)
		}
		return
	}

	c, err := wire.ParseControl(f)
	if err != nil {
		l.Log.Warn("unreadable control message", "error", err)
		return
	}

	switch c.Op {
	case wire.OpAccepted:
		if l.accepted() {
			l.sayAgain(conn, func(k unheardState) bool { return !ended(k) })
		}
		l.bringPending(ctx, conn)
	case wire.OpAttach, wire.OpDetach:
		l.attach(c)
	case wire.OpStartSession:
		// Handled by the supervisor, and then wired to a pump — the supervisor
		// knows about processes, and this knows about the connection.
		l.start(ctx, conn, c)
	case wire.OpUpdateNow:
		l.updateNow(ctx, conn, c)
	case wire.OpRestart:
		l.restartNow(ctx, conn, c)
	case wire.OpListAcpAgents:
		// Its own goroutine: this shells out and can take tens of seconds on
		// a cold npx cache, and the frame loop reading this connection must
		// not block behind it — every session on the machine rides the same
		// socket.
		go l.listAcpAgents(ctx, conn, c)
	case wire.OpListAcpModels:
		go l.listAcpModels(ctx, conn, c)
	case wire.OpListCustomAgents, wire.OpSaveCustomAgent, wire.OpRemoveCustomAgent:
		// Its own goroutine: saving looks the program up on disk.
		go l.customAgents(conn, c)
	case wire.OpListAgentSignIn, wire.OpSaveAgentKey:
		// Its own goroutine: the gateway starts the agent to ask it.
		go l.agentSignIn(ctx, conn, c)
	case wire.OpGetAcpGateway, wire.OpSetAcpGateway:
		// Its own goroutine: setting looks the program up on disk.
		go l.acpGateway(conn, c)
	case wire.OpSessionLimit:
		l.sessionLimit(c)
	case wire.OpRenewToken:
		l.renewToken(conn, c)
	case wire.OpAccountMoved:
		l.accountMoved(conn, c)
	case wire.OpInterruptSession:
		// Its own goroutine: a program that reads nothing lets the terminal
		// fill, and the write waits.
		go l.interrupt(c)
	case wire.OpKillSession:
		// Its own goroutine: a program slow to leave takes seconds.
		go l.stopSession(ctx, conn, c)
	case wire.OpRemoveForkDir:
		// Its own goroutine too: git and deleting a whole tree can take a
		// minute, and every session on the machine rides this socket.
		go l.handle(ctx, conn, c)
	default:
		l.handle(ctx, conn, c)
	}
}

// handle passes a control message to the supervisor.
func (l *Link) handle(ctx context.Context, conn *Conn, c wire.Control) {
	if err := l.Supervisor.Handle(ctx, l.Profile, c, conn); err != nil {
		l.Log.Warn("control message failed", "op", string(c.Op), "error", err)
	}
}

// interrupt types Esc into one of this profile's sessions, as a person at its
// terminal would. Never over an open question, where Esc is an answer, nor
// once no turn runs: the person's page may be a heartbeat behind.
func (l *Link) interrupt(c wire.Control) {
	var req wire.InterruptSession
	if err := json.Unmarshal(c.Body, &req); err != nil {
		l.Log.Warn("unreadable interrupt", "error", err)
		return
	}
	pump, ok := l.streams.get(req.SessionID)
	if !ok || !l.Supervisor.Owns(l.Profile, req.SessionID) {
		l.Log.Info("no session to interrupt", "session", req.SessionID)
		return
	}
	if pump.Screen.Asking() {
		l.Log.Info("not interrupting a session with an open question", "session", req.SessionID)
		return
	}
	if !pump.Screen.Interruptible() {
		l.Log.Info("not interrupting a session with no turn running", "session", req.SessionID)
		return
	}
	// One Esc at a time: more asked while the program reads nothing would all
	// reach it after the turn they were meant for.
	if _, waiting := l.interrupting.LoadOrStore(req.SessionID, struct{}{}); waiting {
		l.Log.Info("an interrupt already waits to be read", "session", req.SessionID)
		return
	}
	defer l.interrupting.Delete(req.SessionID)
	// Owned, so it is held; one that ends meanwhile refuses the write.
	sess, err := l.Supervisor.Get(req.SessionID)
	if err == nil && sess.PTY() != nil {
		_, err = sess.PTY().Write([]byte{0x1b})
	}
	if err != nil {
		l.Log.Warn("could not interrupt a session", "session", req.SessionID, "error", err)
	}
}

// stopSession passes a kill to the supervisor, and tells a server that waits
// for the answer whether the agent ended.
func (l *Link) stopSession(ctx context.Context, conn *Conn, c wire.Control) {
	err := l.Supervisor.Handle(ctx, l.Profile, c, conn)
	if err != nil {
		l.Log.Warn("could not stop a session", "error", err)
	}
	// A server older than the answer sends no id.
	var req wire.KillSession
	if c.ID == "" || json.Unmarshal(c.Body, &req) != nil {
		return
	}
	res := wire.StopResult{SessionID: req.SessionID}
	if err != nil {
		res.Error = strings.TrimPrefix(err.Error(), supervisor.ErrStillRunning.Error()+": ")
	}
	_ = conn.Control(wire.Control{ID: c.ID, Op: wire.OpStopResult, Body: mustJSON(res)})
}

// capturingReporter passes state reports through and remembers the last
// failure, so it can be logged where the machine's owner will see it.
type capturingReporter struct {
	to   supervisor.Reporter
	mu   sync.Mutex
	last string
	// beforeRunning runs just before "running" is sent, so a viewer the
	// backend lets in on hearing it finds the terminal's stream there.
	beforeRunning func()
	// progress shows the launch in its terminal before the agent is running;
	// nil when its stream is made only once it is.
	progress supervisor.Progress
	// reserved is called once the session is held; nil when nobody waits.
	reserved func()
	// lastWords is the last line the agent printed, set once its terminal is
	// read. A failing exit carries it as the reason, because nobody can open
	// the terminal of a session that has ended.
	lastWords func() string
}

func (r *capturingReporter) Progress() supervisor.Progress { return r.progress }

func (r *capturingReporter) Reserved() {
	if r.reserved != nil {
		r.reserved()
	}
}

func (r *capturingReporter) ReportSessionState(st wire.SessionState) error {
	if st.Error == "" && st.ExitCode != nil && *st.ExitCode != 0 && r.lastWords != nil {
		st.Error = r.lastWords()
	}
	if st.Error != "" {
		r.mu.Lock()
		r.last = st.Error
		r.mu.Unlock()
	}
	if st.State == string(supervisor.StateRunning) && r.beforeRunning != nil {
		r.beforeRunning()
	}
	return r.to.ReportSessionState(st)
}

func (r *capturingReporter) reason() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == "" {
		return "no reason was reported"
	}
	return r.last
}

// updateNow acts on an approval.
//
// Run on its own goroutine, because it ends with this process being replaced
// and the frame loop is what would otherwise be waiting for it.
func (l *Link) updateNow(ctx context.Context, conn *Conn, c wire.Control) {
	var req wire.UpdateNow
	if err := json.Unmarshal(c.Body, &req); err != nil {
		l.Log.Warn("unreadable update approval", "error", err)
		return
	}
	if l.Updater == nil {
		// A build that cannot update itself says so rather than ignoring the
		// request: somebody is watching a button they just pressed.
		l.report(conn, c.ID, "this build cannot update itself")
		return
	}

	go func() {
		if err := l.Updater.Apply(ctx, req.Version); err != nil {
			l.Log.Error("update refused", "approved", req.Version, "error", err)
			l.report(conn, c.ID, toldTo(l.Profile, err))
			// A release came out after the offer. Offer it now, or the panel
			// keeps the old version and the button fails until the hourly check.
			if errors.Is(err, ErrNotWhatWasApproved) {
				l.Updater.Check(ctx, conn)
			}
			l.recoverFrom(err)
		}
	}()
}

// restartNow acts on a request to restart, which brings the agents back.
func (l *Link) restartNow(ctx context.Context, conn *Conn, c wire.Control) {
	if l.Restarter == nil {
		l.report(conn, c.ID, "this daemon cannot restart itself")
		return
	}
	go func() {
		if err := l.Restarter.Now(ctx); err != nil {
			l.Log.Error("restart failed", "error", err)
			l.report(conn, c.ID, toldTo(l.Profile, err))
			l.recoverFrom(err)
		}
	}()
}

// recoverFrom starts again, in this process, the agents a handover stopped for
// a restart that did not happen: the next daemon was going to, and there is
// not one. Every profile's, each over its own link.
func (l *Link) recoverFrom(err error) {
	var off *calledOff
	if !errors.As(err, &off) {
		return
	}
	if off.broughtBack != nil {
		defer off.broughtBack()
	}
	owed := map[*Link][]restore.Session{}
	for _, s := range off.sessions {
		peer := l.peer(s.Profile)
		if peer == nil {
			l.Log.Warn("a session of a profile with no connection was stopped and is not coming back", "session", s.ID)
			l.Supervisor.Abandon(s.ID)
			continue
		}
		owed[peer] = append(owed[peer], s)
	}
	for peer, sessions := range owed {
		peer.bringBack(sessions)
	}
}

// sessionLimit applies the server's limit for this profile, the only cap there
// is, and says so in the next heartbeat, sent now.
func (l *Link) sessionLimit(c wire.Control) {
	// A pointer, so a missing or null limit is refused rather than read as
	// 0, which would lift the cap altogether.
	var req struct {
		Limit *int `json:"limit"`
	}
	if err := json.Unmarshal(c.Body, &req); err != nil || req.Limit == nil {
		l.Log.Warn("unreadable session limit from the server", "body", string(c.Body), "error", err)
		return
	}
	if !l.Supervisor.SetServerLimit(l.Profile, *req.Limit) {
		return
	}
	l.Log.Info("the server set this account's session limit", "limit", *req.Limit)
	select {
	case l.beat <- struct{}{}:
	default:
	}
}

// caps is the server's limit as this daemon applies it, for the heartbeat, or
// no cap until one is sent. Never nil: a server reads a heartbeat without caps
// as an agentrqd too old to take its limit.
func (l *Link) caps() *wire.SessionCaps {
	limit, sent := l.Supervisor.ServerLimit(l.Profile)
	if !sent {
		return &wire.SessionCaps{PerProfileFrom: wire.CapFromDefault}
	}
	return &wire.SessionCaps{PerProfile: limit, PerProfileFrom: wire.CapFromServer}
}

// capabilities is what the hello says this daemon can do.
func (l *Link) capabilities() []string {
	caps := []string{wire.CapabilityFork, wire.CapabilityForkCleanup, wire.CapabilityClaudeOptions, wire.CapabilityAutocompact, wire.CapabilityACPVersion, wire.CapabilityProfileSessions, wire.CapabilityCustomAgents, wire.CapabilityAcpGateway, wire.CapabilityAgentSignIn, wire.CapabilityStopResult, wire.CapabilityInterrupt, wire.CapabilityAwaitsAccept}
	if l.Restarter != nil {
		caps = append(caps, wire.CapabilityRestart)
	}
	if l.Updater != nil {
		caps = append(caps, wire.CapabilityUpdate)
	}
	if l.KeepToken != nil {
		caps = append(caps, wire.CapabilityRenewToken)
	}
	if l.KeepAccount != nil {
		caps = append(caps, wire.CapabilityAccountMoved)
	}
	return caps
}

// ErrKeptUnknown is a [Link.KeepToken] that cannot say the old token is what
// is stored.
var ErrKeptUnknown = errors.New("link: which machine token is stored is not known")

// renewToken keeps the token the server sent and connects again with it, which
// ends the old one. Sessions run on.
func (l *Link) renewToken(conn *Conn, c wire.Control) {
	var req wire.RenewToken
	if err := json.Unmarshal(c.Body, &req); err != nil || req.Token == "" || l.KeepToken == nil {
		l.Log.Warn("unreadable machine token from the server")
		return
	}
	if err := l.KeepToken(req.Token); err != nil {
		l.Log.Error("could not keep the new machine token; the old one stays", "error", err)
		// Said, so the server gives that one up and the machine's page says
		// so. Not where it may be stored after all: it has to stay good.
		if !errors.Is(err, ErrKeptUnknown) {
			_ = conn.Control(wire.Control{Op: wire.OpTokenNotKept})
		}
		return
	}
	l.Identity.Token = req.Token
	l.Log.Info("the server replaced this machine's token; connecting again with it")
	_ = conn.Close()
}

// accountID is what an account's id looks like: it goes into a header.
var accountID = regexp.MustCompile(`^[0-9A-Za-z]{1,32}$`)

// accountMoved keeps the account the machine is in now and connects again naming
// it. Its token, its sessions and its agents stay.
func (l *Link) accountMoved(conn *Conn, c wire.Control) {
	var req wire.AccountMoved
	if err := json.Unmarshal(c.Body, &req); err != nil || !accountID.MatchString(req.UserID) || l.KeepAccount == nil {
		l.Log.Warn("unreadable account from the server")
		return
	}
	if req.UserID == l.Identity.UserID {
		return
	}
	if err := l.KeepAccount(req.UserID); err != nil {
		l.Log.Error("could not keep the account this machine was moved to; asked again at the next connection", "error", err)
		return
	}
	l.Identity.UserID = req.UserID
	l.Log.Info("this machine was moved to another account; connecting again")
	_ = conn.Close()
}

// report sends an error back, correlated with whatever provoked it.
func (l *Link) report(conn *Conn, id, message string) {
	_ = conn.Control(wire.Control{
		ID:   id,
		Op:   wire.OpError,
		Body: mustJSON(map[string]string{"error": message}),
	})
}

// listAcpAgents answers a request for the gateway's agent catalogue.
//
// Always answered, even with nothing to say: an empty AcpAgentsList is a
// normal reply here, not a failure, since [supervisor.ListAcpAgents] already
// turned every failure it could hit into that same empty list.
func (l *Link) listAcpAgents(ctx context.Context, conn *Conn, c wire.Control) {
	fn := l.ListAcpAgents
	if fn == nil {
		fn = supervisor.ListAcpAgents
	}
	agents := fn(ctx, l.Profile)
	_ = conn.Control(wire.Control{
		ID:   c.ID,
		Op:   wire.OpAcpAgents,
		Body: mustJSON(wire.AcpAgentsList{Agents: agents}),
	})
}

// listAcpModels answers a request for one agent's models.
func (l *Link) listAcpModels(ctx context.Context, conn *Conn, c wire.Control) {
	var req wire.ListAcpModels
	if err := json.Unmarshal(c.Body, &req); err != nil {
		l.Log.Warn("unreadable list-models request", "error", err)
		_ = conn.Control(wire.Control{ID: c.ID, Op: wire.OpAcpModels, Body: mustJSON(wire.AcpModelsList{})})
		return
	}
	fn := l.ListAcpModels
	if fn == nil {
		fn = supervisor.ListAcpModels
	}
	list := fn(ctx, l.Profile, req.Dir, req.Agent)
	list.Agent = req.Agent
	_ = conn.Control(wire.Control{
		ID:   c.ID,
		Op:   wire.OpAcpModels,
		Body: mustJSON(list),
	})
}

// customAgents lists, saves or removes this profile's custom ACP agents, and
// answers with the list as it now stands. A change is logged here, on the
// machine whose agents it changes.
func (l *Link) customAgents(conn *Conn, c wire.Control) {
	var (
		agents []wire.CustomAgent
		err    error
	)
	switch c.Op {
	case wire.OpSaveCustomAgent:
		var a wire.CustomAgent
		if err = json.Unmarshal(c.Body, &a); err == nil {
			if agents, err = supervisor.SaveCustomAgent(l.Profile, a); err == nil {
				// The program alone: an argument may be a key.
				l.Log.Info("custom ACP agent saved", "profile", l.Profile, "agent", a.ID, "program", a.Command[0])
			}
		}
	case wire.OpRemoveCustomAgent:
		var r wire.RemoveCustomAgent
		if err = json.Unmarshal(c.Body, &r); err == nil {
			if agents, err = supervisor.RemoveCustomAgent(l.Profile, r.ID); err == nil {
				l.Log.Info("custom ACP agent removed", "profile", l.Profile, "agent", r.ID)
			}
		}
	default:
		agents, err = supervisor.CustomAgents(l.Profile)
	}
	out := wire.CustomAgentsList{Agents: agents}
	if err != nil {
		l.Log.Warn("custom ACP agents", "op", string(c.Op), "error", err)
		// Shown to a person on the machine page: the package's prefix
		// means nothing there.
		out.Error = strings.TrimPrefix(err.Error(), "supervisor: ")
		// The list as it stands, whatever was refused.
		out.Agents, _ = supervisor.CustomAgents(l.Profile)
	}
	if out.Agents == nil {
		out.Agents = []wire.CustomAgent{}
	}
	_ = conn.Control(wire.Control{ID: c.ID, Op: wire.OpCustomAgents, Body: mustJSON(out)})
}

// acpGateway reads or sets the acp-gateway this profile runs, and answers
// with the setting as it now stands. A change is logged here, on the machine
// whose program it changes.
func (l *Link) acpGateway(conn *Conn, c wire.Control) {
	var err error
	if c.Op == wire.OpSetAcpGateway {
		var r wire.SetAcpGateway
		if err = json.Unmarshal(c.Body, &r); err == nil {
			if err = supervisor.SetProfileGateway(l.Profile, r.Program); err == nil {
				l.Log.Info("acp-gateway program set", "profile", l.Profile, "program", r.Program)
			}
		}
	}
	out := wire.AcpGateway{Default: supervisor.GatewayDefault()}
	var readErr error
	out.Program, readErr = supervisor.ProfileGateway(l.Profile)
	if err == nil {
		err = readErr
	}
	if err != nil {
		l.Log.Warn("acp-gateway program", "op", string(c.Op), "error", err)
		// Shown to a person on the machine page: the package's prefix
		// means nothing there.
		out.Error = strings.TrimPrefix(err.Error(), "supervisor: ")
	}
	_ = conn.Control(wire.Control{ID: c.ID, Op: wire.OpAcpGateway, Body: mustJSON(out)})
}

// agentSignIn answers how an agent can be signed in from another device, after
// keeping or removing its key when asked to, as the save itself answers. A
// key is never logged.
func (l *Link) agentSignIn(ctx context.Context, conn *Conn, c wire.Control) {
	list, save := l.ListAgentSignIn, l.SaveAgentKey
	if list == nil {
		list = supervisor.ListAgentSignIn
	}
	if save == nil {
		save = supervisor.SaveAgentKey
	}
	var out wire.AgentSignIn
	if c.Op == wire.OpSaveAgentKey {
		var r wire.SaveAgentKey
		if err := json.Unmarshal(c.Body, &r); err != nil {
			l.report(conn, c.ID, "the key could not be read")
			return
		}
		saved, err := save(ctx, l.Profile, r)
		if err != nil {
			// Shown to a person: the package's prefix means nothing there.
			l.report(conn, c.ID, strings.TrimPrefix(err.Error(), "supervisor: "))
			return
		}
		l.Log.Info("agent key saved", "profile", l.Profile, "agent", r.Agent, "method", r.Method, "removed", r.Key == "")
		out = saved
	} else {
		var r wire.ListAgentSignIn
		if err := json.Unmarshal(c.Body, &r); err != nil {
			l.report(conn, c.ID, "the request could not be read")
			return
		}
		out = list(ctx, l.Profile, r.Agent)
	}
	_ = conn.Control(wire.Control{ID: c.ID, Op: wire.OpAgentSignIn, Body: mustJSON(out)})
}

// resizeScreen matches a session's screen to its new window; see
// [stream.Pump.Resize]. Only the profile's own sessions, as for the pty, and a
// malformed resize is left to the supervisor to report.
func (l *Link) resizeScreen(f wire.Frame) {
	if !l.Supervisor.Owns(l.Profile, f.SessionID) {
		return
	}
	var r wire.Resize
	if err := json.Unmarshal(f.Payload, &r); err != nil {
		return
	}
	p, ok := l.streams.get(f.SessionID)
	if !ok {
		return
	}
	if err := p.Resize(int(r.Cols), int(r.Rows)); err != nil {
		l.Log.Warn("could not repaint a resized terminal", "session", f.SessionID, "error", err)
	}
}

func (l *Link) attach(c wire.Control) {
	var req wire.KillSession // the attach payload is just a session id
	if err := json.Unmarshal(c.Body, &req); err != nil {
		l.Log.Warn("unreadable attach", "error", err)
		return
	}
	p, ok := l.streams.get(req.SessionID)
	if !ok {
		// A viewer attached to a session that has already gone. Not an error
		// worth shouting about: the backend will learn it ended from the state
		// report that is already on its way.
		l.Log.Debug("attach for a session with no stream", "session", req.SessionID)
		return
	}
	// Logged on the machine, not only on the server. Somebody at this keyboard
	// must be able to find out that a terminal here is being watched, without
	// having to ask the account that is watching it — which is the whole point
	// of a local record. The keystrokes are not logged: those carry secrets,
	// and the fact of the attach is what belongs in the record.
	if c.Op == wire.OpDetach {
		p.Detach()
		l.Log.Info("a viewer stopped watching a terminal on this machine", "session", req.SessionID)
		l.viewers.leave(req.SessionID)
		return
	}
	l.Log.Warn("a viewer is watching a terminal on this machine", "session", req.SessionID)
	l.viewers.join(req.SessionID)
	if err := p.Attach(); err != nil {
		l.Log.Warn("could not send the screen to a new viewer", "session", req.SessionID, "error", err)
	}
}

func (l *Link) start(ctx context.Context, conn *Conn, c wire.Control) {
	var req wire.StartSession
	if err := json.Unmarshal(c.Body, &req); err != nil {
		l.Log.Warn("unreadable start request", "error", err)
		return
	}
	if req.Fork == nil && supervisor.Kind(req.Kind) == supervisor.KindClaudeCode {
		l.launch(ctx, conn, c, req, nil)
		return
	}
	// Its own goroutine: a fork's first launch makes its folder, a gateway's
	// asks Node its version, and every session on the machine rides this
	// socket. The next frame may be this session's stop, so it is read only
	// once the session is there to be stopped, or was refused.
	held := make(chan struct{})
	reserved := sync.OnceFunc(func() { close(held) })
	go func() {
		defer reserved()
		l.launch(ctx, conn, c, req, reserved)
	}()
	<-held
}

// launch starts a session; reserved, when given, is called once it is held.
func (l *Link) launch(ctx context.Context, conn *Conn, c wire.Control, req wire.StartSession, reserved func()) {
	// Wrapped so the reason a start was refused can be logged here as well as
	// sent. The supervisor reports it and then returns nil, which is right for
	// the connection and useless to the person at the machine.
	if supervisor.Kind(req.Kind) == supervisor.KindACPLogin {
		l.streams.signIn(req.SessionID)
	}
	rep := &capturingReporter{to: conn, reserved: reserved}
	var once sync.Once
	rep.beforeRunning = func() { once.Do(func() { rep.lastWords = l.stream(conn, req) }) }
	if req.Fork != nil {
		// Streamed from the start: making a fork's folder can take minutes,
		// and a viewer let in while it is "starting" watches the checkout
		// rather than a blank terminal.
		cols, rows := terminalSize(req)
		if p, ok := l.streams.openNew(req.SessionID, cols, rows, conn); ok {
			rep.progress = &terminalProgress{pump: p, log: l.Log}
		}
	}
	err := l.Supervisor.Handle(ctx, l.Profile, c, rep)
	if _, getErr := l.Supervisor.Get(req.SessionID); getErr != nil && rep.progress != nil {
		l.streams.remove(req.SessionID)
	}
	if err != nil {
		l.Log.Warn("start failed", "session", req.SessionID, "error", err)
		return
	}

	// Only a session that actually started has a terminal to read.
	//
	// A refusal has already been reported to the backend by the supervisor,
	// which returns nil for it — closing the socket over one bad launch would
	// take every other session on this machine with it. But the person
	// standing at this machine can see the log and not the control panel, so
	// it is said here too. Without this, a start that fails is completely
	// silent on the machine it failed on.
	if _, err := l.Supervisor.Get(req.SessionID); err != nil {
		l.Log.Warn("a session was refused and never started",
			"session", req.SessionID, "kind", req.Kind, "dir", req.Dir,
			"reason", rep.reason())
	}
}

// stream starts reading a session's terminal, once it is running, and returns
// the last line the agent printed: what the terminal last showed once it has
// been read to its end, or after lastWordsWait. Nil when there is no terminal.
func (l *Link) stream(conn *Conn, req wire.StartSession) func() string {
	sess, err := l.Supervisor.Get(req.SessionID)
	if err != nil {
		return nil
	}
	tty := sess.PTY()
	pump, isOpen := l.streams.get(req.SessionID)
	if tty == nil {
		l.Log.Warn("a session started without a terminal", "session", req.SessionID)
		if isOpen {
			l.streams.remove(req.SessionID)
		}
		return nil
	}
	var read <-chan struct{}
	if isOpen {
		// Its notices are on the screen already, put there as they happened.
		read = l.streams.run(req.SessionID, pump, tty)
	} else {
		cols, rows := terminalSize(req)
		pump = l.streams.open(req.SessionID, cols, rows, conn)
		read = l.streams.run(req.SessionID, pump, tty)
		announce(pump, sess.Notices(), l.Log)
	}
	go l.trustForkFolder(sess, pump.Screen, devChannelWait)
	go l.confirmDevChannel(sess, pump.Screen, devChannelWait)
	return func() string {
		select {
		case <-read:
		case <-time.After(lastWordsWait):
		}
		line := pump.Screen.LastLine()
		if strings.HasPrefix(line, noticePrefix) {
			return "" // the agent printed nothing of its own
		}
		return line
	}
}

// lastWordsWait bounds how long an exit report waits for the terminal to be
// read to its end: a child that inherited it can hold it open indefinitely.
var lastWordsWait = time.Second

// terminalSize is the size a session's screen is made at.
func terminalSize(req wire.StartSession) (cols, rows uint16) {
	if req.Cols == 0 || req.Rows == 0 {
		// A terminal with no size renders as one column, which looks like the
		// agent is broken rather than like nobody said how big the window is.
		return 80, 24
	}
	return req.Cols, req.Rows
}

// terminalProgress shows a launch in its terminal before the agent runs.
type terminalProgress struct {
	pump *stream.Pump
	log  *slog.Logger
}

func (t *terminalProgress) Notice(text string) { announce(t.pump, []string{text}, t.log) }

// Write feeds what git prints into the screen. Never an error: a terminal
// that cannot be drawn must not fail the checkout it is drawing.
func (t *terminalProgress) Write(b []byte) (int, error) {
	// git ends a line with a bare \n, which in a terminal leaves the next one
	// indented; its progress redraws with a bare \r, which is kept.
	if err := t.pump.Feed(bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))); err != nil {
		t.log.Warn("could not put a launch's progress in the terminal", "error", err)
	}
	return len(b), nil
}

// noticePrefix starts every line [announce] puts in a terminal.
const noticePrefix = "agentrqd: "

// announce puts a launch's notices at the top of its terminal.
//
// Fed into the stream rather than written to the terminal: writing to the
// pseudo-terminal would be typing at the agent, and an agent that reads
// "your .mcp.json already had an entry" as input is an agent that may go and
// do something about it. Feeding it reaches the screen and everyone watching,
// and the process never sees a byte of it.
//
// It goes in before the agent has printed anything, so it is the first line of
// the scrollback for whoever opens the terminal later rather than something
// they have to scroll back to find.
func announce(p *stream.Pump, notices []string, log *slog.Logger) {
	for _, n := range notices {
		// Yellow, then reset. CRLF because this is a terminal, and a bare
		// newline leaves the next line indented to wherever this one ended.
		if err := p.Feed([]byte("\x1b[33m" + noticePrefix + n + "\x1b[0m\r\n")); err != nil {
			log.Warn("could not put a launch notice in the terminal", "error", err)
		}
	}
}
