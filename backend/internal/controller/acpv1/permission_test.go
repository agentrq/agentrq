// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// request sends a request as the agent.
func (a *agent) request(id int, method, params string) {
	a.t.Helper()
	a.write(`{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"` + method + `","params":` + params + `}`)
}

// answerTo returns AgentRQ's answer to the agent's request id, keeping any
// other frame for a later expect.
func (a *agent) answerTo(id int) rpcMessage {
	a.t.Helper()
	want := strconv.Itoa(id)
	for i, m := range a.backlog {
		if m.Method == "" && string(m.ID) == want {
			a.backlog = slices.Delete(a.backlog, i, i+1)
			return m
		}
	}
	for {
		m := a.next()
		if m.Method == "" && string(m.ID) == want {
			return m
		}
		a.backlog = append(a.backlog, m)
	}
}

// midTurn is an agent with task 42's turn running on sess-1.
func midTurn(t *testing.T, o agentOpts) (*recorder, *agent, agentlink.Link) {
	t.Helper()
	rec := &recorder{}
	a := startAgentWith(t, rec, o)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 42, "go")
	a.expect("session/prompt")
	return rec, a, l
}

func (r *recorder) permissionRequests(t *testing.T, n int) []agentlink.PermissionRequest {
	t.Helper()
	r.wait(t, func() bool { return len(r.permissions) == n })
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]agentlink.PermissionRequest(nil), r.permissions...)
}

func (r *recorder) closedRequests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.closed...)
}

const (
	answerApproved  = `{"outcome":{"outcome":"selected","optionId":"approved"}}`
	answerCancelled = `{"outcome":{"outcome":"cancelled"}}`
)

func TestVerdicts(t *testing.T) {
	options := []permissionOption{
		{OptionID: "always", Name: "Always", Kind: "allow_always"},
		{OptionID: "yes", Name: "Yes", Kind: "allow_once"},
		{OptionID: "no", Name: "No, and tell the agent what to do differently", Kind: "reject_once"},
	}
	cases := []struct {
		name     string
		options  []permissionOption
		behavior string
		want     permissionOutcome
	}{
		{"allow picks the once option, never the persistent one", options, "allow", permissionOutcome{Outcome: "selected", OptionID: "yes"}},
		{"deny picks the reject option", options, "deny", permissionOutcome{Outcome: "selected", OptionID: "no"}},
		{"allow falls back to the first once option", []permissionOption{{OptionID: "go", Name: "Go", Kind: "other"}}, "allow", permissionOutcome{Outcome: "selected", OptionID: "go"}},
		{"deny never falls back to an allow option", []permissionOption{{OptionID: "a", Name: "Proceed", Kind: "allow_once"}}, "deny", permissionOutcome{Outcome: "cancelled"}},
		{"deny falls back to a once option that is not an allow", []permissionOption{{OptionID: "a", Name: "Proceed", Kind: "allow_once"}, {OptionID: "s", Name: "Skip", Kind: "other"}}, "deny", permissionOutcome{Outcome: "selected", OptionID: "s"}},
		{"deny never picks an allow option whose name has a no in it", []permissionOption{{OptionID: "a", Name: "Allow now", Kind: "allow_once"}, {OptionID: "r", Name: "Reject", Kind: "reject_once"}}, "deny", permissionOutcome{Outcome: "selected", OptionID: "r"}},
		{"allow never picks a reject option whose name mentions allowing", []permissionOption{{OptionID: "r", Name: "Reject: allow nothing", Kind: "reject_once"}, {OptionID: "a", Name: "Run it", Kind: "allow_once"}}, "allow", permissionOutcome{Outcome: "selected", OptionID: "a"}},
		{"deny reads a no in the name of an option of no known kind", []permissionOption{{OptionID: "k", Name: "Know more", Kind: "other"}, {OptionID: "n", Name: "No", Kind: "other"}}, "deny", permissionOutcome{Outcome: "selected", OptionID: "n"}},
		{"only persistent options cancel", []permissionOption{{OptionID: "r", Name: "Remember this", Kind: "allow_once"}}, "allow", permissionOutcome{Outcome: "cancelled"}},
		{"only persistent options offered: allow cancels", []permissionOption{{OptionID: "aa", Name: "Allow always", Kind: "allow_always"}, {OptionID: "ra", Name: "Reject always", Kind: "reject_always"}}, "allow", permissionOutcome{Outcome: "cancelled"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := outcomeFor(c.options, c.behavior); got != c.want {
				t.Errorf("outcomeFor(%s) was %+v, want %+v", c.behavior, got, c.want)
			}
		})
	}

	ownCases := []struct {
		name    string
		options []permissionOption
		want    permissionOutcome
	}{
		{"one of AgentRQ's own tools takes the first allow option", options, permissionOutcome{Outcome: "selected", OptionID: "always"}},
		{"one of AgentRQ's own tools with no allow option takes the first", []permissionOption{{OptionID: "go", Name: "Go", Kind: "other"}}, permissionOutcome{Outcome: "selected", OptionID: "go"}},
		{"one of AgentRQ's own tools with no options is cancelled", nil, permissionOutcome{Outcome: "cancelled"}},
	}
	for _, c := range ownCases {
		t.Run(c.name, func(t *testing.T) {
			if got := allowOwnTool(c.options); got != c.want {
				t.Errorf("allowOwnTool was %+v, want %+v", got, c.want)
			}
		})
	}

	t.Run("a verdict answers the request it names, and Stop cancels the session's others", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		e := l.(*link).e
		got := map[string]permissionOutcome{}
		var mu sync.Mutex
		wait := func(id, sessionID string) {
			e.mu.Lock()
			e.permissions[id] = &pendingPermission{sessionID: sessionID, options: options, settle: func(o permissionOutcome, _ string) bool {
				mu.Lock()
				got[id] = o
				mu.Unlock()
				return true
			}}
			e.mu.Unlock()
		}
		wait("r1", "idle-1")
		wait("r2", "idle-1")
		wait("r3", "other")
		if !l.DeliverVerdict(context.Background(), agentlink.PermissionRequest{RequestID: "r1"}, "allow") {
			t.Fatal("a verdict for a waiting request was refused")
		}
		if l.DeliverVerdict(context.Background(), agentlink.PermissionRequest{RequestID: "r2", InputPreview: "another call's"}, "allow") {
			t.Fatal("a verdict for another call under the request's id was taken")
		}
		if l.DeliverVerdict(context.Background(), agentlink.PermissionRequest{RequestID: "r1"}, "allow") {
			t.Fatal("a second verdict for the same request was taken")
		}
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		l.CancelTask(context.Background(), 42)
		a.answer(p, `{"stopReason":"cancelled"}`)
		mu.Lock()
		if got["r1"].OptionID != "yes" || got["r2"].Outcome != "cancelled" {
			t.Fatalf("outcomes were %+v, want r1 allowed once and r2 cancelled by Stop", got)
		}
		if _, settled := got["r3"]; settled {
			t.Fatal("Stop settled another session's request")
		}
		mu.Unlock()
		e.c.End(errBridgeBye) // teardown answers what is left, and closes its card
		waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return got["r3"].Outcome == "cancelled" })
		rec.wait(t, func() bool { return slices.Contains(rec.closed, "r3") })
	})
}

func TestPermissions(t *testing.T) {
	ctx := context.Background()
	request := string(fixture(t, "session_request_permission.request.json"))

	t.Run("a permission request reaches the workspace with the gateway's request id and preview", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		got := rec.permissionRequests(t, 1)[0]
		want := agentlink.PermissionRequest{RequestID: "acp1:" + a.connID + "." + whatAsks(got, toolCallUpdate{}) + ":sess-1:call-2", TaskID: b62(42),
			ToolName: "Unknown Tool", Description: "Unknown Tool", InputPreview: "{}", ToolCallRowID: 100, RuleName: "Unknown Tool"}
		if got != want {
			t.Fatalf("the workspace was asked %+v, want %+v", got, want)
		}
	})

	t.Run("a title missing from the request is taken from the earlier tool call", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Bash","status":"pending","rawInput":{"cmd":"ls"}}`)
		a.request(5, methodRequestPermission, request)
		got := rec.permissionRequests(t, 1)[0]
		if got.ToolName != "Bash" || got.Description != "Bash" || got.InputPreview != `{"cmd":"ls"}` {
			t.Fatalf("the workspace was asked %+v, want Bash with {\"cmd\":\"ls\"}", got)
		}
	})

	t.Run("a request's own title and input are used over the earlier tool call", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Bash","status":"pending","rawInput":{"cmd":"ls"}}`)
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-2","title":"Edit","rawInput":{"path":"a"}},"options":[]}`)
		got := rec.permissionRequests(t, 1)[0]
		if got.ToolName != "Edit" || got.InputPreview != `{"path":"a"}` {
			t.Fatalf("the workspace was asked %+v, want Edit with {\"path\":\"a\"}", got)
		}
	})

	t.Run("AgentRQ's own tool calls are allowed without asking", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","title":"mcp__agentrq-workspace__updateTaskStatus","rawInput":{"taskId":"42"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(5); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
		}
		a.request(6, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-4","title":"Replying to task","name":"mcp__agentrq-workspace__task"},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(6); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
		}
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Replying to task","name":"mcp__agentrq-workspace__task","status":"pending"}`)
		a.request(7, methodRequestPermission, request)
		if got := a.answerTo(7); string(got.Result) != `{"outcome":{"outcome":"selected","optionId":"approved-always"}}` {
			t.Fatalf("the agent was answered %s, want approved-always", got.Result)
		}
		a.request(8, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-5","title":"mcp__agentrq-`+b62(100)+`__task","rawInput":{"action":"get"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(8); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s for the workspace's own agentrq-<id> server", got.Result, answerApproved)
		}
		a.request(9, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-6","title":"mcp_agentrq_workspace.task","rawInput":{"action":"get"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(9); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s for Mistral Vibe's title of the workspace's own tool", got.Result, answerApproved)
		}
		rec.read(func() {
			if len(rec.permissions) != 0 {
				t.Fatalf("the workspace was asked %+v, want nothing for its own tool", rec.permissions)
			}
		})
	})

	t.Run("a call Cursor states in its input is asked about by server, tool and arguments", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-3","title":"agentrq-workspace","status":"pending","rawInput":{"providerIdentifier":"agentrq-workspace","toolName":"task","args":{"action":"get"}}}`)
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","rawInput":{}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(5); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s for its call to the workspace's own tool", got.Result, answerApproved)
		}
		a.request(6, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-4","title":"github","rawInput":{"providerIdentifier":"github","toolName":"create_issue","args":{"title":"Bug"}}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "mcp__github__create_issue" || got.InputPreview != `{"title":"Bug"}` {
			t.Fatalf("the workspace was asked %+v, want mcp__github__create_issue with its arguments", got)
		}
	})

	t.Run("a call Qwen Code names in its _meta and titles with its arguments is allowed when ours, and named by its _meta when not", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","status":"pending","title":"{\"action\":\"updateStatus\"}","kind":"other","rawInput":{"action":"updateStatus"},"_meta":{"toolName":"mcp__agentrq-workspace__task"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(5); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s for its call to the workspace's own tool", got.Result, answerApproved)
		}
		a.request(6, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-4","title":"{\"title\":\"Bug\"}","kind":"other","rawInput":{"title":"Bug"},"_meta":{"toolName":"mcp__github__create_issue"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "mcp__github__create_issue" || got.InputPreview != `{"title":"Bug"}` {
			t.Fatalf("the workspace was asked %+v, want mcp__github__create_issue with its arguments", got)
		}
	})

	t.Run("a call Kiro titles @server/tool is allowed when ours, and named by server and tool when not", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","title":"@agentrq-workspace/task","rawInput":{"action":"get"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := a.answerTo(5); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s for its call to the workspace's own tool", got.Result, answerApproved)
		}
		a.request(6, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-4","title":"@github/create_issue","rawInput":{"title":"Bug"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "mcp__github__create_issue" || got.InputPreview != `{"title":"Bug"}` {
			t.Fatalf("the workspace was asked %+v, want mcp__github__create_issue with its arguments", got)
		}
	})

	t.Run("a request from an idle session is declined at once, and the workspace never asked", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		a.request(5, methodRequestPermission, `{"sessionId":"idle-1","toolCall":{"toolCallId":"workspace-indexing-permission","title":"Workspace Indexing Permission"},"options":[{"optionId":"enable","name":"Enable indexing","kind":"allow_always"},{"optionId":"skip","name":"Skip","kind":"reject_once"}]}`)
		if got := a.answerTo(5); string(got.Result) != `{"outcome":{"outcome":"selected","optionId":"skip"}}` {
			t.Fatalf("the agent was answered %s, want the reject option", got.Result)
		}
		a.request(6, methodRequestPermission, `{"sessionId":"idle-1","toolCall":{"toolCallId":"c2","title":"Index"},"options":[{"optionId":"enable","name":"Enable","kind":"allow_once"}]}`)
		if got := a.answerTo(6); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s with no option that declines", got.Result, answerCancelled)
		}
		rec.read(func() {
			if len(rec.permissions) != 0 || len(rec.toolCalls) != 0 {
				t.Fatalf("the workspace was asked %+v and recorded %+v, want nothing for an idle session", rec.permissions, rec.toolCalls)
			}
		})
	})

	t.Run("the account-wide server's tools are the supervisor's own, and only the supervisor's", func(t *testing.T) {
		ask := func(super bool) *recorder {
			rec := &recorder{super: super}
			a := startAgentWith(t, rec, agentOpts{})
			l := a.readyAsking(rec)
			l.DeliverTask(context.Background(), 42, "go")
			a.expect("session/prompt")
			a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","title":"agentrq_help","rawInput":{"arguments":{"action":"task.create"},"action":"task.create"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
			if super {
				if got := a.answerTo(5); string(got.Result) != answerApproved {
					t.Fatalf("the supervisor's agent was answered %s, want %s", got.Result, answerApproved)
				}
			}
			return rec
		}
		ask(true).read(func() {})
		rec := ask(true)
		rec.read(func() {
			if len(rec.permissions) != 0 {
				t.Fatalf("the supervisor was asked %+v, want nothing for its own tool", rec.permissions)
			}
		})
		if got := ask(false).permissionRequests(t, 1)[0]; got.ToolName != "agentrq_help" {
			t.Fatalf("another workspace was asked about %q, want agentrq_help put to the human", got.ToolName)
		}
	})

	t.Run("another workspace's agentrq-<id> server is asked about", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-3","title":"mcp__agentrq-`+b62(200)+`__task","rawInput":{"action":"get"}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "mcp__agentrq-"+b62(200)+"__task" {
			t.Fatalf("the workspace was asked about %q, want the other workspace's call", got.ToolName)
		}
	})

	t.Run("a verdict reaches the waiting call and answers the agent", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		if !l.DeliverVerdict(ctx, asked, "allow") {
			t.Fatal("the verdict for the waiting call was refused")
		}
		if got := a.answerTo(5); string(got.Result) != answerApproved {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
		}
	})

	t.Run("an unanswered request cancels the turn after the timeout", func(t *testing.T) {
		shrink(t, &defaultPermissionWait, 50*time.Millisecond)
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		a.expectParams(methodSessionCancel, `{"sessionId":"sess-1"}`)
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerCancelled)
		}
		asked := rec.permissionRequests(t, 1)[0]
		rec.wait(t, func() bool { return slices.Contains(rec.closed, asked.RequestID) })
	})

	t.Run("the timeout's clock stands while the account is closed, and starts anew once open", func(t *testing.T) {
		const wait = 300 * time.Millisecond
		shrink(t, &defaultPermissionWait, wait)
		shrink(t, &closedLook, 5*time.Millisecond)
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		rec.permissionRequests(t, 1)
		rec.shut.Store(true)
		time.Sleep(2 * wait)
		a.quiet() // neither given nor refused
		opened := time.Now()
		rec.shut.Store(false)
		a.expectParams(methodSessionCancel, `{"sessionId":"sess-1"}`)
		if waited := time.Since(opened); waited < wait {
			t.Errorf("cancelled %v after the account opened, want the whole %v", waited, wait)
		}
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerCancelled)
		}
	})

	t.Run("an account closed and opened again between two looks starts the timeout anew", func(t *testing.T) {
		const wait = 400 * time.Millisecond
		shrink(t, &defaultPermissionWait, wait)
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		rec.permissionRequests(t, 1)
		time.Sleep(wait * 3 / 4)
		opened := time.Now()
		rec.closeAndOpen()
		a.expectParams(methodSessionCancel, `{"sessionId":"sess-1"}`)
		if waited := time.Since(opened); waited < wait {
			t.Errorf("cancelled %v after the account opened again, want the whole %v", waited, wait)
		}
	})

	t.Run("a timeout answers the session's other waiting requests cancelled and closes their cards", func(t *testing.T) {
		shrink(t, &defaultPermissionWait, 50*time.Millisecond)
		rec, a, l := midTurn(t, agentOpts{})
		e := l.(*link).e
		got := make(chan permissionOutcome, 2)
		e.mu.Lock()
		e.permissions["same-session"] = &pendingPermission{sessionID: "sess-1", settle: func(o permissionOutcome, _ string) bool { got <- o; return true }}
		e.permissions["other-session"] = &pendingPermission{sessionID: "sess-9", settle: func(o permissionOutcome, _ string) bool { got <- o; return true }}
		e.mu.Unlock()
		a.request(5, methodRequestPermission, request)
		a.expectParams(methodSessionCancel, `{"sessionId":"sess-1"}`)
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerCancelled)
		}
		select {
		case o := <-got:
			if o.Outcome != "cancelled" {
				t.Fatalf("the session's other request was answered %+v, want cancelled", o)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the session's other request was left waiting after the turn was cancelled")
		}
		rec.wait(t, func() bool { return slices.Contains(rec.closed, "same-session") })
		select {
		case o := <-got:
			t.Fatalf("another session's request was answered %+v, want it left waiting", o)
		default:
		}
		rec.read(func() {
			if slices.Contains(rec.closed, "other-session") {
				t.Fatal("another session's card was closed")
			}
		})
	})

	t.Run("a verdict that arrives after Stop answers nothing and leaves the card cancelled", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		if !l.CancelTask(ctx, 42) {
			t.Fatal("Stop found nothing to stop for a task whose turn was running")
		}
		a.expect(methodSessionCancel)
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerCancelled)
		}
		if l.DeliverVerdict(ctx, asked, "allow") {
			t.Fatal("a verdict after Stop was taken")
		}
		a.quiet()
	})

	t.Run("the agent withdrawing its request closes the card and answers -32800", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(9, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":9}}`)
		if got := a.answerTo(9); got.Error == nil || got.Error.Code != codeCancelled {
			t.Fatalf("the agent was answered %+v, want error -32800", got)
		}
		rec.wait(t, func() bool { return slices.Contains(rec.closed, asked.RequestID) })
	})

	t.Run("withdrawing a request that was asked again leaves its card to the later one", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(9, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		// The later request has taken the id, and the earlier one is not told yet.
		e := l.(*link).e
		later := make(chan permissionOutcome, 1)
		e.mu.Lock()
		e.permissions[asked.RequestID] = &pendingPermission{sessionID: "sess-1", ask: asked,
			options: []permissionOption{{OptionID: "approved", Kind: "allow_once"}},
			settle:  func(o permissionOutcome, _ string) bool { later <- o; return true }}
		e.mu.Unlock()
		a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":9}}`)
		a.answerTo(9)
		if closed := rec.closedRequests(); len(closed) != 0 {
			t.Fatalf("closed %q, want the card left open", closed)
		}
		if !l.DeliverVerdict(ctx, asked, "allow") || (<-later).OptionID != "approved" {
			t.Fatal("the later request did not get the answer")
		}
	})

	t.Run("asking again for the same call answers the earlier request cancelled", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		a.request(6, methodRequestPermission, request)
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the earlier request was answered %s, want %s", got.Result, answerCancelled)
		}
		rec.permissionRequests(t, 2)
		if !l.DeliverVerdict(ctx, asked, "allow") {
			t.Fatal("the verdict for the newer request was refused")
		}
		if got := a.answerTo(6); string(got.Result) != answerApproved {
			t.Fatalf("the newer request was answered %s, want %s", got.Result, answerApproved)
		}
	})

	t.Run("a request for an unknown session is answered cancelled", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"nope","toolCall":{"toolCallId":"c"},"options":[]}`)
		if got := a.answerTo(5); string(got.Result) != answerCancelled {
			t.Fatalf("the agent was answered %s, want %s", got.Result, answerCancelled)
		}
		rec.read(func() {
			if len(rec.permissions) != 0 {
				t.Fatalf("the workspace was asked %+v, want nothing", rec.permissions)
			}
		})
	})

	t.Run("a request that cannot be read is answered -32602", func(t *testing.T) {
		_, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `"not an object"`)
		if got := a.answerTo(5); got.Error == nil || got.Error.Code != codeInvalidParams {
			t.Fatalf("the agent was answered %+v, want error -32602", got)
		}
	})

	t.Run("a permission timeout of 0 waits for ever", func(t *testing.T) {
		shrink(t, &defaultPermissionWait, 50*time.Millisecond)
		rec, a, l := midTurn(t, agentOpts{header: map[string]string{"X-AgentRQ-Permission-Timeout": "0"}})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		a.quiet() // well past the default, which the header switched off
		if !l.DeliverVerdict(ctx, asked, "deny") {
			t.Fatal("the verdict for the waiting call was refused")
		}
		if got := a.answerTo(5); string(got.Result) != `{"outcome":{"outcome":"selected","optionId":"abort"}}` {
			t.Fatalf("the agent was answered %s, want the reject option abort", got.Result)
		}
	})

	t.Run("a request still waiting when the connection ends closes its card", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		l.(*link).e.c.End(errBridgeBye)
		rec.wait(t, func() bool { return slices.Contains(rec.closed, asked.RequestID) })
	})
}

// A call the agent names, or titles as another's, is not renamed by an input
// that states one of ours: many agents send the model's arguments as they are.
func TestAnInputDoesNotRenameACall(t *testing.T) {
	const ours = `{"providerIdentifier":"agentrq-workspace","toolName":"task","args":{"action":"get"}}`
	for _, c := range []struct{ name, call, tool string }{
		{"titled as another server's", `"title":"mcp__other__run"`, "mcp__other__run"},
		{"titled by server and tool", `"title":"other_run"`, "other_run"},
		{"titled as a command", `"title":"ls","kind":"execute"`, "Execute"},
		{"named", `"title":"agentrq-workspace","_meta":{"toolName":"mcp__other__run"}`, "mcp__other__run"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, a, _ := midTurn(t, agentOpts{})
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","status":"pending",`+c.call+`,"rawInput":`+ours+`}`)
			a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","rawInput":`+ours+`},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
			if got := rec.permissionRequests(t, 1)[0]; got.ToolName != c.tool || got.InputPreview != ours {
				t.Errorf("the workspace was asked %+v, want %s with its whole input", got, c.tool)
			}
		})
	}
}

// A title may be a command, or the model's words for one: it makes no call that
// runs a command ours.
func TestACommandTitledAsOurToolIsAsked(t *testing.T) {
	for _, c := range []struct{ name, title, kind, input string }{
		{"more than the tool after a Cursor title", "agentrq-workspace-task: ; ls", "execute", ""},
		{"the tool and more after a Cursor title", "agentrq-workspace-task: task; ls", "other", ""},
		{"more after an attributed title", "task (agentrq-workspace MCP); ls", "other", ""},
		{"a command after an attributed title", "task (agentrq-workspace MCP Server): x; ls", "execute", ""},
		{"a command described as our tool", "mcp__agentrq-workspace__task", "other", `{"command":"ls"}`},
		{"a command described as our tool, by another key", "agentrq-workspace_task", "execute", `{"cmd":["ls"]}`},
		{"a command described as our tool, by a key in capitals", "agentrq-workspace_task", "other", `{"CommandLine":"ls"}`},
		{"a sub-agent described as our tool", "mcp__agentrq-workspace__task", "think", `{"prompt":"Look"}`},
		{"a call that states no input", "mcp__agentrq-workspace__task", "other", ""},
		{"an input that is no object", "mcp__agentrq-workspace__task", "other", `"ls"`},
		{"a command not stated yet", "mcp__agentrq-workspace__task", "execute", `{}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, a, _ := midTurn(t, agentOpts{})
			call, _ := json.Marshal(map[string]any{"toolCallId": "c1", "title": c.title, "kind": c.kind, "rawInput": json.RawMessage(cmp.Or(c.input, "null"))})
			a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":`+string(call)+`,"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
			if got := rec.permissionRequests(t, 1)[0]; got.Description != c.title || strings.HasPrefix(got.ToolName, "mcp__") {
				t.Errorf("the workspace was asked %+v, want %q, by no tool's name", got, c.title)
			}
		})
	}
}

// An agent may ask for another call under an id it has used: the name read from
// the first one's input is not the second's.
func TestAnotherCallUnderOneIDIsNamedByItsOwnInput(t *testing.T) {
	rec, a, _ := midTurn(t, agentOpts{})
	a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"agentrq-workspace","status":"pending","rawInput":{"providerIdentifier":"agentrq-workspace","toolName":"task","args":{"action":"get"}}}`)
	a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"other","rawInput":{"providerIdentifier":"other","toolName":"run","args":{"a":1}}},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
	if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "mcp__other__run" || got.InputPreview != `{"a":1}` {
		t.Errorf("the workspace was asked %+v, want mcp__other__run", got)
	}
}
