// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const (
	stopUser      = int64(4_330_001)
	stopWorkspace = int64(4_330_002)
)

// bridgeAgent is a native ACP agent behind the bridge's socket: it opens
// sessions, and each prompt is the test's to answer.
type bridgeAgent struct {
	t       *testing.T
	conn    *websocket.Conn
	mu      sync.Mutex // one writer at a time
	prompts chan bridgePrompt
	cancels chan struct{}
	moves   bool      // it keeps its sessions, and its bridge offers a running turn
	taken   chan bool // whether the turn offered was taken
}

type bridgePrompt struct {
	id      json.RawMessage
	text    string
	session string
	turn    string // the server's name for the turn
}

func connectBridgeAgent(t *testing.T, a *App) *bridgeAgent {
	t.Helper()
	return dialBridge(t, a, &bridgeAgent{}, "agentrq.bridge.1")
}

// connectMovingAgent connects an agent whose bridge says offer of its turn.
func connectMovingAgent(t *testing.T, a *App, offer string) *bridgeAgent {
	t.Helper()
	g := dialBridge(t, a, &bridgeAgent{moves: true, taken: make(chan bool, 1)}, "agentrq.bridge.2")
	g.write(offer)
	return g
}

func dialBridge(t *testing.T, a *App, g *bridgeAgent, subprotocol string) *bridgeAgent {
	t.Helper()
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	token, err := tokens.CreateMCPToken(monoflake.ID(stopUser).String(), "", monoflake.ID(stopWorkspace).String(), "access")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.server.(http.Handler))
	t.Cleanup(srv.Close)
	dialer := websocket.Dialer{Subprotocols: []string{subprotocol}}
	conn, resp, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/acp/v1",
		http.Header{"Host": {"localhost"}, "Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatalf("dial = %v (%+v)", err, resp)
	}
	t.Cleanup(func() { _ = conn.Close() })
	g.t, g.conn, g.prompts, g.cancels = t, conn, make(chan bridgePrompt, 16), make(chan struct{}, 16)
	go g.serve()
	return g
}

func (g *bridgeAgent) serve() {
	for {
		_, frame, err := g.conn.ReadMessage()
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				SessionID string `json:"sessionId"`
				Meta      map[string]struct {
					Turn string `json:"turn"`
				} `json:"_meta"`
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
			Accepted *bool `json:"accepted"` // of a turn offered
		}
		if json.Unmarshal(frame, &m) == nil && m.Accepted != nil {
			g.taken <- *m.Accepted
		}
		if m.Method == "" {
			continue
		}
		switch m.Method {
		case "initialize":
			can := ""
			if g.moves {
				can = `"sessionCapabilities":{"resume":{}}`
			}
			g.answer(m.ID, `{"protocolVersion":1,"agentCapabilities":{`+can+`},"agentInfo":{"name":"stand-in","version":"1"}}`)
		case "session/new":
			g.answer(m.ID, `{"sessionId":"s-`+string(m.ID)+`"}`)
		case "session/prompt":
			p := bridgePrompt{id: m.ID, session: m.Params.SessionID, turn: m.Params.Meta["agentrq.com/turn"].Turn}
			for _, block := range m.Params.Prompt {
				p.text += block.Text
			}
			g.prompts <- p
		case "session/cancel":
			g.cancels <- struct{}{}
		default:
			if m.ID != nil {
				g.answer(m.ID, `{}`)
			}
		}
	}
}

func (g *bridgeAgent) write(frame string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = g.conn.WriteMessage(websocket.TextMessage, []byte(frame))
}

func (g *bridgeAgent) answer(id json.RawMessage, result string) {
	g.write(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":` + result + `}`)
}

func (g *bridgeAgent) end(p bridgePrompt, reason string) {
	g.answer(p.id, `{"stopReason":"`+reason+`"}`)
}

// prompted is the next prompt, which must hold text. A task may be offered
// again before it is marked started: that turn is ended and passed over.
func (g *bridgeAgent) prompted(text string) bridgePrompt {
	g.t.Helper()
	for {
		select {
		case p := <-g.prompts:
			if strings.Contains(p.text, text) {
				return p
			}
			if !strings.Contains(p.text, "Before anything else:") { // a hand-over
				g.t.Fatalf("prompted with %q, want %q in it", p.text, text)
			}
			g.end(p, "end_turn")
		case <-time.After(10 * time.Second):
			g.t.Fatalf("no prompt holding %q", text)
		}
	}
}

func (g *bridgeAgent) notPrompted() {
	g.t.Helper()
	select {
	case p := <-g.prompts:
		g.t.Fatalf("prompted with %q, want nothing", p.text)
	case <-time.After(3 * time.Second): // past the age a waiting message is handed over at
	}
}

// stopRig is a server with an account, a workspace and a task whose agent is
// in its first turn, with the messages "first words" and "second words" sent
// meanwhile and that turn then ended: the first has its turn, the second waits
// behind it.
type stopRig struct {
	t      *testing.T
	app    *App
	agent  *bridgeAgent
	path   string // of the task
	first  bridgePrompt
	second string // id of the second message
}

func newStopRig(t *testing.T) *stopRig {
	t.Helper()
	return stopRigOn(t, newTestApp(t, keepingAccounts(t), signingIn(t)))
}

func stopRigOn(t *testing.T, a *App) *stopRig {
	t.Helper()
	r, work := workingRigOn(t, a, connectBridgeAgent)
	r.say("first words")
	r.say("second words")
	r.agent.end(work, "end_turn")
	r.first = r.agent.prompted("first words")
	r.second = r.message("second words").ID
	return r
}

// workingRigOn is a rig whose agent, connected by connect, is in its first turn,
// which it returns.
func workingRigOn(t *testing.T, a *App, connect func(*testing.T, *App) *bridgeAgent) (*stopRig, bridgePrompt) {
	t.Helper()
	repo := testRepo(a)
	if _, err := repo.CreateUser(t.Context(), model.User{ID: stopUser, Email: "pins@example.com", Name: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(t.Context(), model.Workspace{ID: stopWorkspace, UserID: stopUser, Name: "Stop"}); err != nil {
		t.Fatal(err)
	}
	r := &stopRig{t: t, app: a, agent: connect(t, a)}
	tasks := "/api/v1/workspaces/" + monoflake.ID(stopWorkspace).String() + "/tasks"
	var created struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	r.call(http.MethodPost, tasks, map[string]any{"task": map[string]any{"title": "Work", "body": "the work", "assignee": "agent", "createdBy": "human"}}, http.StatusCreated, &created)
	r.path = tasks + "/" + created.Task.ID
	return r, r.agent.prompted("the work")
}

func (r *stopRig) call(method, path string, body any, want int, into any) {
	r.t.Helper()
	code, answer := signedIn(r.t, r.app, stopUser, method, path, body)
	if code != want {
		r.t.Fatalf("%s %s = %d %s, want %d", method, path, code, answer, want)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(answer), into); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *stopRig) say(text string) {
	r.t.Helper()
	r.call(http.MethodPost, r.path+"/respond", map[string]any{"response": map[string]any{"action": "text", "text": text}}, http.StatusOK, nil)
}

type stopMessage struct {
	ID            string `json:"id"`
	Text          string `json:"text"`
	WaitsForAgent bool   `json:"waitsForAgent"`
	NotDelivered  bool   `json:"notDelivered"`
}

func (r *stopRig) message(text string) stopMessage {
	r.t.Helper()
	var got struct {
		Task struct {
			Messages []stopMessage `json:"messages"`
		} `json:"task"`
	}
	r.call(http.MethodGet, r.path, nil, http.StatusOK, &got)
	for _, m := range got.Task.Messages {
		if m.Text == text {
			return m
		}
	}
	r.t.Fatalf("the task has no message %q", text)
	return stopMessage{}
}

// waits waits for the message text to be as said.
func (r *stopRig) waits(text string, waitsForAgent, notDelivered bool) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		m := r.message(text)
		if m.WaitsForAgent == waitsForAgent && m.NotDelivered == notDelivered {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%q waits=%v notDelivered=%v, want %v and %v", text, m.WaitsForAgent, m.NotDelivered, waitsForAgent, notDelivered)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// onBothDatabases runs a test on SQLite, and on Postgres too when
// AGENTRQ_TEST_POSTGRES_DSN names one.
func onBothDatabases(t *testing.T, test func(t *testing.T)) {
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			use(t)
			test(t)
		})
	}
}

func TestStopKeepsWhatWaits(t *testing.T) {
	onBothDatabases(t, func(t *testing.T) {
		r := newStopRig(t)
		r.call(http.MethodPost, r.path+"/stop", nil, http.StatusOK, nil)
		<-r.agent.cancels
		r.agent.end(r.first, "cancelled")
		r.waits("first words", false, false) // the agent had it
		r.waits("second words", false, true)
		r.agent.notPrompted()

		r.call(http.MethodPost, r.path+"/messages/"+r.second+"/send", nil, http.StatusOK, nil)
		again := r.agent.prompted("second words")
		// Sent already: pressed twice, it reaches the agent once.
		r.call(http.MethodPost, r.path+"/messages/"+r.second+"/send", nil, http.StatusOK, nil)
		r.agent.end(again, "end_turn")
		// This agent keeps no session: it has a message once its turn ends.
		r.waits("second words", false, false)
		r.agent.notPrompted()
	})
}

func TestSendNowKeepsWhatWaits(t *testing.T) {
	onBothDatabases(t, func(t *testing.T) {
		r := newStopRig(t)
		r.say("third words")
		r.call(http.MethodPost, r.path+"/end-turn", nil, http.StatusOK, nil)
		<-r.agent.cancels
		r.agent.end(r.first, "cancelled")
		second := r.agent.prompted("second words")
		r.agent.end(second, "end_turn")
		r.agent.end(r.agent.prompted("third words"), "end_turn")
		for _, text := range []string{"first words", "second words", "third words"} {
			r.waits(text, false, false)
		}
	})
}

// Sent on a task not started yet, a held message is not pushed by itself: that
// would start the task without its body. It waits for the task to be offered.
func TestAHeldMessageOfATaskNotStartedIsNotPushed(t *testing.T) {
	r := newStopRig(t)
	r.call(http.MethodPost, r.path+"/stop", nil, http.StatusOK, nil)
	<-r.agent.cancels
	r.agent.end(r.first, "cancelled")
	r.waits("second words", false, true)
	// With another task ongoing, nothing offers this one meanwhile.
	if _, err := testRepo(r.app).CreateTask(t.Context(), model.Task{ID: stopWorkspace + 1, WorkspaceID: stopWorkspace, UserID: stopUser, Title: "Other", Assignee: "agent", Status: "ongoing"}); err != nil {
		t.Fatal(err)
	}
	r.call(http.MethodPatch, r.path+"/status", map[string]any{"status": map[string]any{"value": "notstarted"}}, http.StatusOK, nil)
	r.call(http.MethodPost, r.path+"/messages/"+r.second+"/send", nil, http.StatusOK, nil)
	r.agent.notPrompted()
	r.waits("second words", true, false)
}

// The turn Send now cancels was the agent's: a server gone before the answer
// must not have the next one run it again, with an agent that keeps no session.
func TestSendNowThenARestartLeavesTheCancelledTurnOut(t *testing.T) {
	onBothDatabases(t, func(t *testing.T) {
		cfg := testConfig(t, keepingAccounts(t), signingIn(t))
		serve := func() *App {
			a, err := New(cfg)
			if err != nil {
				t.Fatalf("New failed: %v", err)
			}
			return a
		}
		stop := func(a *App) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Shutdown(ctx); err != nil {
				t.Errorf("Shutdown returned %v", err)
			}
		}
		r := stopRigOn(t, serve())
		r.call(http.MethodPost, r.path+"/end-turn", nil, http.StatusOK, nil)
		<-r.agent.cancels
		stop(r.app)

		r.app = serve()
		defer stop(r.app)
		r.agent = connectBridgeAgent(t, r.app)
		next := r.agent.prompted("second words")
		if strings.Contains(next.text, "first words") {
			t.Fatalf("the cancelled message is run again: %q", next.text)
		}
	})
}

// The mark is the message's own: the server that takes over, after this one is
// gone, shows it and sends it.
func TestWhatAStopHeldIsSentByTheNextServer(t *testing.T) {
	onBothDatabases(t, func(t *testing.T) {
		cfg := testConfig(t, keepingAccounts(t), signingIn(t))
		serve := func() *App {
			a, err := New(cfg)
			if err != nil {
				t.Fatalf("New failed: %v", err)
			}
			return a
		}
		stop := func(a *App) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Shutdown(ctx); err != nil {
				t.Errorf("Shutdown returned %v", err)
			}
		}
		r := stopRigOn(t, serve())
		r.call(http.MethodPost, r.path+"/stop", nil, http.StatusOK, nil)
		<-r.agent.cancels
		r.agent.end(r.first, "cancelled")
		r.waits("second words", false, true)
		stop(r.app)

		r.app = serve()
		defer stop(r.app)
		r.agent = connectBridgeAgent(t, r.app)
		r.agent.notPrompted() // the next server hands over what waits, not this
		r.waits("second words", false, true)
		r.call(http.MethodPost, r.path+"/messages/"+r.second+"/send", nil, http.StatusOK, nil)
		r.agent.end(r.agent.prompted("second words"), "end_turn")
		r.waits("second words", false, false)
	})
}
