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
	"github.com/golang-jwt/jwt/v5"
	"github.com/golang/mock/gomock"
)

// tokenOf is an agent's token, made for member, at a time of its own.
func tokenOf(member string, minute int) *auth.Claims {
	return &auth.Claims{Member: member, RegisteredClaims: jwt.RegisteredClaims{Subject: "user", ExpiresAt: jwt.NewNumericDate(time.Unix(int64(4e9+60*minute), 0))}}
}

func withToken(token *auth.Claims) context.Context {
	return context.WithValue(context.Background(), auth.CtxKeyMCPClaims, token)
}

// restartRig is a workspace server over HTTP with one ongoing task, and what an
// agent of it does.
type restartRig struct {
	t     *testing.T
	ps    *WorkspaceServer
	url   string
	token *auth.Claims // what its agent presents

	mu    sync.Mutex
	task  entity.Task
	cards int
}

func newRestartRig(t *testing.T, allowAll bool) *restartRig {
	t.Helper()
	settle, within := restartSettle, restartWithin
	restartSettle, restartWithin = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { restartSettle, restartWithin = settle, within }) // after the server is closed
	r := &restartRig{t: t, token: tokenOf("", 1), task: entity.Task{ID: 42, WorkspaceID: 1, Status: "ongoing", Assignee: "agent", AllowAllCommands: allowAll}}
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var token auth.Claims
		_ = json.Unmarshal([]byte(req.Header.Get("X-Claims")), &token)
		r.ps.Handler().ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), auth.CtxKeyMCPClaims, &token)))
	}))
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
	token, _ := json.Marshal(r.token)
	req.Header.Set("X-Claims", string(token))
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
	r.ps.HandleCustomNotification(withToken(r.token), session, permissionRequestJSON(requestID))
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
	case <-time.After(500 * time.Millisecond):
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

// A new session is told nothing at first, when its client would drop it and
// another may still start, and one whose stream ends meanwhile takes over on its
// next.
func TestANewSessionIsToldOnceItsClientListens(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.lose(old)
	now := r.start(claude)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if r.ps.streamOpened(ended, now); r.ps.askedBy("abcde") != old {
		t.Fatal("taken over on a stream that had ended")
	}
	if _, wait := r.ps.replaces(now); wait <= restartSettle || wait > restartWithin {
		t.Fatalf("it waits %v, want until no other may start", wait)
	}
	wantAnswer(t, r.answers(now), "abcde allow")

	r.ps.gone = map[string]*goneSession{"lost": {next: "new"}}
	r.ps.Close()
	if r.ps.takeOverLost(context.Background(), "new") {
		t.Fatal("taken over on a closed server")
	}
}

// Unless it is certain that the new session is the same agent, the question
// stays where it is: nobody is told that it is allowed.
func TestAnotherSessionTakesNothingOver(t *testing.T) {
	start := func(name string) func(*restartRig, string) []string {
		return func(r *restartRig, _ string) []string { return []string{r.start(name)} }
	}
	for name, then := range map[string]func(r *restartRig, old string) (started []string){
		"another client": start("codex"),
		"another member's agent": func(r *restartRig, _ string) []string {
			r.token = tokenOf("member", 1)
			return []string{r.start(claude)}
		},
		"another launch": func(r *restartRig, _ string) []string {
			r.token = tokenOf("", 2)
			return []string{r.start(claude)}
		},
		"no token to tell by": func(r *restartRig, _ string) []string {
			r.token = &auth.Claims{}
			return []string{r.start(claude)}
		},
		"a newcomer with its token, and then itself": func(r *restartRig, _ string) []string {
			return []string{r.start(claude), r.start(claude)}
		},
		"either of two that lost theirs": func(r *restartRig, _ string) []string {
			another := r.start(claude)
			r.lose(another)
			return []string{r.start(claude), r.start(claude)}
		},
		"too late": func(r *restartRig, _ string) []string {
			time.Sleep(restartWithin)
			return []string{r.start(claude)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRestartRig(t, true)
			old := r.start(claude)
			r.ask(old, "abcde")
			r.lose(old)
			for _, session := range then(r, old) {
				wantNoAnswer(t, r.answers(session))
			}
			if got := r.ps.askedBy("abcde"); got != old {
				t.Errorf("the request moved to %q", got)
			}
		})
	}
}

// A session its client reopened is not lost: it keeps its requests, before and
// after another took them over, and what it asks is its own.
func TestALostSessionThatIsBackKeepsItsRequests(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.lose(old)
	another := r.answers(r.start(claude))
	wantAnswer(t, r.answers(old), "abcde allow")
	wantNoAnswer(t, another)

	// Told 404 as it was being reopened, it is on the list and held.
	r.ps.sessionGone(withToken(r.token), old, mcp.SessionInfo{ClientName: claude})
	now := r.start(claude)
	if !r.ps.takeOverLost(context.Background(), now) || r.ps.sessionNow(withToken(r.token), old) != old || len(r.ps.gone) != 0 {
		t.Errorf("a session that is held was taken over: %v", r.ps.gone)
	}
}

// A session id is no credential: who names another's session in a request of
// their own, and is told 404, gets their own request back and not the other's.
func TestNamingAnothersSessionTakesNothingOfIt(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.token = tokenOf("member", 1)
	r.ask(old, "other")
	r.lose(old)
	got := r.answers(r.start(claude))
	wantAnswer(t, got, "other allow")
	wantNoAnswer(t, got)
	if r.ps.askedBy("abcde") != old {
		t.Error("the other's request moved")
	}
	r.token = tokenOf("", 1)
	r.ask(old, "later")
	wantNoAnswer(t, got)
}

// A session takes over the open requests and the answers that may have been
// missed, each asked with its own token, but nothing under an id it asked
// something else under: that answer would allow another command. The tasks the
// lost session was on stay behind, so its own commands are not judged by them.
func TestWhatASessionThatReplacesALostOneTakesOver(t *testing.T) {
	r := newRestartRig(t, false)
	r.ps.sessionTasks = map[string]int64{"old": 42}
	call := func(session, key, requestID, tool string) *permissionCall {
		return &permissionCall{session: session, key: key, p: agentlink.PermissionRequest{RequestID: requestID, ToolName: tool}}
	}
	r.ps.calls = []*permissionCall{
		call("old", "k", "1", "Bash"), call("old", "k", "2", "Bash"), call("old", "other", "3", "Bash"), call("new", "k", "2", "Write"),
	}
	r.ps.unheard = []*unheardVerdict{
		{sessID: "old", requestID: "4", call: call("", "k", "4", "")}, {sessID: "another", requestID: "4", call: call("", "k", "4", "")},
		{sessID: "old", requestID: "2", call: call("", "k", "2", "")}, {sessID: "old", requestID: "5", call: call("", "other", "5", "")},
		{sessID: "old", requestID: "6"},
	}
	r.ps.moveRequests("old", "new", "")
	if r.ps.calls[0].session != "old" {
		t.Fatal("moved with no token to tell by")
	}
	r.ps.moveRequests("old", "new", "k")
	var asked, missed []string
	for _, c := range r.ps.calls {
		asked = append(asked, c.session)
	}
	for _, v := range r.ps.unheard {
		missed = append(missed, v.sessID)
	}
	if !slices.Equal(asked, []string{"new", "old", "old", "new"}) {
		t.Errorf("the requests are of %v", asked)
	}
	if !slices.Equal(missed, []string{"new", "another", "old", "old", "old"}) {
		t.Errorf("the missed answers are of %v", missed)
	}
	if on, ok := r.ps.mappedTask("new"); ok {
		t.Errorf("the new session was put on task %d", on)
	}
}

// Lost sessions are forgotten after a while, and one nobody can be told by is
// not noted.
func TestLostSessionsAreForgotten(t *testing.T) {
	ps, ctx := &WorkspaceServer{}, withToken(tokenOf("", 1))
	ps.sessionGone(context.Background(), "unknown", mcp.SessionInfo{ClientName: claude})
	ps.sessionGone(ctx, "old", mcp.SessionInfo{ClientName: claude})
	ps.sessionStarted(ctx, "unnamed", nil)
	if len(ps.gone) != 1 || ps.gone["old"].next != "" {
		t.Fatalf("noted %v", ps.gone)
	}
	at := ps.gone["old"].at
	ps.sessionGone(ctx, "old", mcp.SessionInfo{ClientName: claude})
	if ps.gone["old"].at != at {
		t.Error("a second 404 counts as another loss")
	}
	ps.gone["old"].at = at.Add(-reconnectGrace - time.Second)
	ps.sessionGone(ctx, "new", mcp.SessionInfo{ClientName: claude})
	if len(ps.gone) != 1 || ps.gone["new"] == nil {
		t.Errorf("kept %v", ps.gone)
	}
}
