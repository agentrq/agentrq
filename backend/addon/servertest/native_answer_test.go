// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// native is a gateway and its agent on one ACP connection.
type native struct {
	s        *Server
	srv      *httptest.Server
	token    string
	ws       *websocket.Conn
	id       string // the connection's
	received int
}

type acpFrame struct {
	Kind         string `json:"agentrqBridge"`
	ConnectionID string
	Resumed      bool
	ID           json.RawMessage
	Method       string
	Params       struct{ SessionID string }
	Result       json.RawMessage
}

func (s *Server) native(userID, workspaceID int64) *native {
	s.t.Helper()
	token, err := s.tokens.CreateMCPToken(monoflake.ID(userID).String(), monoflake.ID(workspaceID).String(), "access")
	s.must(err)
	n := &native{s: s, srv: httptest.NewServer(s), token: token}
	s.t.Cleanup(n.srv.Close)
	n.dial("")
	s.t.Cleanup(func() { _ = n.ws.Close() })
	n.answer(n.call("initialize"), `{"protocolVersion":1,"agentCapabilities":{},"agentInfo":{"name":"servertest","version":"1.0.0"}}`)
	n.answer(n.call("session/new"), `{"sessionId":"s-1"}`)
	return n
}

func (n *native) dial(resume string) {
	n.s.t.Helper()
	h := http.Header{"Authorization": {"Bearer " + n.token}}
	if resume != "" {
		h.Set("X-AgentRQ-Resume", resume)
	}
	d := websocket.Dialer{Subprotocols: []string{"agentrq.bridge.1"}}
	ws, _, err := d.Dial("ws"+strings.TrimPrefix(n.srv.URL, "http")+"/api/acp/v1", h)
	n.s.must(err)
	n.ws = ws
	w := n.read()
	if w.Kind != "welcome" || w.Resumed != (resume != "") {
		n.s.t.Fatalf("welcomed with %+v", w)
	}
	n.id = w.ConnectionID
}

// back resumes the connection after its line was cut.
func (n *native) back() {
	n.s.t.Helper()
	n.dial(fmt.Sprintf("%s:%d", n.id, n.received))
}

func (n *native) read() acpFrame {
	n.s.t.Helper()
	n.s.must(n.ws.SetReadDeadline(time.Now().Add(20 * time.Second)))
	var f acpFrame
	n.s.must(n.ws.ReadJSON(&f))
	if f.Kind == "" {
		n.received++
	}
	return f
}

// call is the server's next call of a method.
func (n *native) call(method string) acpFrame {
	n.s.t.Helper()
	for {
		if f := n.read(); f.Method == method {
			return f
		}
	}
}

func (n *native) write(frame string) {
	n.s.t.Helper()
	n.s.must(n.ws.WriteMessage(websocket.TextMessage, []byte(frame)))
}

func (n *native) answer(f acpFrame, result string) {
	n.s.t.Helper()
	n.write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, f.ID, result))
}

// hears is what the agent is told, in order, up to the answer to its request 7:
// that answer, or the method of a call.
func (n *native) hears() (heard []string) {
	n.s.t.Helper()
	for {
		f := n.read()
		switch {
		case string(f.ID) == "7" && f.Method == "":
			return append(heard, string(f.Result))
		case f.Method != "":
			heard = append(heard, f.Method)
		}
	}
}

// readOn reads on, as a gateway does all the time: it answers the server's pings.
func (n *native) readOn() {
	go func() {
		_ = n.ws.SetReadDeadline(time.Time{})
		for {
			if _, _, err := n.ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
}

const (
	allowed = `{"outcome":{"outcome":"selected","optionId":"yes"}}`
	refused = `{"outcome":{"outcome":"selected","optionId":"no"}}`
)

// away is a task whose native agent asked something just before its line was
// cut.
type away struct {
	t      *testing.T
	s      *Server
	n      *native
	task   model.Task
	path   string // of the task
	asked  model.Message
	params string
}

const awayWorkspace, elsewhere = int64(3001), int64(3002)

func newAway(t *testing.T, onPostgres bool, method, params string) *away {
	t.Helper()
	db := map[string]string{"sqlite": "dsn: file:" + filepath.Join(t.TempDir(), "shared.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"}
	if onPostgres {
		db = map[string]string{"postgres": "enabled: true\ndsn: " + (&Server{t: t}).newPostgres()}
	}
	s := Start(t, Options{Config: db})
	s.AddUser(1, "root")
	s.AddWorkspace(awayWorkspace, 1, "mine")
	s.AddWorkspace(elsewhere, 1, "other")
	a := &away{t: t, s: s, task: model.Task{ID: 77, WorkspaceID: awayWorkspace, UserID: 1, Title: "t", Status: "ongoing", Assignee: "agent"}}
	s.must(s.DB().Create(&a.task).Error)
	a.path = "/workspaces/" + monoflake.ID(awayWorkspace).String() + "/tasks/" + monoflake.ID(a.task.ID).String()
	a.n = s.native(1, awayWorkspace)
	a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"go"}}`)
	a.n.call("session/prompt")
	a.n.write(`{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":` + params + `}`)
	a.until("the card is up", func() bool {
		var ms []model.Message
		s.must(s.DB().Where("task_id = ?", a.task.ID).Find(&ms).Error)
		i := slices.IndexFunc(ms, func(m model.Message) bool { return strings.Contains(string(m.Metadata), "_request") })
		if i >= 0 {
			a.asked = ms[i]
		}
		return i >= 0
	})
	s.must(a.n.ws.Close())
	return a
}

func (a *away) do(method, path, body string) {
	a.t.Helper()
	if code, answer := a.s.Call(1, method, a.path+path, body); code >= 300 {
		a.t.Fatalf("%s %s answered %d %s", method, path, code, answer)
	}
}

func (a *away) until(what string, is func() bool) {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatalf("not yet: %s", what)
		}
	}
}

// card is the request's card as it says now, "" when it is gone.
func (a *away) card() (status string, kept bool) {
	var m model.Message
	if errors.Is(a.s.DB().Take(&m, a.asked.ID).Error, gorm.ErrRecordNotFound) {
		return "", false
	}
	var c struct {
		Status       string
		HeldForAgent bool
	}
	a.s.must(json.Unmarshal(m.Metadata, &c))
	return c.Status, c.HeldForAgent
}

const askToRun = `{"sessionId":"s-1","toolCall":{"toolCallId":"c-1","title":"ls","kind":"execute","rawInput":{"command":"ls"}},
	"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Reject","kind":"reject_once"}]}`

// An approval given while the agent's line was down counts only while its task
// is open: the agent is told what stands as it is back, and its card and its
// tool call say the same.
func TestANativeAgentsApprovalCountsWhileItsTaskIsOpen(t *testing.T) {
	status := func(s string) func(*away) {
		return func(a *away) { a.do(http.MethodPatch, "/status", `{"status":{"value":"`+s+`"}}`) }
	}
	for name, c := range map[string]struct {
		since func(*away)
		heard string
		card  string // "" for one that is gone
		row   string
	}{
		"nothing since": {func(*away) {}, allowed, "allow", "allowed"},
		"a message since": {func(a *away) {
			a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"more"}}`)
		}, allowed, "allow", "allowed"},
		"rejected":               {func(a *away) { a.do(http.MethodPost, "/respond", `{"response":{"action":"reject"}}`) }, refused, "deny", "denied"},
		"completed":              {status("completed"), refused, "deny", "denied"},
		"completed and reopened": {func(a *away) { status("completed")(a); status("ongoing")(a) }, refused, "deny", "denied"},
		"stopped":                {func(a *away) { a.do(http.MethodPost, "/stop", "") }, refused, "deny", "denied"},
		"deleted":                {func(a *away) { a.do(http.MethodDelete, "", "") }, refused, "", ""},
		"moved": {func(a *away) {
			a.do(http.MethodPatch, "/workspace", `{"workspace":{"value":"`+monoflake.ID(elsewhere).String()+`"}}`)
		}, refused, "deny", "denied"},
	} {
		for _, onPostgres := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/postgres=%v", name, onPostgres), func(t *testing.T) {
				a := newAway(t, onPostgres, "session/request_permission", askToRun)
				var card struct{ RequestID string }
				a.s.must(json.Unmarshal(a.asked.Metadata, &card))
				a.do(http.MethodPost, "/permission", `{"requestId":"`+card.RequestID+`","behavior":"allow"}`)
				c.since(a)
				a.n.back()
				if heard := a.n.hears(); len(heard) != 1 || heard[0] != c.heard {
					t.Fatalf("the agent heard %v, want %s", heard, c.heard)
				}
				if name == "stopped" {
					a.n.call("session/cancel") // the end of the turn, after the no
				}
				a.n.readOn()
				a.until("the card says what the agent heard", func() bool {
					status, kept := a.card()
					return status == c.card && !kept
				})
				if c.row != "" {
					a.until("the tool call says so too", func() bool {
						var row model.ToolCall
						a.s.must(a.s.DB().Where("task_id = ?", a.task.ID).Take(&row).Error)
						return row.Status == c.row
					})
				}
			})
		}
	}
}
