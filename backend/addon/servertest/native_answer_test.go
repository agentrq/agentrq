// Copyright 2027 Contextual, Inc. https://agentrq.com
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

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// native is a gateway and its agent on one ACP connection.
type native struct {
	s        *Server
	srv      *httptest.Server
	token    string
	ws       *websocket.Conn
	id       string   // the connection's
	turn     string   // the running one's
	opened   acpFrame // the call that opened its first session
	received int
	reading  *websocket.Conn // the one readOn reads
}

type acpFrame struct {
	Kind         string `json:"agentrqBridge"`
	ConnectionID string
	Resumed      bool
	Accepted     bool
	ID           json.RawMessage
	Method       string
	Params       struct {
		SessionID  string
		MCPServers []struct {
			Headers []struct{ Name, Value string }
		}
		Meta struct {
			Turn struct{ Turn string } `json:"agentrq.com/turn"`
		} `json:"_meta"`
	}
	Result json.RawMessage
}

const noTurn = `{"agentrqBridge":"turn"}`

func (s *Server) native(userID, workspaceID int64) *native {
	s.t.Helper()
	token, err := s.tokens.CreateMCPToken(monoflake.ID(userID).String(), "", monoflake.ID(workspaceID).String(), "access")
	s.must(err)
	n := &native{token: token}
	n.connect(s, noTurn)
	n.opened = n.call("session/new")
	n.answer(n.opened, `{"sessionId":"s-1"}`)
	return n
}

// toolsOf is the connection for the workspace's tools the agent opens as it is
// told to for a new session.
func (n *native) toolsOf(opened acpFrame) *Agent {
	n.s.t.Helper()
	a := &Agent{s: n.s, token: n.token, headers: map[string]string{}}
	for _, h := range opened.Params.MCPServers[0].Headers {
		a.headers[h.Name] = h.Value
	}
	a.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "its tools", "version": "1"}})
	return a
}

// connect starts a connection to a server, and offers it the turn its agent is
// in the middle of.
func (n *native) connect(s *Server, offer string) {
	s.t.Helper()
	n.s, n.srv, n.received = s, httptest.NewServer(s), 0
	s.t.Cleanup(n.srv.Close)
	n.dial("")
	s.t.Cleanup(func() { _ = n.ws.Close() })
	n.answer(n.call("initialize"), `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"http":true}},"agentInfo":{"name":"servertest","version":"1.0.0"}}`)
	n.write(offer)
}

// goOn has another server take the running turn over, which asks again.
func (n *native) goOn(s *Server, taskID int64, asks ...string) {
	s.t.Helper()
	n.connect(s, fmt.Sprintf(`{"agentrqBridge":"turn","connectionId":%q,"taskId":%q,"sessionId":"s-1","turn":%q,"session":{}}`, n.id, b62(taskID), n.turn))
	for f := n.read(); f.Kind != "turn"; f = n.read() {
	}
	for _, ask := range asks {
		n.write(ask)
	}
	n.write(`{"jsonrpc":"2.0","method":"agentrq/caughtUp"}`)
}

func (n *native) offer(resume string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{"Authorization": {"Bearer " + n.token}}
	if resume != "" {
		h.Set("X-AgentRQ-Resume", resume)
	}
	d := websocket.Dialer{Subprotocols: []string{"agentrq.bridge.2", "agentrq.bridge.1"}}
	return d.Dial("ws"+strings.TrimPrefix(n.srv.URL, "http")+"/api/acp/v1", h)
}

func (n *native) dial(resume string) {
	n.s.t.Helper()
	ws, _, err := n.offer(resume)
	n.s.must(err)
	n.ws = ws
	w := n.read()
	if w.Kind != "welcome" || w.Resumed != (resume != "") {
		n.s.t.Fatalf("welcomed with %+v", w)
	}
	if resume == "" && n.id == "" {
		n.id = w.ConnectionID
	}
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
// A connection gets one reader, however often this is asked: two of them race.
func (n *native) readOn() {
	ws := n.ws
	if n.reading == ws {
		return
	}
	n.reading = ws
	go func() {
		_ = ws.SetReadDeadline(time.Time{})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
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
	t     *testing.T
	s     *Server
	other *Server // on the same database; nil for one server
	n     *native
	owner int64
	task  model.Task
	path  string // of the task
	asks  string
	asked model.Message // none for a request that a rule allows
	turn  acpFrame      // the running turn's prompt
}

const awayWorkspace, elsewhere = int64(3001), int64(3002)

func newAway(t *testing.T, onPostgres bool, servers int, asks string, rules ...string) *away {
	t.Helper()
	return newAwayOf(t, addon.RootAccountID, onPostgres, servers, asks, rules...)
}

// newAwayOf is newAway in a workspace of owner's.
func newAwayOf(t *testing.T, owner int64, onPostgres bool, servers int, asks string, rules ...string) *away {
	t.Helper()
	a := newAsking(t, owner, onPostgres, servers, asks, rules...)
	a.s.must(a.n.ws.Close())
	time.Sleep(100 * time.Millisecond) // the server sees that the line is cut
	return a
}

// newAsking is newAwayOf with the agent still on line.
func newAsking(t *testing.T, owner int64, onPostgres bool, servers int, asks string, rules ...string) *away {
	t.Helper()
	return newAskingWith(t, nil, owner, onPostgres, servers, asks, rules...)
}

// newAskingWith is newAsking on a server with addOns too.
func newAskingWith(t *testing.T, addOns []addon.AddOn, owner int64, onPostgres bool, servers int, asks string, rules ...string) *away {
	t.Helper()
	db := map[string]string{"sqlite": "dsn: file:" + filepath.Join(t.TempDir(), "shared.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"}
	if onPostgres {
		db = map[string]string{"postgres": "enabled: true\ndsn: " + (&Server{t: t}).newPostgres()}
	}
	o := Options{Config: db, AddOns: addOns}
	if owner != addon.RootAccountID {
		o.AddOns = append([]addon.AddOn{addontest.AccountsAddOn(), addontest.SignInAddOn()}, addOns...)
	}
	s := Start(t, o)
	s.AddUser(addon.RootAccountID, "root")
	if owner != addon.RootAccountID {
		s.AddUser(owner, "owner")
	}
	s.AddWorkspace(awayWorkspace, owner, "mine")
	s.AddWorkspace(elsewhere, owner, "other")
	if len(rules) > 0 {
		list, _ := json.Marshal(rules)
		s.must(s.DB().Model(&model.Workspace{}).Where("id = ?", awayWorkspace).Update("auto_allowed_tools", string(list)).Error)
	}
	a := &away{t: t, s: s, owner: owner, asks: asks, task: model.Task{ID: 77, WorkspaceID: awayWorkspace, UserID: owner, Title: "t", Status: "ongoing", Assignee: "agent"}}
	s.must(s.DB().Create(&a.task).Error)
	if servers == 2 {
		a.other = Start(t, o)
	}
	a.path = "/workspaces/" + b62(awayWorkspace) + "/tasks/" + b62(a.task.ID)
	a.n = s.native(owner, awayWorkspace)
	a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"go"}}`)
	a.turn = a.n.call("session/prompt")
	a.n.turn = a.turn.Params.Meta.Turn.Turn
	a.n.write(asks)
	if len(rules) == 0 {
		a.until("the card is up", func() bool {
			var ms []model.Message
			s.must(s.DB().Where("task_id = ?", a.task.ID).Find(&ms).Error)
			i := slices.IndexFunc(ms, func(m model.Message) bool { return strings.Contains(string(m.Metadata), "_request") })
			if i >= 0 {
				a.asked = ms[i]
			}
			return i >= 0
		})
	}
	return a
}

func (a *away) do(method, path, body string) {
	a.t.Helper()
	if code, answer := a.s.Call(a.owner, method, a.path+path, body); code >= 300 {
		a.t.Fatalf("%s %s answered %d %s", method, path, code, answer)
	}
}

// says answers the card as a person does.
func (a *away) says(path, field, answer string) {
	a.t.Helper()
	var card struct{ RequestID string }
	a.s.must(json.Unmarshal(a.asked.Metadata, &card))
	a.do(http.MethodPost, path, fmt.Sprintf(`{"requestId":%q,%q:%q,"content":{"which":"a"}}`, card.RequestID, field, answer))
}

func (a *away) status(s string) {
	a.t.Helper()
	a.do(http.MethodPatch, "/status", `{"status":{"value":"`+s+`"}}`)
}

func (a *away) until(what string, is func() bool) {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatalf("not yet: %s", what)
		}
	}
}

func (a *away) cardSays(status string) bool {
	var m model.Message
	a.s.must(a.s.DB().Take(&m, a.asked.ID).Error)
	return strings.Contains(string(m.Metadata), `"status":"`+status) || strings.Contains(string(m.Metadata), `"status": "`+status)
}

// back is the agent back on line, on the other server if there is one, and what
// it hears last.
func (a *away) back(want string) {
	a.t.Helper()
	if a.other == nil {
		a.n.back()
	} else {
		a.n.goOn(a.other, a.task.ID, a.asks)
	}
	if heard := a.n.hears(); heard[len(heard)-1] != want || a.other == nil && len(heard) != 1 && heard[0] != "session/cancel" {
		a.t.Fatalf("the agent heard %v, want %s", heard, want)
	}
}

// shows is what the request's card and tool call say once the agent was told,
// "" for one that is gone.
func (a *away) shows(card, row string) {
	// A card closed before another server took the request over stays marked as
	// kept: nobody is to take it.
	a.t.Helper()
	a.n.readOn()
	if a.asked.ID != 0 {
		a.until("the card says "+card, func() bool {
			var m model.Message
			if errors.Is(a.s.DB().Take(&m, a.asked.ID).Error, gorm.ErrRecordNotFound) {
				return card == ""
			}
			var c struct {
				Status       string
				HeldForAgent bool
			}
			a.s.must(json.Unmarshal(m.Metadata, &c))
			return c.Status == card && (!c.HeldForAgent || a.other != nil && !permitted[card])
		})
	}
	if row != "" {
		a.until("the tool call says "+row, func() bool {
			var rows []model.ToolCall
			a.s.must(a.s.DB().Where("task_id = ?", a.task.ID).Find(&rows).Error)
			return len(rows) == 1 && rows[0].Status == row
		})
	}
}

const (
	askToRun = `{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"sessionId":"s-1","toolCall":{"toolCallId":"c-1","title":"ls","kind":"execute","rawInput":{"command":"ls"}},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Reject","kind":"reject_once"}]}}`
	askWhich = `{"jsonrpc":"2.0","id":7,"method":"elicitation/create","params":{"sessionId":"s-1","mode":"form","message":"Which?","requestedSchema":{"type":"object","properties":{"which":{"type":"string"}}}}}`
	chosen   = `{"action":"accept","content":{"which":"a"}}`
	taken    = `{"action":"cancel"}`
	// noTask is the answer to a request that no open task has.
	noTask = `{"outcome":{"outcome":"cancelled"}}`
)

var permitted = map[string]bool{"allow": true, "accept": true}

// since is what becomes of a task between the answer and the agent's return.
var since = map[string]struct {
	do     func(*away)
	counts bool // the answer still does
	gone   bool // with its card
}{
	"nothing":                {func(*away) {}, true, false},
	"a message":              {func(a *away) { a.do(http.MethodPost, "/respond", `{"response":{"action":"text","text":"more"}}`) }, true, false},
	"rejected":               {func(a *away) { a.do(http.MethodPost, "/respond", `{"response":{"action":"reject"}}`) }, false, false},
	"completed":              {func(a *away) { a.status("completed") }, false, false},
	"completed and reopened": {func(a *away) { a.status("completed"); a.status("ongoing") }, false, false},
	"stopped":                {func(a *away) { a.do(http.MethodPost, "/stop", "") }, false, false},
	"deleted":                {func(a *away) { a.do(http.MethodDelete, "", "") }, false, true},
	"moved": {func(a *away) {
		a.do(http.MethodPatch, "/workspace", `{"workspace":{"value":"`+b62(elsewhere)+`"}}`)
	}, false, false},
	"archived and out again": {func(a *away) {
		for _, path := range []string{"/archive", "/unarchive"} {
			if code, answer := a.s.Call(a.owner, http.MethodPost, "/workspaces/"+b62(awayWorkspace)+path, ""); code >= 300 {
				a.t.Fatalf("%s answered %d %s", path, code, answer)
			}
		}
	}, false, false},
	"handed on": {func(a *away) { a.do(http.MethodPost, "/handoff", `{"agent":"another"}`) }, false, false},
}

// An answer given while a native agent's line was down counts only while its
// task is open: the agent is told what stands as it is back, on the server it
// left or on another, and its card and its tool call say the same.
func TestANativeAgentsApprovalCountsWhileItsTaskIsOpen(t *testing.T) {
	for kind, k := range map[string]struct {
		asks        string
		rules       []string
		answer      func(*away)
		yes, no     string // as the agent hears it
		card, back  string // as the card says it
		row, denied string // as the tool call does
	}{
		"allow": {askToRun, nil, func(a *away) { a.says("/permission", "behavior", "allow") }, allowed, refused, "allow", "deny", "allowed", "denied"},
		"allow all": {askToRun, nil, func(a *away) {
			a.do(http.MethodPatch, "/allow_all", `{"allowAll":{"value":true}}`)
			a.until("the request is allowed", func() bool { return a.cardSays("allow") })
		}, allowed, refused, "allow", "deny", "allowed", "denied"},
		"rule":     {askToRun, []string{"ls"}, func(a *away) { time.Sleep(500 * time.Millisecond) }, allowed, refused, "", "", "auto_allowed", "denied"},
		"question": {askWhich, nil, func(a *away) { a.says("/elicitation", "action", "accept") }, chosen, taken, "accept", "cancel", "", ""},
	} {
		for name, c := range since {
			for _, servers := range []int{1, 2} {
				if servers == 2 && (name == "stopped" || name == "handed on" || name == "deleted" || name == "moved" || kind == "rule") {
					continue // no turn is left to take over
				}
				for _, onPostgres := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/servers=%d/postgres=%v", kind, name, servers, onPostgres), func(t *testing.T) {
						a := newAway(t, onPostgres, servers, k.asks, k.rules...)
						k.answer(a)
						if servers == 2 && kind == "question" {
							a.until("the card has the answer", func() bool { return a.cardSays("accept") })
						}
						c.do(a)
						if c.counts {
							a.back(k.yes)
							a.shows(k.card, k.row)
							return
						}
						// Closing and archiving end the turn, so undoing them brings none of
						// it back.
						switch closed := name == "rejected" || name == "completed" || name == "completed and reopened" || name == "archived and out again"; {
						case servers == 1 || !closed:
							a.back(k.no)
						case kind == "question":
							a.n.goOn(a.other, a.task.ID, a.asks) // asked again, in a task of its own
						default:
							a.back(noTask)
						}
						if c.gone {
							a.shows("", "")
						} else if name == "moved" && kind != "question" {
							a.shows("cancelled", "cancelled")
						} else {
							a.shows(k.back, k.denied)
						}
					})
				}
			}
		}
	}
}

// Asked on, the agent is told no when nobody can say what became of its task.
func TestANativeAgentIsToldNoWhenItsTaskCannotBeRead(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a := newAway(t, onPostgres, 1, askToRun)
			a.says("/permission", "behavior", "allow")
			a.s.FailDB(func(op string, tx *gorm.DB) error {
				if op == "query" && tx.Statement.Table == "tasks" {
					return errors.New("the database is away")
				}
				return nil
			})
			a.back(refused)
			a.s.FailDB(nil)
			a.shows("deny", "denied")
		})
	}
}

// Nobody's approval counts once their account is closed: the agent is told no,
// or is let in no more.
func TestANativeAgentsApprovalAndAClosedAccount(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			a := newAwayOf(t, 5, onPostgres, 1, askToRun)
			a.says("/permission", "behavior", "allow")
			if code, body := a.s.Call(a.owner, http.MethodDelete, "/account", `{"confirmation":"DELETE ALL MY DATA"}`); code != http.StatusNoContent {
				t.Fatalf("closing the account answered %d %s", code, body)
			}
			ws, res, err := a.n.offer(fmt.Sprintf("%s:%d", a.n.id, a.n.received))
			if err != nil {
				if res == nil || res.StatusCode != http.StatusUnauthorized {
					t.Fatalf("not let in: %v %v", res, err)
				}
				t.Log("refused")
				return
			}
			defer ws.Close()
			_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
			for {
				_, frame, err := ws.ReadMessage()
				if err != nil {
					return
				}
				if strings.Contains(string(frame), `"optionId":"yes"`) {
					t.Fatalf("the agent was told %s", frame)
				}
			}
		})
	}
}

// A close at the very moment the agent is back: whoever wins, the agent, the
// card and the tool call say the same.
func TestANativeAgentsApprovalAndACloseAtTheSameMoment(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		for i := range 8 {
			t.Run(fmt.Sprintf("postgres=%v/%d", onPostgres, i), func(t *testing.T) {
				a := newAway(t, onPostgres, 1, askToRun)
				a.says("/permission", "behavior", "allow")
				closed := make(chan int, 1)
				go func() {
					time.Sleep(time.Duration(i) * 3 * time.Millisecond)
					code, _ := a.s.Call(a.owner, http.MethodPatch, a.path+"/status", `{"status":{"value":"completed"}}`)
					closed <- code
				}()
				a.n.back()
				heard := a.n.hears()
				a.n.readOn()
				if code := <-closed; code != http.StatusOK {
					t.Fatalf("closing answered %d", code)
				}
				time.Sleep(300 * time.Millisecond) // whatever is still being written
				if heard[len(heard)-1] == allowed {
					a.shows("allow", "allowed")
				} else {
					a.shows("deny", "denied")
				}
			})
		}
	}
}

// A reject and an allow at the same moment, with the agent on line: one is
// first, for everybody, on one server and on two. A reject that was answered
// before the allow was sent always is.
func TestANativeAgentsApprovalAndARejectAtTheSameMoment(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			for _, after := range []int{-1, 0, 1, 2, 3, 5, 8, 11, 15} { // ms; -1 is once it was answered
				t.Run(fmt.Sprintf("postgres=%v/servers=%d/%d", onPostgres, servers, after), func(t *testing.T) {
					a := newAsking(t, addon.RootAccountID, onPostgres, servers, askToRun)
					rejects := a.s
					if servers == 2 {
						rejects = a.other
					}
					rejected := make(chan int, 1)
					go func() {
						code, _ := rejects.Call(a.owner, http.MethodPost, a.path+"/respond", `{"response":{"action":"reject"}}`)
						rejected <- code
					}()
					if after < 0 {
						rejected <- <-rejected
					}
					time.Sleep(time.Duration(after) * time.Millisecond)
					var card struct{ RequestID string }
					a.s.must(json.Unmarshal(a.asked.Metadata, &card))
					said, _ := a.s.Call(a.owner, http.MethodPost, a.path+"/permission", fmt.Sprintf(`{"requestId":%q,"behavior":"allow"}`, card.RequestID))
					heard := a.n.hears()
					a.n.readOn()
					if code := <-rejected; code != http.StatusOK {
						t.Fatalf("rejecting answered %d", code)
					}
					time.Sleep(200 * time.Millisecond) // whatever is still being written
					yes := heard[len(heard)-1] == allowed
					t.Logf("told yes: %v, the person %d", yes, said)
					if after < 0 && yes {
						t.Fatal("allowed after the task was rejected")
					}
					if yes != (said < 300) {
						t.Errorf("the person was answered %d, the agent %v", said, heard)
					}
					if yes {
						a.shows("allow", "allowed")
					} else {
						a.shows("deny", "denied")
					}
				})
			}
		}
	}
}
