// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// workers is an add-on that lets the people in members work on founder's account.
type workers struct {
	founder int64

	mu      sync.Mutex
	members map[int64]bool
}

func (g *workers) lets(ids ...int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.members = map[int64]bool{}
	for _, id := range ids {
		g.members[id] = true
	}
}

func (g *workers) addOn() addon.AddOn {
	return addon.AddOn{Name: "workers", Block: "workers", SignsIn: true, Build: func(h addon.Host) (addon.Parts, error) {
		return addon.Parts{Authn: &addon.Authn{
			Routes:       func(fiber.Router) {},
			Authenticate: h.SignIn.Authenticate,
			LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
			WorksOn: func(_ context.Context, person, account int64) (bool, error) {
				g.mu.Lock()
				defer g.mu.Unlock()
				return account == g.founder && g.members[person], nil
			},
			Shared: func(_ context.Context, account int64) (bool, error) {
				g.mu.Lock()
				defer g.mu.Unlock()
				return account == g.founder && len(g.members) > 0, nil
			},
		}}, nil
	}}
}

// as sends a request as person, working on account.
func (s *Server) as(person, account int64, method, path, body string) (int, string) {
	s.t.Helper()
	return s.send(method, "/api/v1"+path, body, func(r *http.Request) {
		token, err := s.tokens.CreateToken(b62(person), b62(account), "someone@example.com", "", "")
		s.must(err)
		r.AddCookie(&http.Cookie{Name: "at", Value: token})
		r.Header.Set("X-Requested-With", "AgentRQ")
		if person != account {
			r.Header.Set("X-AgentRQ-Page-Account", b62(account))
		}
	})
}

// Every message, answer and status change a signed-in person makes says which
// person it was, and the account's people are named from their accounts: one
// removed keeps their name, and one whose account is deleted leaves none.
func TestWhoDidItIsNamed(t *testing.T) {
	const ada, bo, eve = int64(5001), int64(5002), int64(5003)
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			t.Run(fmt.Sprintf("postgres=%v/servers=%d", onPostgres, servers), func(t *testing.T) {
				db := map[string]string{"sqlite": "dsn: file:" + filepath.Join(t.TempDir(), "shared.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"}
				if onPostgres {
					db = map[string]string{"postgres": "enabled: true\ndsn: " + (&Server{t: t}).newPostgres()}
				}
				g := &workers{founder: ada}
				o := Options{AddOns: keeping(g.addOn()), Config: db}
				s := Start(t, o)
				s.AddUser(ada, "Adaline")
				s.AddUser(bo, "Bohdan")
				s.AddUser(eve, "Evelyn")
				s.AddWorkspace(awayWorkspace, ada, "mine")
				other := s
				if servers == 2 {
					other = Start(t, o)
				}
				g.lets(bo)

				tasks := "/workspaces/" + b62(awayWorkspace) + "/tasks"
				call := func(on *Server, person, account int64, method, path, body string, into any) {
					t.Helper()
					code, answer := on.as(person, account, method, path, body)
					if code >= 300 {
						t.Fatalf("%s %s as %d answered %d %s", method, path, person, code, answer)
					}
					if into != nil {
						if err := json.Unmarshal([]byte(answer), into); err != nil {
							t.Fatalf("%s %s: %v", method, path, err)
						}
					}
				}
				type taskAnswer struct {
					Task struct {
						ID              string
						CreatedByUserID string
						Messages        []struct{ Sender, Text, ByUserID, Metadata any }
					}
					StateTransitions []struct{ ToState, ByUserID string }
				}
				create := func(person int64, assignee, title string) (out taskAnswer) {
					t.Helper()
					call(s, person, ada, http.MethodPost, tasks, `{"task":{"createdBy":"human","assignee":"`+assignee+`","title":"`+title+`","body":"b"}}`, &out)
					if out.Task.CreatedByUserID != b62(person) {
						t.Errorf("%s was created by %q, want %q", title, out.Task.CreatedByUserID, b62(person))
					}
					return out
				}
				task := create(ada, "agent", "hers").Task.ID
				create(bo, "human", "his")
				path := tasks + "/" + task
				call(s, bo, ada, http.MethodPost, "/workspaces", `{"workspace":{"name":"theirs"}}`, nil)
				call(s, bo, ada, http.MethodPatch, path+"/status", `{"status":{"value":"ongoing"}}`, nil)

				var id model.Task
				s.must(s.DB().Where("title = ?", "hers").Take(&id).Error)
				n := s.native(ada, awayWorkspace)
				call(s, bo, ada, http.MethodPost, path+"/respond", `{"response":{"action":"text","text":"go"}}`, nil)
				turn := n.call("session/prompt")
				n.turn = turn.Params.Meta.Turn.Turn

				waits := &away{t: t, s: s}
				card := func(kind string) (m model.Message, request string) {
					t.Helper()
					waits.until("the "+kind+" card is up", func() bool {
						var ms []model.Message
						s.must(s.DB().Where("task_id = ?", id.ID).Order("created_at, id").Find(&ms).Error)
						for _, row := range ms {
							var c struct{ Type, RequestID string }
							_ = json.Unmarshal(row.Metadata, &c)
							if c.Type == kind {
								m, request = row, c.RequestID
								return true
							}
						}
						return false
					})
					return m, request
				}
				answeredBy := func(m model.Message, person int64) {
					t.Helper()
					waits.until(fmt.Sprintf("message %d answered by %d", m.ID, person), func() bool {
						var now model.Message
						s.must(s.DB().Take(&now, m.ID).Error)
						return now.ByUserID == person && now.Sender == "agent"
					})
				}

				// The permission is answered while the agent is away, when a
				// second server takes its turn over.
				n.write(askToRun)
				asked, request := card("permission_request")
				if servers == 2 {
					s.must(n.ws.Close())
				}
				call(s, bo, ada, http.MethodPost, path+"/permission", fmt.Sprintf(`{"requestId":%q,"behavior":"allow"}`, request), nil)
				if servers == 2 {
					n.goOn(other, id.ID, askToRun)
				}
				if heard := n.hears(); heard[len(heard)-1] != allowed {
					t.Fatalf("the agent heard %v", heard)
				}
				answeredBy(asked, bo)
				// The card says which recorded call it asks about.
				var recorded model.ToolCall
				s.must(s.DB().Where("task_id = ?", asked.TaskID).Order("id DESC").Take(&recorded).Error)
				var holds struct{ ToolCallID string }
				s.must(json.Unmarshal(asked.Metadata, &holds))
				if holds.ToolCallID != b62(recorded.ID) {
					t.Errorf("the card names call %q, want %q", holds.ToolCallID, b62(recorded.ID))
				}

				n.write(askWhich)
				asked, request = card("elicitation_request")
				call(other, ada, ada, http.MethodPost, path+"/elicitation", fmt.Sprintf(`{"requestId":%q,"action":"accept","content":{"which":"a"}}`, request), nil)
				answeredBy(asked, ada)
				n.readOn()

				if text, refused := s.Agent(ada, awayWorkspace).Tool("task", "reply", map[string]any{"taskId": task, "text": "done"}); refused {
					t.Fatalf("the agent's reply: %s", text)
				}

				var got taskAnswer
				call(other, ada, ada, http.MethodGet, path, "", &got)
				said := map[any]any{}
				for _, m := range got.Task.Messages {
					said[m.Text] = m.ByUserID
				}
				if said["go"] != b62(bo) || said["done"] != nil {
					t.Errorf("messages by %v", said)
				}
				changed := map[string]bool{}
				for _, tr := range got.StateTransitions {
					changed[tr.ToState+" by "+tr.ByUserID] = true
				}
				if !changed["notstarted by "+b62(ada)] || !changed["ongoing by "+b62(bo)] {
					t.Errorf("status changes %v", changed)
				}

				type person struct {
					ID, Name string
					Former   bool
				}
				people := func() map[string]person {
					t.Helper()
					var out struct{ People []person }
					call(other, ada, ada, http.MethodGet, path+"/people", "", &out)
					named := map[string]person{}
					for _, p := range out.People {
						named[p.ID] = p
					}
					return named
				}
				exported := func() (string, map[string]string) {
					t.Helper()
					code, answer := s.as(ada, ada, http.MethodGet, "/account/export", "")
					if code != http.StatusOK {
						t.Fatalf("export: %d %s", code, answer)
					}
					var out struct {
						Tasks []struct {
							Title, CreatedByName string
							Messages             []struct{ Text, PersonName string }
						}
					}
					zr, err := gzip.NewReader(strings.NewReader(answer))
					s.must(err)
					plain, err := io.ReadAll(zr)
					s.must(err)
					answer = string(plain)
					s.must(json.Unmarshal(plain, &out))
					names := map[string]string{}
					for _, task := range out.Tasks {
						names[task.Title] = task.CreatedByName
						for _, m := range task.Messages {
							names[m.Text] = m.PersonName
						}
					}
					return answer, names
				}

				// Removed from the account, a person keeps their name.
				g.lets()
				if code, answer := s.as(bo, ada, http.MethodGet, path+"/people", ""); code != http.StatusForbidden {
					t.Errorf("a removed person asks for names: %d %s", code, answer)
				}
				if code, answer := s.as(eve, eve, http.MethodGet, path+"/people", ""); code != http.StatusNotFound {
					t.Errorf("an outsider asks for names: %d %s", code, answer)
				}
				if got := people(); got[b62(bo)].Name != "Bohdan" || got[b62(ada)].Name != "Adaline" || len(got) != 2 {
					t.Errorf("people = %v", got)
				}
				if _, names := exported(); names["go"] != "Bohdan" || names["his"] != "Bohdan" || names["hers"] != "Adaline" || names["done"] != "" {
					t.Errorf("exported names %v", names)
				}

				// Once their account is deleted, nothing of them is left.
				if code, answer := s.as(bo, bo, http.MethodDelete, "/account", `{"confirmation":"DELETE ALL MY DATA"}`); code != http.StatusNoContent {
					t.Fatalf("deleting the account: %d %s", code, answer)
				}
				if got := people()[b62(bo)]; got != (person{ID: b62(bo), Former: true}) {
					t.Errorf("a deleted person is %+v", got)
				}
				file, names := exported()
				if names["go"] != "Former member" || names["his"] != "Former member" || strings.Contains(strings.ToLower(file), "bohdan") {
					t.Errorf("exported names %v in %s", names, file)
				}

				theirs := 0
				for _, line := range append(s.Log(), other.Log()...) {
					if line["audit"] == float64(1) && line["user_id"] == b62(bo) {
						if line["account_id"] == b62(ada) {
							theirs++
						} else if line["account_id"] != b62(bo) {
							t.Errorf("an audit line without the account: %v", line)
						}
					}
				}
				if theirs == 0 {
					t.Error("no audit line names the person and the account")
				}
			})
		}
	}
}
