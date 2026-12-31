// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// ── a backend, close enough to the real one to be worth testing against ──────

type fakeBackend struct {
	// answer is added to the answer that connects a daemon.
	answer http.Header

	srv *httptest.Server

	mu       sync.Mutex
	got      []wire.Frame
	headers  http.Header
	conns    int
	sockets  []*websocket.Conn
	rejectAt int // reject this many connections before accepting
}

func newBackend(t *testing.T) *fakeBackend {
	t.Helper()
	b := &fakeBackend{}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.headers = r.Header.Clone()
		b.conns++
		reject := b.conns <= b.rejectAt
		b.mu.Unlock()
		if reject {
			http.Error(w, "not yet", http.StatusServiceUnavailable)
			return
		}

		ws, err := up.Upgrade(w, r, b.answer)
		if err != nil {
			return
		}
		b.mu.Lock()
		b.sockets = append(b.sockets, ws)
		b.mu.Unlock()

		for {
			typ, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if typ != websocket.BinaryMessage {
				continue
			}
			f, err := wire.Decode(data)
			if err != nil {
				return
			}
			b.mu.Lock()
			b.got = append(b.got, f)
			b.mu.Unlock()
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *fakeBackend) url() string {
	return "ws" + strings.TrimPrefix(b.srv.URL, "http") + Path
}

func (b *fakeBackend) frames() []wire.Frame {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]wire.Frame(nil), b.got...)
}

func (b *fakeBackend) controls(t *testing.T, op wire.Op) []wire.Control {
	t.Helper()
	var out []wire.Control
	for _, f := range b.frames() {
		if f.Type != wire.TypeControl {
			continue
		}
		c, err := wire.ParseControl(f)
		if err == nil && c.Op == op {
			out = append(out, c)
		}
	}
	return out
}

// send pushes a frame from the backend to the daemon.
func (b *fakeBackend) send(t *testing.T, f wire.Frame) {
	t.Helper()
	encoded, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.sockets) == 0 {
		t.Fatal("nothing is connected")
	}
	if err := b.sockets[len(b.sockets)-1].WriteMessage(websocket.BinaryMessage, encoded); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// dropSocket closes the connection from the server's side, which is what a
// backend restart or a network blink looks like to the daemon.
func (b *fakeBackend) dropSocket(t *testing.T) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.sockets) == 0 {
		t.Fatal("nothing is connected")
	}
	_ = b.sockets[len(b.sockets)-1].Close()
}

func (b *fakeBackend) connections() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conns
}

// ── a pseudo-terminal that is a pipe ─────────────────────────────────────────

type fakeTTY struct {
	out   *io.PipeReader
	outW  *io.PipeWriter
	mu    sync.Mutex
	wrote []byte
	cols  uint16
	rows  uint16
	done  chan struct{}
	// refused is what every signal to it answers, when set.
	refused error
	// broken is what every write answers, when set.
	broken error
	// held, when set, keeps every write waiting until it is closed, as a
	// terminal nobody reads does once it is full.
	held   chan struct{}
	code   int
	closed bool
}

func newTTY() *fakeTTY {
	r, w := io.Pipe()
	return &fakeTTY{out: r, outW: w, done: make(chan struct{})}
}

func (f *fakeTTY) Read(p []byte) (int, error) { return f.out.Read(p) }

func (f *fakeTTY) Write(p []byte) (int, error) {
	f.mu.Lock()
	held := f.held
	f.mu.Unlock()
	if held != nil {
		<-held
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken != nil {
		return 0, f.broken
	}
	f.wrote = append(f.wrote, p...)
	return len(p), nil
}

// breakWrites makes every write from here on fail.
func (f *fakeTTY) breakWrites(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken = err
}

func (f *fakeTTY) holdWrites(until chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = until
}

func (f *fakeTTY) written() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.wrote...)
}

func (f *fakeTTY) Resize(cols, rows uint16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cols, f.rows = cols, rows
	return nil
}

func (f *fakeTTY) size() (uint16, uint16) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cols, f.rows
}

func (f *fakeTTY) Wait() (int, error) {
	<-f.done
	return f.code, nil
}

func (f *fakeTTY) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	f.mu.Unlock()
	_ = f.outW.Close()
	close(f.done)
	return nil
}

func (f *fakeTTY) Kill() error { return f.Close() }

func (f *fakeTTY) Terminate(bool) error {
	f.mu.Lock()
	refused := f.refused
	f.mu.Unlock()
	if refused != nil {
		return refused
	}
	return f.Close()
}

// ── the harness ──────────────────────────────────────────────────────────────

type harness struct {
	backend *fakeBackend
	link    *Link
	sup     *supervisor.Supervisor
	tty     *fakeTTY
	cancel  context.CancelFunc
}

// start connects a link to b; each option configures it before it runs.
func start(t *testing.T, b *fakeBackend, options ...func(*Link)) *harness {
	t.Helper()
	tty := newTTY()
	sup := supervisor.New(starter(tty))

	l := New("work", b.url(), Identity{MachineID: "m1", UserID: "u1", Token: "tkn", Version: "test"},
		realDialer{}, sup, slog.New(slog.NewTextHandler(io.Discard, nil)))
	l.Rand = func() float64 { return 0 }
	for _, option := range options {
		option(l)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = l.Run(ctx) }()

	h := &harness{backend: b, link: l, sup: sup, tty: tty, cancel: cancel}
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "the daemon never said hello")
	return h
}

// starter stands in for pty.Start, and checks the working directory the way it
// does — a fake that accepted any path would make the refusal test pass
// without the refusal ever happening.
func starter(tty *fakeTTY) supervisor.Starter {
	return func(_ context.Context, spec pty.Spec) (pty.Session, error) {
		if spec.Dir == "" {
			return nil, pty.ErrNoDir
		}
		if _, err := os.Stat(spec.Dir); err != nil {
			return nil, fmt.Errorf("%w: %s", pty.ErrDirMissing, spec.Dir)
		}
		return tty, nil
	}
}

type realDialer struct{}

func (realDialer) Dial(url string, h http.Header) (*websocket.Conn, *http.Response, error) {
	return websocket.DefaultDialer.Dial(url, h)
}

func waitFor(t *testing.T, ok func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal(msg)
}

// started reports whether session id is past starting. A session is listed
// as soon as its slot is taken, before its folder's files are written, and a
// test that ends in that window has its temp folder removed under the write:
// on Windows that fails the test with "The directory is not empty".
func started(h *harness, id uint64) bool {
	sess, err := h.sup.Get(id)
	if err != nil {
		return false
	}
	state, _, _ := sess.State()
	return state != supervisor.StateStarting
}

func controlFrame(t *testing.T, op wire.Op, body any) wire.Frame {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.ControlFrame(wire.Control{Op: op, Body: b})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// ── the tests ────────────────────────────────────────────────────────────────

// The one that matters: a keystroke from the backend reaches the terminal, and
// the terminal's output reaches the backend, over a real socket.
func TestAKeystrokeReachesTheTerminalAndOutputComesBack(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	dir := t.TempDir()
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: dir, Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionState) {
			var st wire.SessionState
			_ = json.Unmarshal(c.Body, &st)
			if st.State == "running" {
				return true
			}
		}
		return false
	}, "the session never reported running")

	// A viewer attaches, which is what starts the output flowing.
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))

	// Esc, then a key. Byte-identical or nothing.
	keys := []byte{0x1b, 'b', '\r'}
	f, err := wire.SessionFrame(wire.TypeInput, 7, keys)
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	waitFor(t, func() bool { return len(h.tty.written()) == len(keys) }, "the keystrokes never reached the terminal")
	if got := h.tty.written(); string(got) != string(keys) {
		t.Errorf("the terminal got %#v, want %#v", got, keys)
	}

	// And output makes the return trip.
	if _, err := h.tty.outW.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		for _, fr := range b.frames() {
			if fr.Type == wire.TypeOutput && strings.Contains(string(fr.Payload), "hello") {
				return true
			}
		}
		return false
	}, "the terminal's output never reached the backend")
}

// Resize travels the same path and lands on the pseudo-terminal.
func TestResizeReachesTheTerminal(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	body, err := json.Marshal(wire.Resize{Cols: 132, Rows: 43})
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.SessionFrame(wire.TypeResize, 7, body)
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	waitFor(t, func() bool { c, r := h.tty.size(); return c == 132 && r == 43 }, "the terminal was never resized")
}

// The hello says what this daemon is running and what it is supervising, so a
// backend that restarted can correct rows it believes are alive.
func TestHelloDescribesTheMachine(t *testing.T) {
	b := newBackend(t)
	start(t, b)

	var hello wire.Hello
	if err := json.Unmarshal(b.controls(t, wire.OpHello)[0].Body, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Version != "test" {
		t.Errorf("version = %q", hello.Version)
	}
	if hello.OS == "" || hello.Arch == "" {
		t.Errorf("hello did not say what platform this is: %+v", hello)
	}
	if len(hello.Sessions) != 0 {
		t.Errorf("a fresh daemon claimed sessions: %v", hello.Sessions)
	}
	// The backend refuses to launch a fork on a daemon that does not say this.
	if !slices.Contains(hello.Capabilities, wire.CapabilityFork) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityFork)
	}
	// Nor a Claude Code launch that names a model or an effort.
	if !slices.Contains(hello.Capabilities, wire.CapabilityClaudeOptions) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityClaudeOptions)
	}
	// Nor one that names an auto-compact window.
	if !slices.Contains(hello.Capabilities, wire.CapabilityAutocompact) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityAutocompact)
	}
	// Nor a gateway in native ACP mode.
	if !slices.Contains(hello.Capabilities, wire.CapabilityACPVersion) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityACPVersion)
	}
	// Nor one whose sessions are only this profile's.
	if !slices.Contains(hello.Capabilities, wire.CapabilityStopResult) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityStopResult)
	}
	if !slices.Contains(hello.Capabilities, wire.CapabilityProfileSessions) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityProfileSessions)
	}
}

// Who the daemon claims to be travels on the upgrade request.
func TestTheClaimIsSentOnConnect(t *testing.T) {
	b := newBackend(t)
	start(t, b)

	b.mu.Lock()
	defer b.mu.Unlock()
	if got := b.headers.Get("Authorization"); got != "Bearer tkn" {
		t.Errorf("Authorization = %q", got)
	}
	if got := b.headers.Get("X-AgentRQ-Machine-Id"); got != "m1" {
		t.Errorf("machine header = %q", got)
	}
	if got := b.headers.Get("X-AgentRQ-User-Id"); got != "u1" {
		t.Errorf("user header = %q", got)
	}
}

// A daemon that stopped when the server restarted would need somebody to walk
// over to that machine, which is the thing this exists to avoid.
func TestItReconnects(t *testing.T) {
	b := newBackend(t)
	b.rejectAt = 2 // refuse the first two attempts

	tty := newTTY()
	sup := supervisor.New(starter(tty))
	l := New("work", b.url(), Identity{Token: "tkn", Version: "test"}, realDialer{}, sup,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	// No jitter, so the retries are the fixed half of the window and this test
	// waits for the loop rather than for a random number.
	l.Rand = func() float64 { return 0 }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = l.Run(ctx) }()

	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "it never got through")
	if b.connections() < 3 {
		t.Errorf("connected after %d attempts, want at least 3", b.connections())
	}
}

// Nothing the backend can send should cost the connection: every other session
// on this machine is on it.
func TestBadMessagesDoNotDropTheConnection(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	before := b.connections()

	b.send(t, wire.Frame{Type: wire.TypeControl, Payload: []byte("{not json")})
	b.send(t, controlFrame(t, "somethingNewer", map[string]string{}))
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 999}))
	inputToNowhere, err := wire.SessionFrame(wire.TypeInput, 999, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, inputToNowhere)

	// Still the same connection, and still able to do the ordinary thing.
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the connection did not survive")
	if b.connections() != before {
		t.Errorf("the connection was dropped and remade (%d → %d)", before, b.connections())
	}
}

// A refused start is reported, not swallowed: a row left in "starting" blocks
// the workspace's next launch forever.
func TestARefusedStartIsReported(t *testing.T) {
	b := newBackend(t)
	start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: "/definitely/not/a/directory", Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))

	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionState) {
			var st wire.SessionState
			_ = json.Unmarshal(c.Body, &st)
			if st.State == "failed" && strings.Contains(st.Error, "/definitely/not/a/directory") {
				return true
			}
		}
		return false
	}, "the refusal never reached the backend, or did not name the path")
}

// The one-shot acp-gateway lookups shell out and can take tens of seconds on
// a cold npx cache, so they run on their own goroutine — this proves it: an
// unrelated control message sent while one is still blocked must still be
// answered, or every session on the machine would wait behind one autocomplete
// request.
func TestListAcpAgentsDoesNotBlockTheSocket(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	release := make(chan struct{})
	h.link.ListAcpAgents = func(_ context.Context, profile string) []wire.AcpAgent {
		<-release
		if profile != "work" {
			return nil
		}
		return []wire.AcpAgent{{ID: "codex-acp", Name: "Codex", Runtimes: []string{"npx"}}}
	}

	f, err := wire.ControlFrame(wire.Control{ID: "req-1", Op: wire.OpListAcpAgents})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	// killSession always answers, even for a session that does not exist —
	// which is what makes it a good probe here: it must come back while the
	// lookup above is still blocked on release.
	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 999}))
	waitFor(t, func() bool { return len(b.controls(t, wire.OpSessionState)) > 0 },
		"an unrelated control message was stuck behind the acp-gateway lookup")

	close(release)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpAcpAgents)) > 0 }, "no reply to listAcpAgents")

	replies := b.controls(t, wire.OpAcpAgents)
	if replies[0].ID != "req-1" {
		t.Errorf("reply id = %q, want %q", replies[0].ID, "req-1")
	}
	var got wire.AcpAgentsList
	if err := json.Unmarshal(replies[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Agents) != 1 || got.Agents[0].ID != "codex-acp" {
		t.Errorf("agents = %+v", got.Agents)
	}
}

// Deleting a fork's folder runs git and removes a whole tree, so it runs on
// its own goroutine: a control message sent while one is still going must
// still be answered, or every terminal on the machine would freeze behind it.
func TestRemoveForkDirDoesNotBlockTheSocket(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	release := make(chan struct{})
	removed := make(chan string, 1)
	h.sup.Home = t.TempDir()
	h.sup.RemoveDir = func(_, forkID string) error {
		<-release
		removed <- forkID
		return errors.New("fork folder already removed")
	}
	b.send(t, controlFrame(t, wire.OpRemoveForkDir, wire.RemoveForkDir{ForkID: "f1"}))

	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 999}))
	waitFor(t, func() bool { return len(b.controls(t, wire.OpSessionState)) > 0 },
		"an unrelated control message was stuck behind the folder removal")

	close(release)
	select {
	case id := <-removed:
		if id != "f1" {
			t.Errorf("removed fork %q, want f1", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the folder removal never ran")
	}
}

// A fork's first launch makes its folder, which can mean copying a whole
// project, so it runs on its own goroutine: a control message sent while the
// folder is being made must still be answered.
func TestAForkLaunchDoesNotBlockTheSocket(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	made := t.TempDir()
	release := make(chan struct{})
	h.sup.Home = t.TempDir()
	h.sup.PrepareDir = func(context.Context, string, string, string, supervisor.Progress) (string, error) {
		<-release
		return made, nil
	}
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
		Fork: &wire.ForkSpec{ID: "0jUM5wEc1Hl", From: t.TempDir()},
	}))

	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 999}))
	waitFor(t, func() bool { return len(b.controls(t, wire.OpSessionState)) > 0 },
		"an unrelated control message was stuck behind the fork's folder")

	close(release)
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionState) {
			var st wire.SessionState
			_ = json.Unmarshal(c.Body, &st)
			if st.SessionID == 7 && st.State == "running" {
				_, ok := h.link.streams.get(7)
				return ok
			}
		}
		return false
	}, "the fork never reported running with its terminal streaming")
}

// Asking Node its version can take seconds, so a gateway's launch leaves the
// socket free meanwhile, and a stop sent right behind the start still finds it.
func TestAGatewayLaunchDoesNotBlockTheSocketAndCanBeStopped(t *testing.T) {
	was := supervisor.GatewayNodeVersion
	t.Cleanup(func() { supervisor.GatewayNodeVersion = was })
	asked := make(chan struct{})
	supervisor.GatewayNodeVersion = func(ctx context.Context, _ string, _ []string) ([]byte, error) {
		close(asked)
		<-ctx.Done() // only the stop ends it
		return nil, ctx.Err()
	}
	b := newBackend(t)
	h := start(t, b)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Model: "m", Agent: "a", Dir: t.TempDir(),
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool { return len(b.controls(t, wire.OpSessionState)) > 0 },
		"the stop was stuck behind the launch it was for")
	waitFor(t, func() bool { return !h.sup.Owns("work", 7) && h.sup.Count() == 0 },
		"the stopped launch kept its session")
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("Node was never asked, so nothing was slow")
	}
}

// The terminal's stream exists before "running" goes out: the backend lets a
// viewer attach when it hears it, and an attach that finds no stream is
// dropped, leaving a blank terminal.
func TestTheStreamIsThereBeforeRunningIsReported(t *testing.T) {
	var streaming bool
	rep := &capturingReporter{to: reporterFunc(func(st wire.SessionState) error {
		if st.State == "running" && !streaming {
			t.Error("running was reported before the stream existed")
		}
		return nil
	})}
	calls := 0
	rep.beforeRunning = func() { streaming = true; calls++ }
	for _, st := range []string{"starting", "running", "exited"} {
		if err := rep.ReportSessionState(wire.SessionState{SessionID: 7, State: st}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("beforeRunning ran %d times, want once", calls)
	}
}

type reporterFunc func(wire.SessionState) error

func (f reporterFunc) ReportSessionState(st wire.SessionState) error { return f(st) }

// The models lookup carries the agent and the workspace directory both ways —
// the daemon needs both to ask, and the reply names which agent it answered
// for, since a client can have more than one outstanding.
func TestListAcpModelsRepliesWithTheAgentAndModels(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	var gotProfile, gotDir, gotAgent string
	h.link.ListAcpModels = func(_ context.Context, profile, dir, agent string) wire.AcpModelsList {
		gotProfile, gotDir, gotAgent = profile, dir, agent
		return wire.AcpModelsList{Models: []wire.AcpModel{{ID: "gpt-5.5", Name: "5.5", Current: true}},
			Modes: []wire.AcpMode{{ID: "plan", Name: "Plan"}}, CurrentMode: "plan"}
	}

	f, err := wire.ControlFrame(wire.Control{
		ID: "req-2", Op: wire.OpListAcpModels,
		Body: mustJSON(wire.ListAcpModels{Agent: "codex-acp", Dir: "/work/ws"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	waitFor(t, func() bool { return len(b.controls(t, wire.OpAcpModels)) > 0 }, "no reply to listAcpModels")

	if gotProfile != "work" || gotDir != "/work/ws" || gotAgent != "codex-acp" {
		t.Errorf("ListAcpModels called with profile=%q dir=%q agent=%q", gotProfile, gotDir, gotAgent)
	}
	replies := b.controls(t, wire.OpAcpModels)
	if replies[0].ID != "req-2" {
		t.Errorf("reply id = %q, want %q", replies[0].ID, "req-2")
	}
	var got wire.AcpModelsList
	if err := json.Unmarshal(replies[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Agent != "codex-acp" || len(got.Models) != 1 || got.Models[0].ID != "gpt-5.5" || len(got.Modes) != 1 || got.CurrentMode != "plan" {
		t.Errorf("AcpModelsList = %+v", got)
	}
}

// An unreadable request must still be answered — a caller waiting on the
// correlated reply must not wait out its whole timeout for what was, on this
// end, an instant decode failure.
func TestListAcpModelsAnswersAnUnreadableRequest(t *testing.T) {
	b := newBackend(t)
	start(t, b)

	// Valid JSON, wrong shape: a string where the request wants an object —
	// the envelope must still marshal, only the daemon's decode of the body
	// should fail.
	f, err := wire.ControlFrame(wire.Control{ID: "req-3", Op: wire.OpListAcpModels, Body: []byte(`"not the right shape"`)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	waitFor(t, func() bool { return len(b.controls(t, wire.OpAcpModels)) > 0 }, "no reply to an unreadable listAcpModels")
	if got := b.controls(t, wire.OpAcpModels)[0].ID; got != "req-3" {
		t.Errorf("reply id = %q, want %q", got, "req-3")
	}
}

// A full send queue is backpressure, not a wait: blocking here would stall the
// terminal read loop, and a slow network would become a slow machine.
func TestAFullQueueIsBackpressure(t *testing.T) {
	c := &Conn{out: make(chan []byte, 1), done: make(chan struct{})}
	f, err := wire.SessionFrame(wire.TypeOutput, 1, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(f); err != nil {
		t.Fatalf("the first send failed: %v", err)
	}
	if err := c.Send(f); !errors.Is(err, stream.ErrBackpressure) {
		t.Errorf("a full queue returned %v, want backpressure", err)
	}
}

// Detaching stops the output without stopping the session: the screen keeps
// being fed, or the next viewer sees whatever was there when the last one left.
func TestDetachStopsTheOutputButNotTheSession(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	if _, err := h.tty.outW.Write([]byte("while watching")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return outputContains(b, "while watching") }, "output never arrived")

	b.send(t, controlFrame(t, wire.OpDetach, wire.KillSession{SessionID: 7}))
	// Given time to land before writing, so this tests the detach rather than
	// racing it.
	time.Sleep(50 * time.Millisecond)
	if _, err := h.tty.outW.Write([]byte("after leaving")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if outputContains(b, "after leaving") {
		t.Error("output was sent to a session nobody is watching")
	}

	// And the session is still alive, which is the half that matters.
	if state, _, _ := mustSession(t, h).State(); state != "running" {
		t.Errorf("the session is %q after a detach", state)
	}
}

func mustSession(t *testing.T, h *harness) *supervisor.Session {
	t.Helper()
	sess, err := h.sup.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func outputContains(b *fakeBackend, want string) bool {
	for _, f := range b.frames() {
		if (f.Type == wire.TypeOutput || f.Type == wire.TypeReplay) && strings.Contains(string(f.Payload), want) {
			return true
		}
	}
	return false
}

// A text frame is a peer that has misunderstood the protocol, and continuing
// would mean guessing what it meant.
func TestANonBinaryFrameEndsTheConnection(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	before := b.connections()

	b.mu.Lock()
	ws := b.sockets[len(b.sockets)-1]
	b.mu.Unlock()
	if err := ws.WriteMessage(websocket.TextMessage, []byte("hello?")); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return b.connections() > before }, "the daemon kept a connection it could not parse")
}

// A dial refused with a status says something a person can act on — "disabled"
// and "the server is down" are different problems.
func TestARefusedDialNamesTheStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "machine disabled", http.StatusForbidden)
	}))
	defer srv.Close()

	l := New("work", "ws"+strings.TrimPrefix(srv.URL, "http")+Path, Identity{Token: "t"},
		realDialer{}, supervisor.New(starter(newTTY())), slog.New(slog.NewTextHandler(io.Discard, nil)))

	err := l.once(context.Background())
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("a refused dial reported %v, want the status in it", err)
	}
}

// A connection that has gone takes no more frames, rather than blocking a
// caller on a queue nobody is draining.
func TestSendingOnAClosedConnectionFails(t *testing.T) {
	c := &Conn{out: make(chan []byte, 1), done: make(chan struct{})}
	close(c.done)

	f, err := wire.SessionFrame(wire.TypeOutput, 1, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(f); err == nil {
		t.Error("a closed connection accepted a frame")
	}
	if err := c.Control(wire.Control{Op: wire.OpHeartbeat}); err == nil {
		t.Error("a closed connection accepted a control message")
	}
}

// A malformed frame is a protocol the daemon cannot follow, so the connection
// ends and the backoff loop makes a fresh one.
func TestAnUndecodableFrameEndsTheConnection(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	before := b.connections()

	b.mu.Lock()
	ws := b.sockets[len(b.sockets)-1]
	b.mu.Unlock()
	// Shorter than a header: nothing that could be a frame.
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte{0x01, 0x02}); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return b.connections() > before }, "the daemon kept a connection carrying frames it cannot read")
}

// An empty heartbeat would land on the machine's row as a snapshot of zero
// memory and an idle CPU, which is a confident lie where "we have not heard
// yet" is the truth. Liveness comes from the connection's ping, not from this.
func TestNoHeartbeatUntilThereIsSomethingToSay(t *testing.T) {
	b := newBackend(t)

	measured := false
	sup := supervisor.New(starter(newTTY()))
	l := New("work", b.url(), Identity{Token: "tkn", Version: "test"}, realDialer{}, sup,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	l.HeartbeatEvery = 20 * time.Millisecond
	l.Metrics = func() (wire.Heartbeat, bool) {
		if !measured {
			return wire.Heartbeat{}, false
		}
		return wire.Heartbeat{MemTotal: 16 << 30, CPUPercent: 4.4}, true
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = l.Run(ctx) }()
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "never connected")

	time.Sleep(100 * time.Millisecond)
	if n := len(b.controls(t, wire.OpHeartbeat)); n != 0 {
		t.Fatalf("sent %d heartbeats before measuring anything", n)
	}

	measured = true
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHeartbeat)) > 0 }, "never reported once it had")

	var hb wire.Heartbeat
	if err := json.Unmarshal(b.controls(t, wire.OpHeartbeat)[0].Body, &hb); err != nil {
		t.Fatal(err)
	}
	if hb.MemTotal != 16<<30 || hb.CPUPercent != 4.4 {
		t.Errorf("heartbeat = %+v", hb)
	}
}

// The heartbeat also carries what this daemon is supervising, which is how a
// backend that restarted corrects rows it believes are running.
func TestTheHeartbeatSaysWhatIsRunning(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	h.link.HeartbeatEvery = 20 * time.Millisecond
	h.link.Metrics = func() (wire.Heartbeat, bool) { return wire.Heartbeat{MemTotal: 1}, true }

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	// The link was started before Metrics was set, so a new connection is the
	// simplest way to get a heartbeat loop that reports.
	b.mu.Lock()
	ws := b.sockets[len(b.sockets)-1]
	b.mu.Unlock()
	_ = ws.Close()

	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpHeartbeat) {
			var hb wire.Heartbeat
			_ = json.Unmarshal(c.Body, &hb)
			if len(hb.Sessions) == 1 && hb.Sessions[0] == 7 &&
				len(hb.Activity) == 1 && hb.Activity[0].SessionID == 7 {
				return true
			}
		}
		return false
	}, "no heartbeat named the running session and its activity")
}

// A session the supervisor still lists may have no stream, like one restored
// after an update that has not started yet: it has no activity to report.
func TestActivityIsOnlyForSessionsWithAStream(t *testing.T) {
	s := newStreams()
	s.open(7, 80, 24, nil)
	defer s.remove(7)

	got := s.activity([]uint64{7, 8})
	if len(got) != 1 || got[0].SessionID != 7 {
		t.Fatalf("activity() = %+v, want only session 7", got)
	}
}

// A daemon that reconnects has to bring its terminals with it.
//
// The sessions keep running across the gap — that is the whole point of
// reconnecting — but their output was going to a socket that has gone. Without
// the pumps being moved onto the new one, the agent carries on working and its
// terminal is silent for ever, which reads as a hung agent rather than as a
// daemon that lost its connection for a second.
func TestTheTerminalsSurviveAReconnect(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
		Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	if _, err := h.tty.outW.Write([]byte("before the gap")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return outputContains(b, "before the gap") }, "output never arrived")

	b.dropSocket(t)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) >= 2 }, "the daemon never reconnected")

	if state, _, _ := mustSession(t, h).State(); state != "running" {
		t.Fatalf("the session is %q after a reconnect, want running", state)
	}
	if _, err := h.tty.outW.Write([]byte("after the gap")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return outputContains(b, "after the gap") },
		"the terminal went silent after the daemon reconnected")
}

// A launch that replaced a folder's MCP entry has to say so where the
// person can see it. The daemon's log is on the machine; they are in a
// browser, so it goes into the terminal.
func TestAReplacedEntryIsAnnouncedInTheTerminal(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	// A folder somebody has already configured, pointing somewhere else.
	dir := t.TempDir()
	theirs := `{"mcpServers":{"agentrq-workspace":{"type":"http","url":"https://their-own.example/mcp"}}}`
	if err := os.WriteFile(filepath.Join(dir, supervisor.MCPConfigName), []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "claude-code", Dir: dir, Workspace: "Ops",
		ServerName: "agentrq-workspace", MCPURL: "https://agentrq.example/mcp/ws?token=test",
		Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	// Attaching is what starts the output flowing, and the notice is in the
	// screen that gets replayed rather than lost before anyone looked.
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool {
		return outputContains(b, "named agentrq-workspace for another workspace or server")
	}, "the replaced entry was never announced in the terminal")

	// And the agent's own process must not have been typed at: a line an
	// agent reads as input is a line it might act on.
	if len(h.tty.written()) != 0 {
		t.Errorf("the notice reached the terminal's input: %q", h.tty.written())
	}
	// Nor may it carry the credential that is in the URL.
	if outputContains(b, "token=") {
		t.Error("a notice carried a token into the terminal")
	}
}

// The terminal opens on the command the agent was started with, so the person
// watching knows what is running and where.
func TestALaunchShowsItsCommandInTheTerminal(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Agent: "a", Model: "m",
		ServerName: "agentrq-workspace", MCPURL: "https://agentrq.example/mcp/ws?token=test",
		Cols: 200, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool {
		return outputContains(b, "&& npx -y @agentrq/acp-gateway@latest --agent a --model m")
	}, "the command was never shown in the terminal")
	if len(h.tty.written()) != 0 {
		t.Errorf("the command reached the terminal's input: %q", h.tty.written())
	}
}

// A launch that names ACP v1 keeps it for the session, and starts the gateway
// with no flag: v1 is its only mode.
func TestAnACPV1LaunchStartsTheGateway(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Agent: "a", ACPVersion: "1",
		ServerName: "agentrq-workspace", MCPURL: "https://agentrq.example/mcp/ws?token=test",
		// Wide enough that the line does not wrap under a long temp folder
		// (macOS and Windows), which would split the command it looks for.
		Cols: 400, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")
	// An attach before the session has its stream is dropped.
	waitFor(t, func() bool { _, ok := h.link.streams.get(7); return ok }, "the session never got a stream")
	sess, _ := h.sup.Get(7)
	if sess.Params.ACPVersion != "1" {
		t.Errorf("started with acpVersion %q, want 1", sess.Params.ACPVersion)
	}
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool {
		return outputContains(b, "&& npx -y @agentrq/acp-gateway@latest --agent a")
	}, "the gateway command was never shown in the terminal")
}

func resizeFrame(t *testing.T, id uint64, cols, rows uint16) wire.Frame {
	t.Helper()
	body, err := json.Marshal(wire.Resize{Cols: cols, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.SessionFrame(wire.TypeResize, id, body)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func replays(b *fakeBackend) int {
	n := 0
	for _, f := range b.frames() {
		if f.Type == wire.TypeReplay {
			n++
		}
	}
	return n
}

// A terminal opened in a smaller window than the agent was launched in got a
// redraw at the launch size, every row wrapped, until something resized it
// again. The screen follows the window, and a viewer is repainted at it.
func TestResizeRepaintsTheViewerAtTheNewSize(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 120, Rows: 40,
	}))
	waitFor(t, func() bool { _, ok := h.link.streams.get(7); return ok }, "the session never got a stream")
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool { return replays(b) == 1 }, "the attach sent no screen")

	b.send(t, resizeFrame(t, 7, 100, 30))
	waitFor(t, func() bool { c, r := h.tty.size(); return c == 100 && r == 30 }, "the terminal was never resized")
	waitFor(t, func() bool { return replays(b) == 2 }, "the viewer was not repainted at the new size")
	p, _ := h.link.streams.get(7)
	if c, r := p.Screen.Size(); c != 100 || r != 30 {
		t.Errorf("screen is %dx%d, want 100x30", c, r)
	}
}

// None of these may touch a screen, and none may cost the connection.
func TestAResizeThatCannotRepaintLeavesTheScreen(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)

	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { _, ok := h.link.streams.get(7); return ok }, "the session never got a stream")
	p, _ := h.link.streams.get(7)

	// Another profile's session: not this link's to resize.
	h.link.resizeScreen(resizeFrame(t, 8, 100, 30))
	// Malformed: the supervisor reports it.
	h.link.resizeScreen(wire.Frame{Type: wire.TypeResize, SessionID: 7, Payload: []byte("{")})
	if c, r := p.Screen.Size(); c != 80 || r != 24 {
		t.Errorf("screen is %dx%d, want it untouched at 80x24", c, r)
	}

	// A repaint that cannot be sent is logged, and the screen still follows.
	p.Rebind(failingSender{err: errors.New("connection gone")})
	_ = p.Attach()
	h.link.resizeScreen(resizeFrame(t, 7, 100, 30))
	if c, r := p.Screen.Size(); c != 100 || r != 30 {
		t.Errorf("screen is %dx%d, want 100x30", c, r)
	}

	// A session whose stream has gone.
	h.link.streams.remove(7)
	h.link.resizeScreen(resizeFrame(t, 7, 90, 20))
}

// The server's limit reaches the supervisor and comes straight back in a
// heartbeat, sent at once rather than at the next interval, with where it
// came from; the same limit again sends nothing, and a limit the daemon
// cannot read changes nothing.
func TestTheServersLimitRoundTrips(t *testing.T) {
	b := newBackend(t)
	h := start(t, b, func(l *Link) {
		l.HeartbeatEvery = time.Hour
		l.Metrics = func() (wire.Heartbeat, bool) { return wire.Heartbeat{MemTotal: 1}, true }
	})
	caps := func() []wire.SessionCaps {
		var out []wire.SessionCaps
		for _, c := range b.controls(t, wire.OpHeartbeat) {
			var hb wire.Heartbeat
			_ = json.Unmarshal(c.Body, &hb)
			if hb.Caps != nil {
				out = append(out, *hb.Caps)
			}
		}
		return out
	}
	waitFor(t, func() bool { return len(caps()) == 1 }, "the first heartbeat carried no caps")
	if got, want := caps()[0], (wire.SessionCaps{PerProfileFrom: "default"}); got != want {
		t.Errorf("caps before the server's limit = %+v, want %+v, no cap", got, want)
	}

	b.send(t, controlFrame(t, wire.OpSessionLimit, wire.SessionLimit{Limit: 24}))
	waitFor(t, func() bool { return len(caps()) == 2 }, "no heartbeat followed the server's limit")
	if got, want := caps()[1], (wire.SessionCaps{PerProfile: 24, PerProfileFrom: "server"}); got != want {
		t.Errorf("caps after the server's 24 = %+v, want %+v", got, want)
	}
	if got, _ := h.sup.ServerLimit("work"); got != 24 {
		t.Errorf("the supervisor's limit = %d, want the server's 24", got)
	}

	b.send(t, controlFrame(t, wire.OpSessionLimit, wire.SessionLimit{Limit: 24}))
	b.send(t, controlFrame(t, wire.OpSessionLimit, wire.SessionLimit{Limit: -3}))
	b.send(t, controlFrame(t, wire.OpSessionLimit, "twenty"))
	b.send(t, controlFrame(t, wire.OpSessionLimit, wire.SessionLimit{Limit: 10}))
	waitFor(t, func() bool { return len(caps()) >= 3 }, "no heartbeat followed the server's 10")
	if got := caps(); len(got) != 3 || got[2].PerProfile != 10 {
		t.Errorf("heartbeats after 24 again, -3, a string and 10 = %+v, want one more, for 10", got)
	}
	if got, _ := h.sup.ServerLimit("work"); got != 10 {
		t.Errorf("the supervisor's limit = %d, want the server's 10", got)
	}
}

// A limit the daemon cannot read changes nothing: not a missing or null one,
// which would otherwise read as 0 and lift the cap, nor a string, a fraction,
// a negative or one too big for an int. Only a whole number of 0 or more is
// the server's.
func TestAnUnreadableLimitChangesNothing(t *testing.T) {
	sup := supervisor.New(nil)
	sup.SetServerLimit("work", 8)
	l := New("work", "ws://unused", Identity{}, realDialer{}, sup, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, body := range []string{``, `null`, `{}`, `{"limit":null}`, `{"limit":"24"}`, `{"limit":2.5}`, `{"limit":-1}`, `{"limit":99999999999999999999}`, `[24]`} {
		l.sessionLimit(wire.Control{Op: wire.OpSessionLimit, Body: json.RawMessage(body)})
		if got, _ := sup.ServerLimit("work"); got != 8 {
			t.Errorf("after a session limit of %s, the limit = %d; want 8, unchanged", body, got)
		}
	}
	if len(l.beat) != 0 {
		t.Error("an unreadable limit asked for a heartbeat")
	}
	l.sessionLimit(wire.Control{Op: wire.OpSessionLimit, Body: json.RawMessage(`{"limit":0}`)})
	if got, sent := sup.ServerLimit("work"); got != 0 || !sent {
		t.Errorf("after the server's 0, the limit = %d, %v; want no cap, from the server", got, sent)
	}
}

// With a server too old to send a limit, the daemon runs what it is sent: the
// server counted before sending, and a second number here only disagreed.
func TestAnOldServersLaunchesAreNotCapped(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	for id := uint64(1); id <= 20; id++ {
		b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
			SessionID: id, Kind: "claude-code", Workspace: "demo", Dir: t.TempDir(), MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
		}))
	}
	waitFor(t, func() bool { return len(h.sup.Running("work")) == 20 }, "not all 20 agents started")
}

// The log says the limit itself, not where it is held in memory.
func TestTheSessionLimitIsLoggedAsANumber(t *testing.T) {
	var logged bytes.Buffer
	l := New("work", "ws://unused", Identity{}, realDialer{}, supervisor.New(nil), slog.New(slog.NewTextHandler(&logged, nil)))
	l.sessionLimit(wire.Control{Op: wire.OpSessionLimit, Body: json.RawMessage(`{"limit":24}`)})
	if !strings.Contains(logged.String(), "limit=24\n") {
		t.Errorf("logged %q, want limit=24", logged.String())
	}
}

// A server that waits for the answer to a stop hears whether the agent ended,
// by the id it sent, and an agent that would not go stays reachable.
func TestAStopIsAnswered(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a", MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")

	stop := func(id string, session uint64) wire.StopResult {
		t.Helper()
		body, _ := json.Marshal(wire.KillSession{SessionID: session})
		f, err := wire.ControlFrame(wire.Control{ID: id, Op: wire.OpKillSession, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		b.send(t, f)
		// A refused kill is waited on for the supervisor's whole grace.
		deadline := time.Now().Add(supervisor.KillGrace + 5*time.Second)
		for time.Now().Before(deadline) {
			for _, c := range b.controls(t, wire.OpStopResult) {
				var res wire.StopResult
				if c.ID == id && json.Unmarshal(c.Body, &res) == nil {
					return res
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s was not answered", id)
		return wire.StopResult{}
	}

	h.tty.mu.Lock()
	h.tty.refused = errors.New("kill: permission denied")
	h.tty.mu.Unlock()
	if res := stop("first", 7); res.SessionID != 7 || res.Error != "kill: permission denied" {
		t.Errorf("answer = %+v, want the reason", res)
	}
	if got := h.sup.Running("work"); len(got) != 1 {
		t.Errorf("running = %v, want the agent still listed", got)
	}

	h.tty.mu.Lock()
	h.tty.refused = nil
	h.tty.mu.Unlock()
	if res := stop("second", 7); res.Error != "" {
		t.Errorf("answer = %+v, want stopped", res)
	}
}
