// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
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
	"reflect"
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

		ws, err := up.Upgrade(w, r, nil)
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
	out    *io.PipeReader
	outW   *io.PipeWriter
	mu     sync.Mutex
	wrote  []byte
	cols   uint16
	rows   uint16
	done   chan struct{}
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
	defer f.mu.Unlock()
	f.wrote = append(f.wrote, p...)
	return len(p), nil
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
	sup := supervisor.New(starter(tty), 0, 0)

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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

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
	if !slices.Contains(hello.Capabilities, wire.CapabilityProfileSessions) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityProfileSessions)
	}
	// Nor an agent's sign-in.
	if !slices.Contains(hello.Capabilities, wire.CapabilityAcpSignIn) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityAcpSignIn)
	}
	if !slices.Contains(hello.Capabilities, wire.CapabilityAcpInstall) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityAcpInstall)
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
	sup := supervisor.New(starter(tty), 0, 0)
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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the connection did not survive")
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
	h.link.ListAcpAgents = func(context.Context) []wire.AcpAgent {
		<-release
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

	var gotDir, gotAgent string
	var gotEnv []string
	h.link.Supervisor.Keys = &supervisor.AgentKeys{Dir: t.TempDir()}
	if err := h.link.Supervisor.Keys.Set("work", "codex-acp", map[string]string{"CODEX_API_KEY": "ck"}); err != nil {
		t.Fatal(err)
	}
	h.link.ListAcpModels = func(_ context.Context, dir, agent string, env []string) wire.AcpModelsList {
		gotDir, gotAgent, gotEnv = dir, agent, env
		return wire.AcpModelsList{Models: []wire.AcpModel{{ID: "gpt-5.5", Name: "5.5", Current: true}}}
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

	if gotDir != "/work/ws" || gotAgent != "codex-acp" || !slices.Equal(gotEnv, []string{"CODEX_API_KEY=ck"}) {
		t.Errorf("ListAcpModels called with dir=%q agent=%q env=%v", gotDir, gotAgent, gotEnv)
	}
	replies := b.controls(t, wire.OpAcpModels)
	if replies[0].ID != "req-2" {
		t.Errorf("reply id = %q, want %q", replies[0].ID, "req-2")
	}
	var got wire.AcpModelsList
	if err := json.Unmarshal(replies[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Agent != "codex-acp" || len(got.Models) != 1 || got.Models[0].ID != "gpt-5.5" {
		t.Errorf("AcpModelsList = %+v", got)
	}
}

// What the check found about the agent reaches the server with it.
func TestListAcpModelsRepliesWhetherTheAgentIsReady(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	h.link.ListAcpModels = func(context.Context, string, string, []string) wire.AcpModelsList {
		return wire.AcpModelsList{SignInRequired: true}
	}

	f, err := wire.ControlFrame(wire.Control{
		ID: "req-4", Op: wire.OpListAcpModels,
		Body: mustJSON(wire.ListAcpModels{Agent: "codex-acp", Dir: "/work/ws"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	waitFor(t, func() bool { return len(b.controls(t, wire.OpAcpModels)) > 0 }, "no reply to listAcpModels")
	var got wire.AcpModelsList
	if err := json.Unmarshal(b.controls(t, wire.OpAcpModels)[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if want := (wire.AcpModelsList{Agent: "codex-acp", SignInRequired: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("AcpModelsList = %+v, want %+v", got, want)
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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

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
		realDialer{}, supervisor.New(starter(newTTY()), 0, 0), slog.New(slog.NewTextHandler(io.Discard, nil)))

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
	sup := supervisor.New(starter(newTTY()), 0, 0)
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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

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

// A launch that kept a folder's existing MCP entry has to say so where the
// person can see it. The daemon's log is on the machine; they are in a
// browser, so it goes into the terminal.
func TestAKeptEntryIsAnnouncedInTheTerminal(t *testing.T) {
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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

	// Attaching is what starts the output flowing, and the notice is in the
	// screen that gets replayed rather than lost before anyone looked.
	b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
	waitFor(t, func() bool {
		return outputContains(b, "already configured agentrq-workspace")
	}, "the kept entry was never announced in the terminal")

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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")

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
	waitFor(t, func() bool { _, err := h.sup.Get(7); return err == nil }, "the session never started")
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

// keyAgent is an agent with an API key login, as the gateway lists it.
func keyAgent(_ context.Context, agent string) wire.AcpAuthMethodsList {
	return wire.AcpAuthMethodsList{Agent: agent, Listed: true, Methods: []wire.AcpAuthMethod{
		{ID: "login", Name: "Log in", Type: "terminal"},
		{ID: "api-key", Name: "API key", Type: "env_var", Vars: []wire.AcpAuthVar{{Name: "MY_API_KEY", Secret: true}, {Name: "MY_REGION"}}},
	}}
}

func withKeys(t *testing.T) func(*Link) {
	return func(l *Link) {
		l.Supervisor.Keys = &supervisor.AgentKeys{Dir: t.TempDir()}
		l.ListAcpAuthMethods = keyAgent
	}
}

func ask(t *testing.T, b *fakeBackend, id string, op wire.Op, body any) {
	t.Helper()
	f, err := wire.ControlFrame(wire.Control{ID: id, Op: op, Body: mustJSON(body)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
}

func replyTo(t *testing.T, b *fakeBackend, id string) wire.Control {
	t.Helper()
	var got wire.Control
	waitFor(t, func() bool {
		for _, op := range []wire.Op{wire.OpAcpAuthMethods, wire.OpAcpAgentKeys, wire.OpError} {
			for _, c := range b.controls(t, op) {
				if c.ID == id {
					got = c
					return true
				}
			}
		}
		return false
	}, "no reply to "+id)
	return got
}

// The methods come back marked with the keys this profile has saved, and
// never with a value.
func TestListAcpAuthMethodsMarksTheSavedKeys(t *testing.T) {
	b := newBackend(t)
	h := start(t, b, withKeys(t))
	if err := h.link.Supervisor.Keys.Set("work", "my-agent", map[string]string{"MY_API_KEY": "secret-value"}); err != nil {
		t.Fatal(err)
	}

	ask(t, b, "auth-1", wire.OpListAcpAuthMethods, wire.ListAcpAuthMethods{Agent: "my-agent"})
	reply := replyTo(t, b, "auth-1")
	if reply.Op != wire.OpAcpAuthMethods || strings.Contains(string(reply.Body), "secret-value") {
		t.Fatalf("reply = %s %s", reply.Op, reply.Body)
	}
	var got wire.AcpAuthMethodsList
	if err := json.Unmarshal(reply.Body, &got); err != nil {
		t.Fatal(err)
	}
	vars := got.Methods[1].Vars
	if !got.Listed || got.Agent != "my-agent" || !vars[0].Set || vars[1].Set {
		t.Errorf("AcpAuthMethodsList = %+v", got)
	}
}

func TestListAcpAuthMethodsAnswersAnUnreadableRequest(t *testing.T) {
	b := newBackend(t)
	start(t, b, withKeys(t))
	f, err := wire.ControlFrame(wire.Control{ID: "auth-2", Op: wire.OpListAcpAuthMethods, Body: []byte(`"no"`)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	if reply := replyTo(t, b, "auth-2"); reply.Op != wire.OpAcpAuthMethods {
		t.Errorf("reply op = %s", reply.Op)
	}
}

// The default lookup is the gateway's own, which fails open on an agent that
// could be a flag without running anything.
func TestListAcpAuthMethodsDefaultsToTheGateway(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	ask(t, b, "auth-3", wire.OpListAcpAuthMethods, wire.ListAcpAuthMethods{Agent: "-x"})
	var got wire.AcpAuthMethodsList
	if err := json.Unmarshal(replyTo(t, b, "auth-3").Body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Listed || len(got.Methods) != 0 {
		t.Errorf("AcpAuthMethodsList = %+v", got)
	}
}

func TestAKeyIsSavedForTheAgentsOwnVariables(t *testing.T) {
	b := newBackend(t)
	h := start(t, b, withKeys(t))

	ask(t, b, "key-1", wire.OpSetAcpAgentKeys, wire.SetAcpAgentKeys{Agent: "my-agent", Method: "api-key",
		Values: map[string]string{"MY_API_KEY": "secret-value"}})
	if reply := replyTo(t, b, "key-1"); reply.Op != wire.OpAcpAgentKeys {
		t.Fatalf("reply = %s %s", reply.Op, reply.Body)
	}
	if got := h.link.Supervisor.Keys.Env("work", "my-agent"); !slices.Equal(got, []string{"MY_API_KEY=secret-value"}) {
		t.Errorf("saved %v", got)
	}
}

// Only a variable the agent declares for that API key method is taken, so a
// server cannot set what an agent starts with.
func TestAKeyIsRefusedUnlessTheAgentDeclaresIt(t *testing.T) {
	for name, tc := range map[string]struct {
		req  wire.SetAcpAgentKeys
		want string
	}{
		"a variable the agent does not read": {wire.SetAcpAgentKeys{Agent: "my-agent", Method: "api-key",
			Values: map[string]string{"PATH": "/tmp/evil"}}, "my-agent does not read PATH"},
		"a method that is no API key": {wire.SetAcpAgentKeys{Agent: "my-agent", Method: "login",
			Values: map[string]string{"MY_API_KEY": "k"}}, `my-agent offers no API key sign-in called "login" on this machine`},
		"a method the agent does not offer": {wire.SetAcpAgentKeys{Agent: "my-agent", Method: "other",
			Values: map[string]string{"MY_API_KEY": "k"}}, `my-agent offers no API key sign-in called "other" on this machine`},
		"a value that is no key": {wire.SetAcpAgentKeys{Agent: "my-agent", Method: "api-key",
			Values: map[string]string{"MY_API_KEY": "two\nlines"}}, "the value for MY_API_KEY is not a key"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			h := start(t, b, withKeys(t))
			ask(t, b, "key-2", wire.OpSetAcpAgentKeys, tc.req)
			reply := replyTo(t, b, "key-2")
			var e struct{ Error string }
			_ = json.Unmarshal(reply.Body, &e)
			if reply.Op != wire.OpError || !strings.Contains(e.Error, tc.want) {
				t.Errorf("reply = %s %s, want an error saying %q", reply.Op, reply.Body, tc.want)
			}
			if got := h.link.Supervisor.Keys.Env("work", "my-agent"); len(got) != 0 {
				t.Errorf("saved %v", got)
			}
		})
	}
}

func TestAKeyIsRefusedWithNoStoreOrNoRequest(t *testing.T) {
	b := newBackend(t)
	start(t, b, func(l *Link) { l.ListAcpAuthMethods = keyAgent })
	ask(t, b, "key-3", wire.OpSetAcpAgentKeys, wire.SetAcpAgentKeys{Agent: "my-agent", Method: "api-key",
		Values: map[string]string{"MY_API_KEY": "k"}})
	if reply := replyTo(t, b, "key-3"); !strings.Contains(string(reply.Body), "this daemon cannot keep keys") {
		t.Errorf("reply = %s %s", reply.Op, reply.Body)
	}
	f, err := wire.ControlFrame(wire.Control{ID: "key-4", Op: wire.OpSetAcpAgentKeys, Body: []byte(`"no"`)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	if reply := replyTo(t, b, "key-4"); !strings.Contains(string(reply.Body), "the keys could not be read") {
		t.Errorf("reply = %s %s", reply.Op, reply.Body)
	}
}
