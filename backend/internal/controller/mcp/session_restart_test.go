// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/golang/mock/gomock"
)

// restartRig is a workspace server over HTTP with one ongoing task, and what an
// agent of it does.
type restartRig struct {
	t   *testing.T
	ps  *WorkspaceServer
	url string

	mu    sync.Mutex
	task  entity.Task
	cards int
}

func newRestartRig(t *testing.T, allowAll bool) *restartRig {
	t.Helper()
	settle := restartSettle
	restartSettle = 50 * time.Millisecond
	t.Cleanup(func() { restartSettle = settle }) // after the server is closed
	r := &restartRig{t: t, task: entity.Task{ID: 42, WorkspaceID: 1, Status: "ongoing", Assignee: "agent", AllowAllCommands: allowAll}}
	bus := mock_pubsub.NewMockService(gomock.NewController(t))
	bus.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes()
	read := func(context.Context, int64) (entity.Task, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.task, nil
	}
	r.ps = NewWorkspaceServer(
		1, 0, "user", "http://localhost",
		nil, nil, nil, read,
		func(context.Context, ListTasksFilter) ([]entity.Task, error) {
			task, err := read(nil, 0)
			return []entity.Task{task}, err
		},
		nil,
		func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.cards++
			return int64(700 + r.cards), nil
		},
		nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil,
		auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"}), bus,
	)
	r.ps.SetTasksInHand(func(context.Context, []int64, time.Time, time.Time) ([]entity.TaskInHand, error) {
		task, _ := read(nil, 0)
		return []entity.TaskInHand{{ID: task.ID, WorkspaceID: 1, Status: task.Status, Assignee: task.Assignee, AllowAllCommands: task.AllowAllCommands}}, nil
	})
	srv := httptest.NewServer(r.ps.Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(r.ps.Close)
	r.url = srv.URL
	return r
}

func (r *restartRig) send(ctx context.Context, method, session, body string) *http.Response {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(ctx, method, r.url, strings.NewReader(body))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	if method == http.MethodGet {
		req.Header.Set("Accept", "text/event-stream")
	}
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (r *restartRig) post(session, body string) int {
	r.t.Helper()
	return r.send(context.Background(), http.MethodPost, session, body).StatusCode
}

// start is a client named name starting a session.
func (r *restartRig) start(name string) string {
	r.t.Helper()
	resp := r.send(context.Background(), http.MethodPost, "", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":%q,"version":"1"}}}`, name))
	_, _ = io.ReadAll(resp.Body)
	session := resp.Header.Get("Mcp-Session-Id")
	r.post(session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return session
}

// answers opens a session's push stream and passes on the answers it brings.
func (r *restartRig) answers(session string) <-chan string {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.t.Cleanup(cancel)
	stream := r.send(ctx, http.MethodGet, session, "")
	got := make(chan string, 10)
	go func() {
		for lines := bufio.NewScanner(stream.Body); lines.Scan(); {
			var msg struct {
				Method string
				Params struct {
					RequestID string `json:"request_id"`
					Behavior  string
				}
			}
			data, _ := strings.CutPrefix(lines.Text(), "data: ")
			if json.Unmarshal([]byte(data), &msg) == nil && msg.Method == "notifications/claude/channel/permission" {
				got <- msg.Params.RequestID + " " + msg.Params.Behavior
			}
		}
	}()
	return got
}

// ask is a permission request as the MCP handler passes it on.
func (r *restartRig) ask(session, requestID string) {
	r.ps.HandleCustomNotification(context.Background(), session, permissionRequestJSON(requestID))
}

// lose closes a session as a failed ping does, and has its client hear so.
func (r *restartRig) lose(session string) {
	r.t.Helper()
	for sess := range r.ps.mcpServer.Sessions() {
		if sess.ID() == session {
			_ = sess.Close()
		}
	}
	if code := r.post(session, `{"jsonrpc":"2.0","id":9,"result":{}}`); code != http.StatusNotFound {
		r.t.Fatalf("a POST on the closed session got %d, want 404", code)
	}
}

func wantAnswer(t *testing.T, got <-chan string, want string) {
	t.Helper()
	select {
	case answer := <-got:
		if answer != want {
			t.Fatalf("the agent was told %q, want %q", answer, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the agent was told nothing, want %q", want)
	}
}

func wantNoAnswer(t *testing.T, got <-chan string) {
	t.Helper()
	select {
	case answer := <-got:
		t.Fatalf("the agent was told %q, want nothing", answer)
	case <-time.After(300 * time.Millisecond):
	}
}

// The agent asked while its push stream was gone, so the person was asked, and
// then it had to start a new session: allow-all answers it there.
func TestAllowAllAnswersOnTheSessionThatReplacedTheLostOne(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	if r.cards != 1 {
		t.Fatalf("%d cards, want the person asked while no stream says who asks", r.cards)
	}
	r.lose(old)
	wantAnswer(t, r.answers(r.start(claude)), "abcde allow")
}

// Without allow-all the question goes on waiting, and the person's answer
// reaches the new session.
func TestAPersonsAnswerReachesTheSessionThatReplacedTheLostOne(t *testing.T) {
	r := newRestartRig(t, false)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.lose(old)
	got := r.answers(r.start(claude))
	wantNoAnswer(t, got)
	if err := r.ps.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: 42, RequestID: "abcde", Behavior: "allow"}); err != nil {
		t.Fatalf("the answer was not delivered: %v", err)
	}
	wantAnswer(t, got, "abcde allow")
}

// What was sent on the lost session, and comes in after the new one took over,
// is asked for the new one. One lost before it took anything over passes it on.
func TestARequestThatComesLateOnALostSession(t *testing.T) {
	r := newRestartRig(t, true)
	first := r.start(claude)
	r.ask(first, "early")
	r.lose(first)
	second := r.start(claude)
	r.lose(second)
	third := r.start(claude)
	got := r.answers(third)
	wantAnswer(t, got, "early allow")
	r.ask(first, "late")
	wantAnswer(t, got, "late allow")
	wantNoAnswer(t, got)
}

// A new session is told nothing at first, when its client would drop it, and
// one whose stream ends meanwhile takes over on its next.
func TestANewSessionIsToldOnceItsClientListens(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.lose(old)
	restartSettle = time.Minute
	now := r.start(claude)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if r.ps.streamOpened(ended, now); r.ps.askedBy("abcde") != old {
		t.Fatal("taken over on a stream that had ended")
	}
	restartSettle = 50 * time.Millisecond
	wantAnswer(t, r.answers(now), "abcde allow")

	r.ps.gone = map[string]*goneSession{"lost": {next: "new"}}
	restartSettle = time.Minute
	r.ps.Close()
	if r.ps.takeOverLost(context.Background(), "new") {
		t.Fatal("taken over on a closed server")
	}
}

// Nobody can say whose the new session is: of another client, or of either of
// two that lost theirs. Nor is one that lost its session long ago the one back.
func TestAnotherSessionTakesNothingOver(t *testing.T) {
	for name, tc := range map[string]struct {
		starts string
		then   func(r *restartRig, old string)
	}{
		"another client": {"codex", func(*restartRig, string) {}},
		"one of two": {claude, func(r *restartRig, _ string) {
			r.ps.sessionGone("another", mcp.SessionInfo{ClientName: claude})
		}},
		"too late": {claude, func(r *restartRig, old string) {
			r.ps.gone[old].at = time.Now().Add(-reconnectGrace - time.Second)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRestartRig(t, true)
			old := r.start(claude)
			r.ask(old, "abcde")
			r.lose(old)
			tc.then(r, old)
			wantNoAnswer(t, r.answers(r.start(tc.starts)))
			if got := r.ps.askedBy("abcde"); got != old {
				t.Errorf("the request moved to %q", got)
			}
		})
	}
}

// Everything a session holds goes with it: its task, what it was given and the
// answers it may have missed. Another session's stays, and so does what has an
// id the new session asked something else under: that one's answer would allow
// another command.
func TestWhatASessionThatReplacesALostOneTakesOver(t *testing.T) {
	r := newRestartRig(t, false)
	r.ps.sessionTasks = map[string]int64{"old": 42}
	r.ps.noteHands(func(n *handNotes) { n.given = []givenTask{{id: 42, sessID: "old"}, {id: 43, sessID: "another"}} })
	r.ps.unheard = []*unheardVerdict{{sessID: "old", requestID: "1"}, {sessID: "another", requestID: "1"}, {sessID: "old", requestID: "2"}}
	fileID(r.ps, "old", 42, 700, "3")
	r.ps.calls = append(r.ps.calls,
		&permissionCall{session: "old", p: agentlink.PermissionRequest{RequestID: "2", ToolName: "Bash"}},
		&permissionCall{session: "new", p: agentlink.PermissionRequest{RequestID: "2", ToolName: "Write"}})
	r.ps.sessionGone("old", mcp.SessionInfo{ClientName: claude})
	r.ps.sessionStarted("unnamed", nil)
	r.ps.sessionStarted("new", &agentlink.ClientInfo{Name: claude})
	if got := r.ps.sessionNow("old"); got != "old" {
		t.Errorf("on %q before the client listens", got)
	}
	if !r.ps.takeOverLost(context.Background(), "new") || r.ps.sessionNow("old") != "new" {
		t.Fatal("not taken over")
	}

	if on, _ := r.ps.mappedTask("new"); on != 42 {
		t.Errorf("the new session is on %d, want 42", on)
	}
	if _, ok := r.ps.mappedTask("old"); ok {
		t.Error("the lost session is still on its task")
	}
	if given := r.ps.hands().given; given[0].sessID != "new" || given[1].sessID != "another" {
		t.Errorf("given to %q and %q", given[0].sessID, given[1].sessID)
	}
	var missed, asked []string
	for _, v := range r.ps.unheard {
		missed = append(missed, v.sessID)
	}
	for _, c := range r.ps.calls {
		asked = append(asked, c.session)
	}
	if !slices.Equal(missed, []string{"new", "another", "old"}) {
		t.Errorf("the missed answers are of %v", missed)
	}
	if !slices.Equal(asked, []string{"new", "old", "new"}) {
		t.Errorf("the requests are of %v", asked)
	}

	// The task a session took up itself stays its own.
	r.ps.sessionTasks = map[string]int64{"old": 42, "new": 55}
	r.ps.moveSessionState("old", "new")
	if on, _ := r.ps.mappedTask("new"); on != 55 {
		t.Errorf("the new session is on %d, want 55", on)
	}
}

// Lost sessions are forgotten after a while.
func TestLostSessionsAreForgotten(t *testing.T) {
	ps := &WorkspaceServer{}
	ps.sessionGone("old", mcp.SessionInfo{ClientName: claude})
	at := ps.gone["old"].at
	ps.sessionGone("old", mcp.SessionInfo{ClientName: claude})
	if ps.gone["old"].at != at {
		t.Error("a second 404 counts as another loss")
	}
	ps.gone["old"].at = at.Add(-reconnectGrace - time.Second)
	ps.sessionGone("new", mcp.SessionInfo{ClientName: claude})
	if len(ps.gone) != 1 || ps.gone["new"] == nil {
		t.Errorf("kept %v", ps.gone)
	}
}
