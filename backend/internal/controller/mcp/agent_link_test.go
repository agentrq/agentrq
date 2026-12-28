// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
)

// fakeLink records every call a WorkspaceServer makes on a link.
type fakeLink struct {
	id      string
	token   string
	owns    map[int64]bool
	free    int
	hasTask map[int64]bool
	holds   map[int64]bool
	queued  []int64
	queues  bool // holds a task it is given, as a real one does

	mu    sync.Mutex
	tasks []string // fmtTask(taskID, content)
	stops []int64
	// turnStops is the running turns stopped, what waits kept.
	turnStops []int64
	released  []int64
	verdicts  []string // requestID=behavior
	models    []string // session/config/model
	efforts   []string // session/config/effort
	modes     []string // session/mode
	// unreachable makes SetEffort fail, as a link gone mid-call does.
	unreachable bool
	attachments []agentlink.Attachment
	typed       []string  // of each of tasks
	messages    [][]int64 // of each of tasks
	delivered   func()    // after each, unheld
}

// attachLink attaches a new fakeLink to ps under id.
func attachLink(ps *WorkspaceServer, id string) *fakeLink {
	l := &fakeLink{id: id}
	ps.AttachAgentLink(l)
	return l
}

func (l *fakeLink) ID() string { return l.id }

func (l *fakeLink) DeliverTask(ctx context.Context, taskID int64, content string, attachments ...agentlink.Attachment) {
	if l.delivered != nil {
		defer l.delivered()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tasks = append(l.tasks, fmtTask(taskID, content))
	l.typed = append(l.typed, agentlink.TypedOf(ctx))
	l.messages = append(l.messages, agentlink.MessagesOf(ctx))
	l.attachments = append(l.attachments, attachments...)
	if l.queues {
		l.holds = map[int64]bool{taskID: true}
	}
}

func (l *fakeLink) CancelTask(_ context.Context, taskID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stops = append(l.stops, taskID)
	return l.hasTask[taskID]
}

func (l *fakeLink) CancelTurn(_ context.Context, taskID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.turnStops = append(l.turnStops, taskID)
	return l.hasTask[taskID]
}

func (l *fakeLink) ReleaseTask(_ context.Context, taskID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.released = append(l.released, taskID)
}

func (l *fakeLink) DeliverVerdict(_ context.Context, p agentlink.PermissionRequest, behavior string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.verdicts = append(l.verdicts, p.RequestID+"="+behavior)
	return true
}

func (l *fakeLink) SetModel(_ context.Context, sessionID, configID, modelID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.models = append(l.models, sessionID+"/"+configID+"/"+modelID)
	return true
}

func (l *fakeLink) SetEffort(_ context.Context, sessionID, configID, effort string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.efforts = append(l.efforts, sessionID+"/"+configID+"/"+effort)
	return !l.unreachable
}

func (l *fakeLink) SetMode(_ context.Context, sessionID, modeID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.modes = append(l.modes, sessionID+"/"+modeID)
	return !l.unreachable
}

func (l *fakeLink) Dispatch(taskID int64) (bool, int) { return l.owns[taskID], l.free }

func (l *fakeLink) Tasks() []int64 { return l.queued }

func (l *fakeLink) Holds(taskID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holds[taskID]
}

func (l *fakeLink) Token() string { return l.token }

// recorded returns a copy of what the link was handed, safe to read while a
// goroutine may still be calling it.
func (l *fakeLink) recorded() (tasks []string, stops []int64, verdicts []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.tasks...), append([]int64(nil), l.stops...), append([]string(nil), l.verdicts...)
}

func fmtTask(taskID int64, content string) string {
	b, _ := json.Marshal([]any{taskID, content})
	return string(b)
}

// newLinkServer builds a WorkspaceServer with only what the link paths touch,
// and a subscription to its events.
func newLinkServer(t *testing.T) (*WorkspaceServer, chan []byte) {
	t.Helper()
	bus := eventbus.New()
	events := bus.Subscribe(100, "user-1", "user-1")
	t.Cleanup(func() { bus.Unsubscribe(100, "user-1", events) })
	return &WorkspaceServer{
		workspaceID:            100,
		userID:                 "user-1",
		bus:                    bus,
		agentTelemetryMessages: make(map[string]int64),
		agentModels:            make(map[string]agentlink.ModelsSnapshot),
		agentEffort:            make(map[string]agentlink.EffortSnapshot),
		agentMode:              make(map[string]agentlink.ModeSnapshot),
		agentCommands:          make(map[string]agentlink.CommandsSnapshot),
		agentIdentities:        make(map[string]agentlink.ClientInfo),
	}, events
}

// connectedEvents drains the agent.connected values published so far.
func connectedEvents(t *testing.T, events chan []byte) []bool {
	t.Helper()
	var got []bool
	for {
		select {
		case raw := <-events:
			var e struct {
				Type    string `json:"type"`
				Payload struct {
					Connected bool `json:"connected"`
				} `json:"payload"`
			}
			line := strings.TrimSpace(strings.TrimPrefix(string(raw), "data: "))
			if err := json.Unmarshal([]byte(line), &e); err == nil && e.Type == "agent.connected" {
				got = append(got, e.Payload.Connected)
			}
		case <-time.After(50 * time.Millisecond):
			return got
		}
	}
}

// syncBuffer is a bytes.Buffer an SDK goroutine can write to while the test
// reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// withMCPSession gives ps a real MCP server with one streaming in-memory
// session, and returns what that session's client has read so far.
func withMCPSession(t *testing.T, ps *WorkspaceServer) (string, *syncBuffer) {
	t.Helper()
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	// SendChannelNotification logs each session's auth state.
	tokenMock := mock_auth.NewMockTokenService(ctrl)
	tokenMock.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
	ps.tokenSvc = tokenMock
	ps.mcpServer = mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)

	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := ps.mcpServer.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	log := &syncBuffer{}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "acp-gateway", Version: "0"}, nil).
		Connect(ctx, &mcp.LoggingTransport{Transport: clientT, Writer: log}, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	t.Cleanup(streamFor(ps, ss.ID()))
	return ss.ID(), log
}

// channelPushesRead counts the channel pushes a client has read.
func channelPushesRead(log *syncBuffer) int {
	n := 0
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.HasPrefix(line, "read: ") && strings.Contains(line, `"method":"notifications/claude/channel"`) {
			n++
		}
	}
	return n
}

func TestAgentLinks(t *testing.T) {
	t.Run("a workspace with only a link attached counts as connected and says so once", func(t *testing.T) {
		ps, events := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		ps.AttachAgentLink(link) // twice: still one link, still one event

		if !ps.IsAgentConnected() {
			t.Fatal("IsAgentConnected returned false with a link attached, want true")
		}
		if got := connectedEvents(t, events); len(got) != 1 || !got[0] {
			t.Fatalf("agent.connected events were %v, want exactly [true]", got)
		}
		if ids := ps.streamingSessionIDs(); len(ids) != 1 || ids[0] != "acp1:a" {
			t.Fatalf("streaming sessions were %v, want [acp1:a]", ids)
		}
	})

	t.Run("detaching the last link says disconnected and ends what the link reported", func(t *testing.T) {
		ps, events := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		ps.HandleAgentModels(context.Background(), "acp1:a", agentlink.ModelsReport{
			SessionID: "s1", ConfigID: "model", CurrentModel: "m1",
			Models: []agentlink.Model{{ID: "m1", Name: "Model one"}},
		})
		if m := ps.AgentModels(); m == nil {
			t.Fatal("AgentModels returned nil while the link was attached, want its snapshot")
		}
		ps.DetachAgentLink(context.Background(), "acp1:a")
		ps.DetachAgentLink(context.Background(), "acp1:a") // a second detach changes nothing

		if ps.IsAgentConnected() {
			t.Fatal("IsAgentConnected returned true after the only link left, want false")
		}
		got := connectedEvents(t, events)
		if len(got) != 2 || !got[0] || got[1] {
			t.Fatalf("agent.connected events were %v, want [true false]", got)
		}
		if m := ps.AgentModels(); m != nil {
			t.Fatalf("AgentModels returned %+v after the link left, want nil", m)
		}
	})

	t.Run("a push goes to the link already holding the task, not the freer one", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		holder := &fakeLink{id: "acp1:a", owns: map[int64]bool{7: true}, free: 0}
		freer := &fakeLink{id: "acp1:b", free: 1}
		ps.AttachAgentLink(holder)
		ps.AttachAgentLink(freer)

		ps.SendChannelNotification(context.Background(), 7, "hello")

		if len(holder.tasks) != 1 || holder.tasks[0] != fmtTask(7, "hello") || len(freer.tasks) != 0 {
			t.Fatalf("holder got %v and freer got %v, want only the holder to get the task", holder.tasks, freer.tasks)
		}
	})

	t.Run("a push goes to the idle link when none holds the task", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		busy := &fakeLink{id: "acp1:a", free: 0}
		idle := &fakeLink{id: "acp1:b", free: 1}
		ps.AttachAgentLink(busy)
		ps.AttachAgentLink(idle)

		ps.SendChannelNotification(context.Background(), 9, "work")

		if len(idle.tasks) != 1 || len(busy.tasks) != 0 {
			t.Fatalf("idle got %v and busy got %v, want only the idle link to get the task", idle.tasks, busy.tasks)
		}
	})

	t.Run("a verdict for a request a link raised reaches that link", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		fileID(ps, "acp1:a", 0, 0, "acp1:a:s1:t1")

		if !ps.deliverVerdict(context.Background(), "acp1:a", agentlink.PermissionRequest{RequestID: "acp1:a:s1:t1"}, "allow") {
			t.Fatal("deliverVerdict returned false for a live link, want true")
		}
		if len(link.verdicts) != 1 || link.verdicts[0] != "acp1:a:s1:t1=allow" {
			t.Fatalf("link verdicts were %v, want [acp1:a:s1:t1=allow]", link.verdicts)
		}
	})

	t.Run("an MCP stream opening while a link is attached publishes no second connected event", func(t *testing.T) {
		ps, events := newLinkServer(t)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		connectedEvents(t, events)

		ps.agentConnections.Add(1)
		ps.refreshConnected()

		if got := connectedEvents(t, events); len(got) != 0 {
			t.Fatalf("agent.connected events were %v, want none", got)
		}
	})

	t.Run("a push reaches the MCP sessions and exactly one link", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		_, log := withMCPSession(t, ps)
		first := &fakeLink{id: "acp1:a", free: 1}
		second := &fakeLink{id: "acp1:b", free: 1}
		ps.AttachAgentLink(first)
		ps.AttachAgentLink(second)

		ps.SendChannelNotification(context.Background(), 7, "next task")

		deadline := time.Now().Add(2 * time.Second)
		for channelPushesRead(log) == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if n := channelPushesRead(log); n != 1 {
			t.Fatalf("the MCP client read %d channel pushes, want 1", n)
		}
		if len(first.tasks) != 1 || len(second.tasks) != 0 {
			t.Fatalf("first got %v and second got %v, want only the first (a tie goes to the first attached)", first.tasks, second.tasks)
		}
	})

	t.Run("a push with no link attached leaves the MCP path as it was", func(t *testing.T) {
		ps, events := newLinkServer(t)

		ps.SendChannelNotification(context.Background(), 7, "next task")

		if got := connectedEvents(t, events); len(got) != 0 {
			t.Fatalf("agent.connected events were %v, want none", got)
		}
	})

	t.Run("Stop reaches every link and counts the one that had the task", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		a := &fakeLink{id: "acp1:a", hasTask: map[int64]bool{5: true}}
		b := &fakeLink{id: "acp1:b"}
		ps.AttachAgentLink(a)
		ps.AttachAgentLink(b)

		if !ps.SendCancelNotification(context.Background(), 5).Stopped {
			t.Fatal("SendCancelNotification did not report the task stopped, want Stopped")
		}
		if len(a.stops) != 1 || a.stops[0] != 5 || len(b.stops) != 1 || b.stops[0] != 5 {
			t.Fatalf("a saw stops %v and b saw %v, want both [5]", a.stops, b.stops)
		}
	})

	t.Run("Stop where no link has the task denies the approvals the task waits on", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		ps.getTask = func(ctx context.Context, taskID int64) (entity.Task, error) { return entity.Task{ID: taskID}, nil }
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		fileID(ps, "acp1:a", 5, 0, "r1")

		out := ps.SendCancelNotification(context.Background(), 5)

		if out.Stopped || out.ApprovalsDenied != 1 || out.NothingRunning {
			t.Fatalf("SendCancelNotification returned %+v, want one approval denied and nothing stopped", out)
		}
		if _, _, verdicts := link.recorded(); len(verdicts) != 1 || verdicts[0] != "r1=deny" {
			t.Fatalf("link verdicts were %v, want [r1=deny]", verdicts)
		}
	})

	// Only links connected, none with the task: nothing was running, and the
	// dashboard may free its composer. An MCP stream beside them may be
	// working on it unseen, so with one connected nobody says so (#1351).
	t.Run("Stop that no link had says nothing was running, unless an MCP stream is connected", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		if out := ps.SendCancelNotification(context.Background(), 5); !out.NothingRunning || out.Acted() {
			t.Fatalf("SendCancelNotification returned %+v, want NothingRunning", out)
		}
		ps.agentConnections.Add(1)
		if out := ps.SendCancelNotification(context.Background(), 5); out.NothingRunning {
			t.Fatalf("with an MCP stream connected SendCancelNotification returned %+v, want no claim", out)
		}
	})

	t.Run("set_model for a link's snapshot reaches the link as a typed call", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		ps.HandleAgentModels(context.Background(), "acp1:a", agentlink.ModelsReport{
			SessionID: "s1", ConfigID: "model", CurrentModel: "m1", CanSet: true,
			Models: []agentlink.Model{{ID: "m1", Name: "Model one"}, {ID: "m2", Name: "Model two"}},
		})

		if err := ps.SetAgentModel(context.Background(), "", "m2"); err != nil {
			t.Fatalf("SetAgentModel returned %v, want nil", err)
		}
		if len(link.models) != 1 || link.models[0] != "s1/model/m2" {
			t.Fatalf("link models were %v, want [s1/model/m2]", link.models)
		}
	})

	t.Run("live and streaming lists put MCP sessions first, then links in attach order", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		m, _ := withMCPSession(t, ps)
		ps.AttachAgentLink(&fakeLink{id: "acp1:b"})
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})

		want := []string{m, "acp1:b", "acp1:a"}
		for name, got := range map[string][]string{"live": ps.liveSessionIDs(), "streaming": ps.streamingSessionIDs()} {
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("%s sessions were %v, want %v", name, got, want)
			}
		}
	})

	t.Run("AgentClient names the agent a link reported", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Name: "codex-acp", Version: "0.9"})

		got := ps.AgentClient()
		if got == nil || *got != (agentlink.ClientInfo{Agent: "codex-acp", Name: "codex-acp", Version: "0.9"}) {
			t.Fatalf("AgentClient returned %+v, want codex-acp 0.9", got)
		}
	})

	t.Run("AgentClient names nobody when no link has reported an agent", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})

		if got := ps.AgentClient(); got != nil {
			t.Fatalf("AgentClient returned %+v, want nil", got)
		}
	})

	t.Run("SupportsStop is true with only a link attached", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		if ps.SupportsStop() {
			t.Fatal("SupportsStop returned true with nothing attached, want false")
		}
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		if !ps.SupportsStop() {
			t.Fatal("SupportsStop returned false with a link attached, want true")
		}
	})

	t.Run("nothing attached means not connected and nothing published", func(t *testing.T) {
		ps, events := newLinkServer(t)
		ps.refreshConnected()

		if ps.IsAgentConnected() {
			t.Fatal("IsAgentConnected returned true with nothing attached, want false")
		}
		if got := connectedEvents(t, events); len(got) != 0 {
			t.Fatalf("agent.connected events were %v, want none", got)
		}
	})

	t.Run("notifySession never reaches a link, even with a method a link answers", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)

		if ps.notifySession(context.Background(), "acp1:a", "notifications/claude/channel/permission",
			map[string]any{"request_id": "acp1:a:s1:t1", "behavior": "allow"}) {
			t.Fatal("notifySession returned true for a link, want false")
		}
		if tasks, stops, verdicts := link.recorded(); len(tasks)+len(stops)+len(verdicts) != 0 {
			t.Fatalf("the link was called: tasks %v, stops %v, verdicts %v", tasks, stops, verdicts)
		}
	})
}

// A choice made for a native link reaches it by its own call, never as a
// channel method string.
func TestSetAgentReachesALinkByItsOwnCall(t *testing.T) {
	t.Run("model", func(t *testing.T) {
		ps, _ := newLinkServer(t)
		link := &fakeLink{id: "acp1:a"}
		ps.AttachAgentLink(link)
		ps.HandleAgentModels(context.Background(), "acp1:a", agentlink.ModelsReport{
			SessionID: "s1", ConfigID: "model", CurrentModel: "a", CanSet: true,
			Models: []agentlink.Model{{ID: "a"}, {ID: "b"}},
		})

		if err := ps.SetAgentModel(context.Background(), "", "b"); err != nil {
			t.Fatalf("SetAgentModel() = %v, want nil", err)
		}
		if len(link.models) != 1 || link.models[0] != "s1/model/b" {
			t.Fatalf("link models were %v, want [s1/model/b]", link.models)
		}
	})
}
