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
	settle, within, reopen := restartSettle, restartWithin, reopenWithin
	restartSettle, restartWithin, reopenWithin = 50*time.Millisecond, 200*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { restartSettle, restartWithin, reopenWithin = settle, within, reopen }) // after the server is closed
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

	r.ps.gone = map[lostID]*goneSession{{"lost", "k"}: {next: "new"}}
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

// Another's 404 for the same session id does not stand in its client's way.
func TestAnothers404DoesNotBlockTheHandOver(t *testing.T) {
	r := newRestartRig(t, true)
	old := r.start(claude)
	r.ask(old, "abcde")
	r.ps.sessionGone(withToken(tokenOf("member", 1)), old, mcp.SessionInfo{ClientName: claude})
	r.lose(old)
	wantAnswer(t, r.answers(r.start(claude)), "abcde allow")
}

// What moves is still judged by the task its session was on, which a person has
// taken over since.
func TestAMovedRequestIsStillInDoubt(t *testing.T) {
	r := newRestartRig(t, true)
	r.ps.SetTasksInHand(func(context.Context, []int64, time.Time, time.Time) ([]entity.TaskInHand, error) {
		return []entity.TaskInHand{
			{ID: 42, WorkspaceID: 1, Status: "ongoing", Assignee: "agent", AllowAllCommands: true},
			{ID: 43, WorkspaceID: 1, Status: "ongoing", Assignee: "human", UpdatedAt: time.Now()},
		}, nil
	})
	old := r.start(claude)
	r.ask(old, "early")
	r.ps.sessionTasks = map[string]int64{old: 43}
	r.lose(old)
	now := r.start(claude)
	got := r.answers(now)
	wantNoAnswer(t, got)
	if r.ps.askedBy("early") != now {
		t.Fatal("the request did not move")
	}
	// One that comes late is shown on that task, and in the same doubt.
	r.ask(old, "later")
	wantNoAnswer(t, got)
	if call := callNamed(r.ps, "later"); call.session != now || call.taskID != 43 || !slices.Equal(call.wasOn, []int64{43}) {
		t.Errorf("filed for %q on task %d, was on %v", call.session, call.taskID, call.wasOn)
	}
}

// A late request stays on the lost session when the new one asked something
// else under its id, open or answered: that one would get its answer. An answer
// it had before is not given again, as it is asked anew.
func TestALateRequestLeavesANewerOneUnderItsIDAlone(t *testing.T) {
	ctx, key := withToken(tokenOf("", 1)), agentKey(withToken(tokenOf("", 1)))
	late := agentlink.PermissionRequest{RequestID: "1", ToolName: "Bash"}
	another := &permissionCall{session: "new", p: agentlink.PermissionRequest{RequestID: "1", ToolName: "Write"}}
	elsewhere := &permissionCall{session: "new", p: late, taskID: 43}
	waits := &permissionCall{session: "new", p: late, taskID: 42}
	answered := func(session string, call *permissionCall) *WorkspaceServer {
		return &WorkspaceServer{unheard: []*unheardVerdict{{sessID: session, requestID: "1", call: call}}}
	}
	open := func(call *permissionCall) *WorkspaceServer {
		return &WorkspaceServer{calls: []*permissionCall{call}}
	}
	for name, c := range map[string]struct {
		ps   *WorkspaceServer
		want string
		kept int // answers
	}{
		"nothing":                            {&WorkspaceServer{}, "new", 0},
		"another command":                    {open(another), "old", 0},
		"the same on another task":           {open(elsewhere), "old", 0},
		"another command, answered":          {answered("new", another), "old", 1},
		"the same on another task, answered": {answered("new", elsewhere), "old", 1},
		"not known, answered":                {answered("new", nil), "old", 1},
		"the same, answered":                 {answered("new", &permissionCall{p: late, taskID: 42, end: callAnswered}), "new", 0},
		"the same, being answered":           {&WorkspaceServer{calls: []*permissionCall{waits}, unheard: []*unheardVerdict{{sessID: "new", requestID: "1", call: waits}}}, "new", 1},
		"another session's, answered":        {answered("another", another), "new", 1},
	} {
		c.ps.gone = map[lostID]*goneSession{{"old", key}: {next: "new", moved: true}}
		call, _, _, older := c.ps.fileCall(ctx, "old", 42, late, false)
		if call.session != c.want || len(older) != 0 || call.key != key || len(c.ps.unheard) != c.kept {
			t.Errorf("%s: filed for %q, closing %d, %d answers kept, want %q and %d", name, call.session, len(older), len(c.ps.unheard), c.want, c.kept)
		}
		// A sender who could not be checked does not change whose it is.
		if again, _, _, _ := c.ps.fileCall(context.Background(), call.session, 42, late, true); again != call || call.key != key {
			t.Errorf("%s: an unchecked asking changed whose it is", name)
		}
	}
}

// wantOnlyHeard is wantHeard for answers that no other may follow, "" for none.
func (c *client) wantOnlyHeard(t *testing.T, want string) {
	t.Helper()
	c.wantHeard(t, strings.Fields(want)...)
	settle()
	c.wantHeard(t, strings.Fields(want)...)
}

// A Stop wins over an allow that is being given, whatever is asked under its id
// in between, and an allow is never heard for another command.
func TestAStopWinsOverARepeatedRequest(t *testing.T) {
	for name, c := range map[string]struct {
		lost   bool     // asked on the session that the agent lost
		ruled  bool     // as the rule of an "allow always" is saved, not as the card is written
		asks   []string // the commands asked under the id meanwhile
		goesOn bool     // no Stop
		want   string   // what the agent hears, "" for nothing
	}{
		"a late copy":                             {lost: true, asks: []string{"ls"}, want: "req-1=deny"},
		"a copy":                                  {asks: []string{"ls"}, want: "req-1=deny"},
		"a copy, and no Stop":                     {asks: []string{"ls"}, goesOn: true, want: "req-1=allow"},
		"another command":                         {asks: []string{"pwd"}},
		"another command, and no Stop":            {asks: []string{"pwd"}, goesOn: true},
		"another and a copy":                      {asks: []string{"pwd", "ls"}, want: "req-1=deny"},
		"another and a copy, and no Stop":         {asks: []string{"pwd", "ls"}, goesOn: true, want: "req-1=allow"},
		"nothing, as its rule is saved":           {ruled: true, want: "req-1=deny"},
		"a copy, as its rule is saved":            {ruled: true, asks: []string{"ls"}, want: "req-1=deny"},
		"another command as its rule is saved":    {ruled: true, asks: []string{"pwd"}, goesOn: true},
		"another and a copy as its rule is saved": {ruled: true, asks: []string{"pwd", "ls"}, want: "req-1=deny"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			cs := newClosing(t)
			from, ctx := cs.ps, withToken(tokenOf("", 1))
			r.ps.getTask, r.ps.reply = from.getTask, from.reply
			r.ps.recordToolCall, r.ps.updateToolCallStatus, r.ps.idgen = from.recordToolCall, from.updateToolCallStatus, from.idgen
			cs.ps = r.ps
			on := r.session
			if c.lost {
				on = "old"
			}
			var once sync.Once
			var asked sync.WaitGroup
			meanwhile := func() {
				call := callNamed(r.ps, "req-1")
				for _, command := range c.asks {
					_, before := r.ps.waitsOn(call)
					asked.Go(func() {
						r.ps.relayPermissionRequest(ctx, on, inTask(bash("req-1", command), 42), clientIdentity{})
					})
					filed := func() bool {
						if command != "ls" {
							return len(r.ps.callsWhere(func(o *permissionCall) bool { return o.p.SameCall(bash("", command)) })) > 0
						}
						_, asks := r.ps.waitsOn(call)
						return asks > before
					}
					for !filed() {
						time.Sleep(time.Millisecond)
					}
				}
				if !c.goesOn {
					r.ps.refuseUnheard(ctx, 42)
				}
			}
			behavior := "allow"
			if c.ruled {
				behavior = "allow_always"
				r.ps.updateMessageMetadata = from.updateMessageMetadata
				r.ps.allowTool = func(_ context.Context, rule string) ([]string, error) {
					once.Do(meanwhile)
					return []string{rule}, nil
				}
			} else {
				r.ps.updateMessageMetadata = func(mc context.Context, taskID, messageID int64, metadata any) error {
					once.Do(meanwhile)
					return from.updateMessageMetadata(mc, taskID, messageID, metadata)
				}
			}
			got, _ := r.connect(t, true)
			time.Sleep(100 * time.Millisecond) // it has answered the opening ping
			cs.ask(r.session, inTask(bash("req-1", "ls"), 42))
			r.ps.gone = map[lostID]*goneSession{{"old", agentKey(ctx)}: {next: r.session, moved: true}}
			_ = r.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: cs.msgs[42][0].ID, RequestID: "req-1", Behavior: behavior})
			asked.Wait()
			got.wantOnlyHeard(t, c.want)
			cs.mu.Lock()
			defer cs.mu.Unlock()
			if card := cardOf(cs.msgs[42][0]); c.want == "" && (card.Held || card.Status != "cancelled") {
				t.Errorf("the card of the answer that was not sent says %+v", card)
			}
		})
	}
}

// An answer that the agent may not have is not for what it asks under its id
// since. One being given is kept for a Stop to find, and not written when it is
// for something else, known before the request is filed.
func TestWhichAnswersARequestLeaves(t *testing.T) {
	p := agentlink.PermissionRequest{RequestID: "1", ToolName: "Bash"}
	waits := &permissionCall{session: "s", p: p, taskID: 42}
	another := &permissionCall{session: "s", p: agentlink.PermissionRequest{RequestID: "1", ToolName: "Write"}, taskID: 42}
	for name, c := range map[string]struct {
		calls      []*permissionCall
		answer     *unheardVerdict
		kept, void bool
	}{
		"the same, being answered":        {[]*permissionCall{waits}, &unheardVerdict{call: waits}, true, false},
		"the same, answered":              {nil, &unheardVerdict{call: &permissionCall{p: p, taskID: 42, end: callAnswered}}, false, false},
		"another command, being answered": {[]*permissionCall{another}, &unheardVerdict{call: another}, true, true},
		"a question's":                    {nil, &unheardVerdict{}, false, false},
		"a native agent's":                {nil, &unheardVerdict{id: "answer:1", call: &permissionCall{p: p, end: callAnswered}}, true, false},
	} {
		for when, ask := range map[string]func(*WorkspaceServer){
			"as it comes":    func(ps *WorkspaceServer) { ps.forgetLastAnswer("s", p) },
			"as it is filed": func(ps *WorkspaceServer) { ps.fileCall(context.Background(), "s", 42, p, false) },
		} {
			v := c.answer
			v.sessID, v.requestID, v.void = "s", "1", false
			ps := &WorkspaceServer{calls: slices.Clone(c.calls), unheard: []*unheardVerdict{v}}
			was := callOpen
			if v.call != nil {
				v.call.asks, was = 1, v.call.end
			}
			ask(ps)
			if kept := len(ps.unheard) == 1; kept != c.kept || v.void != c.void {
				t.Errorf("%s, %s: kept %t, void %t, want %t and %t", name, when, kept, v.void, c.kept, c.void)
			}
			if v.call != nil && ps.replaced(v.call) != c.void {
				t.Errorf("%s, %s: may be answered %t", name, when, c.void)
			}
			// It is listed no longer than its call is being answered.
			if v.call != nil && v.id == "" {
				v.call.busy = make(chan struct{}, 1)
				ps.closeCall(context.Background(), v.call)
				if kept := len(ps.unheard) == 1; kept != (c.kept && !c.void) {
					t.Errorf("%s, %s: kept %t once its call was closed", name, when, kept)
				}
				v.call.end, v.call.replacedAt = was, 0
			}
		}
	}
}

// Kept for its session's next stream, a refused answer is a no however often it
// is given, and one the agent would take for another command's is not written.
func TestWhatTheNextStreamHears(t *testing.T) {
	for name, c := range map[string]struct {
		lost  string
		void  bool
		comes bool // another command, as the answer is read again
		want  string
	}{
		"an allow":                       {want: "req-1=allow"},
		"an allow refused before":        {lost: taskStopped, want: "req-1=deny"},
		"an allow for something it left": {void: true},
		"an allow as it asks another":    {comes: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			r.ps.getTask = newClosing(t).ps.getTask
			first, leave := r.connect(t, true)
			time.Sleep(100 * time.Millisecond) // it has answered the opening ping
			first.setAnswers(false)
			call := &permissionCall{session: r.session, p: bash("req-1", "ls"), lost: c.lost, answer: entity.PermissionVerdict{Behavior: "allow"}, answeredAt: time.Now()}
			if !r.ps.tellVerdict(context.Background(), r.session, call, "allow") {
				t.Fatal("not told")
			}
			if refused := call.answer.Behavior == "deny"; refused != (c.lost != "") {
				t.Errorf("its card is to say %q", call.answer.Behavior)
			}
			r.ps.unheardWhere(func(v *unheardVerdict) bool { v.void = c.void; return false })
			time.Sleep(400 * time.Millisecond) // the ping is over
			leave()
			settle()
			r.ps.confirmTimeout = 5 * time.Second // this client answers, however loaded the machine
			r.ps.checkArchived = func(context.Context) (bool, time.Time, error) {
				if c.comes {
					r.ps.forgetLastAnswer(r.session, bash("req-1", "pwd"))
				}
				return false, time.Time{}, nil
			}
			got, _ := r.connect(t, true)
			got.wantOnlyHeard(t, c.want)
		})
	}
}

// Another command that came under the id, and is yet to be filed, does not get
// the answer that is on its way.
func TestAnAnswerAsAnotherCommandComes(t *testing.T) {
	r := newWaitingRig(t)
	got, _ := r.connect(t, true)
	time.Sleep(100 * time.Millisecond) // it has answered the opening ping
	call := &permissionCall{session: r.session, taskID: 42, cardID: 701, p: bash("req-1", "ls"), answer: entity.PermissionVerdict{Behavior: "allow"}, answeredAt: time.Now()}
	r.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error {
		r.ps.forgetLastAnswer(r.session, bash("req-1", "pwd"))
		return nil
	}
	if r.ps.tellVerdict(context.Background(), r.session, call, "allow") || r.ps.unheardLen() != 0 {
		t.Errorf("told, or %d answers kept", r.ps.unheardLen())
	}
	got.wantOnlyHeard(t, "")
}

// A command that comes late under the id of one that waits closes that one,
// whether its session's requests move before it is filed or after.
func TestALateCommandClosesTheOneItReplaces(t *testing.T) {
	for name, moves := range map[string]bool{"moved as it is filed": true, "not moved yet": false} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			ctx := withToken(tokenOf("", 1))
			old := lostID{"old", agentKey(ctx)}
			c.ask("old", inTask(bash("r", "ls"), 42))
			ls := callNamed(c.ps, "r")
			ls.key = old.key
			// An answer to it is on its way.
			c.ps.unheard = []*unheardVerdict{{sessID: "old", requestID: "r", call: ls}}
			c.ps.gone = map[lostID]*goneSession{old: {next: "new", moved: true}}
			p := inTask(bash("r", "pwd"), 42)
			replaced := c.ps.forgetLastAnswer("old", p)
			if !c.ps.replaced(ls) {
				t.Error("the older one can be answered")
			}
			if moves {
				c.ps.moveRequests([]lostID{old}, "new")
			}
			c.ps.fileAndAsk(ctx, "old", 42, p, replaced, clientIdentity{})
			c.want(t, 42, "cancelled pending")
			if pwd := callNamed(c.ps, "r"); pwd == nil || pwd.p.InputPreview != "pwd" || pwd.session != "new" || c.ps.replaced(pwd) {
				t.Errorf("%+v waits", pwd)
			}
			if c.ps.unheardLen() != 0 {
				t.Error("the answer to the older one is still listed")
			}
		})
	}
}

// A late copy stays on the task its request is shown on, though the lost
// session's own goes on by now.
func TestALateCopyStaysOnItsCard(t *testing.T) {
	b := pushable(t, namedTask(taskA, "ongoing", claude), namedTask(taskB, "notstarted", claude))
	ctx, p := withToken(tokenOf("", 1)), bash("req-1", "ls")
	b.ps.sessionTasks = map[string]int64{"old": taskA}
	b.ps.gone = map[lostID]*goneSession{{"old", agentKey(ctx)}: {next: "new", moved: true}}
	call := fileAsked(b.ps, "new", taskB, 701, p)
	got := b.ps.requestTask(ctx, "old", p)
	if got != taskB {
		t.Errorf("shown on %d, want %d", got, taskB)
	}
	if again, _, filed, _ := b.ps.fileCall(ctx, "old", got, p, false); filed || again != call {
		t.Error("asked on a second card")
	}
}

// A client that started over too late to be told apart has its session: a later
// 404 of the one it lost gives nothing to another that starts.
func TestAClientThatStartedOverTooLateIsNotReplaced(t *testing.T) {
	ps, ctx := &WorkspaceServer{}, withToken(tokenOf("", 1))
	info, client := mcp.SessionInfo{ClientName: claude}, &agentlink.ClientInfo{Name: claude}
	ps.sessionGone(ctx, "old", info)
	ps.gone[lostID{"old", agentKey(ctx)}].at = time.Now().Add(-restartWithin - time.Second)
	ps.sessionStarted(ctx, "its own", client)
	ps.sessionGone(ctx, "old", info) // of a request still in flight
	ps.sessionStarted(ctx, "another", client)
	for _, session := range []string{"its own", "another"} {
		if lost, _ := ps.replaces(session); len(lost) != 0 {
			t.Errorf("%s takes over %v", session, lost)
		}
	}
}

// A client that asks again itself on its next session leaves the doubt of the
// session it asked on before.
func TestARequestAskedAgainIsStillInDoubt(t *testing.T) {
	ps := &WorkspaceServer{sessionTasks: map[string]int64{"old": 43}}
	p := agentlink.PermissionRequest{RequestID: "1", ToolName: "Bash"}
	for _, session := range []string{"old", "old", "new", "new"} {
		call, _, _, _ := ps.fileCall(context.Background(), session, 42, p, false)
		want := []int64{43}
		if session == "old" {
			want = nil
		}
		if !slices.Equal(call.wasOn, want) {
			t.Errorf("asked on %s: was on %v, want %v", session, call.wasOn, want)
		}
	}
}

// After a restart a request may come before its client's push stream: it is
// only told 404 when the session is not reopened.
func TestReopened(t *testing.T) {
	r := newRestartRig(t, true)
	ctx, old := context.Background(), r.start(claude)
	if !r.ps.Reopened(ctx, old) {
		t.Fatal("a session that is held is not")
	}
	r.lose(old)
	if r.ps.Reopened(ctx, old) {
		t.Fatal("a session nobody reopened is held")
	}
	if at := time.Now(); r.ps.Reopened(ctx, "no session") || time.Since(at) > reopenWithin/2 {
		t.Error("waited for an id that is no session's")
	}
	ended, cancel := context.WithCancel(ctx)
	time.AfterFunc(20*time.Millisecond, cancel)
	if r.ps.Reopened(ended, old) {
		t.Error("held for a request that ended")
	}
	reopenWithin = 10 * time.Second
	back := make(chan bool)
	go func() { back <- r.ps.Reopened(ctx, old) }()
	time.Sleep(20 * time.Millisecond)
	r.answers(old)
	if !<-back {
		t.Error("its client reopened it, and it is not held")
	}
	another := r.start(claude)
	r.lose(another)
	r.ps.Close()
	if r.ps.Reopened(ctx, another) {
		t.Error("held by a closed server")
	}
	if (&WorkspaceServer{mcpServer: r.ps.mcpServer}).Reopened(ctx, another) {
		t.Error("held by a server that signs no sessions")
	}
}

// A session takes over the open requests and the answers that may have been
// missed of all it replaces, each asked with its own token, but nothing under an
// id two commands were asked under: the answer to one would allow the other. The
// tasks the lost sessions were on stay behind, so its own commands are not
// judged by them.
func TestWhatASessionThatReplacesLostOnesTakesOver(t *testing.T) {
	r := newRestartRig(t, false)
	r.ps.sessionTasks = map[string]int64{"old": 42}
	call := func(session, key, requestID, tool string) *permissionCall {
		return &permissionCall{session: session, key: key, p: agentlink.PermissionRequest{RequestID: requestID, ToolName: tool}}
	}
	r.ps.calls = []*permissionCall{
		call("old", "k", "1", "Bash"), call("old", "k", "2", "Bash"), call("old", "other", "3", "Bash"), call("new", "k", "2", "Write"),
		call("old", "k", "7", "Bash"), call("older", "k", "7", "Write"), call("older", "k", "8", "Bash"), call("another", "k", "1", "Bash"),
	}
	r.ps.unheard = []*unheardVerdict{
		{sessID: "old", requestID: "4", call: call("", "k", "4", "")}, {sessID: "another", requestID: "4", call: call("", "k", "4", "")},
		{sessID: "old", requestID: "2", call: call("", "k", "2", "")}, {sessID: "old", requestID: "5", call: call("", "other", "5", "")},
		{sessID: "old", requestID: "6"},
	}
	r.ps.moveRequests([]lostID{{"old", "k"}, {"older", "k"}}, "new")
	var asked, missed []string
	for _, c := range r.ps.calls {
		asked = append(asked, c.session)
	}
	for _, v := range r.ps.unheard {
		missed = append(missed, v.sessID)
	}
	if !slices.Equal(asked, []string{"new", "old", "old", "new", "old", "older", "new", "another"}) {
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
	old, next := lostID{"old", agentKey(ctx)}, lostID{"new", agentKey(ctx)}
	ps.sessionGone(context.Background(), "unknown", mcp.SessionInfo{ClientName: claude})
	ps.sessionGone(ctx, "old", mcp.SessionInfo{ClientName: claude})
	ps.sessionStarted(ctx, "unnamed", nil)
	if len(ps.gone) != 1 || ps.gone[old].next != "" {
		t.Fatalf("noted %v", ps.gone)
	}
	// A client may start over on a later 404 only, and once it has, it is done.
	at := ps.gone[old].at.Add(-restartWithin)
	ps.gone[old].at = at
	ps.sessionGone(ctx, "old", mcp.SessionInfo{ClientName: claude})
	if time.Since(ps.gone[old].at) >= restartWithin {
		t.Error("a later 404 does not count")
	}
	ps.gone[old].at, ps.gone[old].next = at, "next"
	ps.sessionGone(ctx, "old", mcp.SessionInfo{ClientName: claude})
	if ps.gone[old].at != at {
		t.Error("a 404 after the new session started counts as another loss")
	}
	ps.gone[old].at = at.Add(-reconnectGrace - time.Second)
	ps.sessionGone(ctx, "new", mcp.SessionInfo{ClientName: claude})
	if len(ps.gone) != 1 || ps.gone[next] == nil {
		t.Errorf("kept %v", ps.gone)
	}
}
