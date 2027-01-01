// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// stream is the agent's push stream on a server, whose pings it answers. It
// sends the text of each push.
func (a *Agent) stream(ctx context.Context, on *Server) <-chan string {
	srv := httptest.NewServer(on)
	a.s.t.Cleanup(srv.Close)
	const both = "application/json, text/event-stream"
	request := func(method, accept, body string) (*http.Response, error) {
		r, err := http.NewRequestWithContext(ctx, method, srv.URL+"/mcp/workspace", strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Accept", accept)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+a.token)
		r.Header.Set("Mcp-Session-Id", a.session)
		return srv.Client().Do(r)
	}
	ready, err := request(http.MethodPost, both, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	a.s.must(err)
	ready.Body.Close()
	rs, err := request(http.MethodGet, "text/event-stream", "")
	a.s.must(err)
	if rs.StatusCode != http.StatusOK {
		a.s.t.Fatalf("opening the stream answered %d", rs.StatusCode)
	}
	pushes := make(chan string, 16)
	go func() {
		defer rs.Body.Close()
		lines := bufio.NewScanner(rs.Body)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var m struct {
				ID     json.RawMessage
				Method string
			}
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			if !ok || json.Unmarshal([]byte(data), &m) != nil {
				continue
			}
			if m.Method != "ping" {
				pushes <- data
				continue
			}
			if rs, err := request(http.MethodPost, both, fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, m.ID)); err == nil {
				rs.Body.Close()
			}
		}
	}()
	return pushes
}

// A message sent while the agent's connection is down reaches it once it is
// back, on the server it left or on another one with the same database. One
// written by a server of an earlier release, which knows no such column, waits
// for nobody.
func TestAMessageSentWhileTheAgentWasAway(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			t.Run(fmt.Sprintf("postgres=%v/servers=%d", onPostgres, servers), func(t *testing.T) {
				db := map[string]string{"sqlite": "dsn: file:" + filepath.Join(t.TempDir(), "shared.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"}
				if onPostgres {
					db = map[string]string{"postgres": "enabled: true\ndsn: " + (&Server{t: t}).newPostgres()}
				}
				posted := Start(t, Options{Config: db})
				back := posted
				if servers == 2 {
					back = Start(t, Options{Config: db})
				}
				const ws = int64(3001)
				posted.AddUser(1, "root")
				posted.AddWorkspace(ws, 1, "mine")
				task := model.Task{ID: 77, WorkspaceID: ws, UserID: 1, Title: "t", Status: "ongoing", Assignee: "agent"}
				posted.must(posted.DB().Create(&task).Error)

				agent := posted.Agent(1, ws)
				path := "/workspaces/" + monoflake.ID(ws).String() + "/tasks/" + monoflake.ID(task.ID).String()
				for _, text := range []string{"first words", "second words"} {
					if code, answer := posted.Call(1, http.MethodPost, path+"/respond", `{"response":{"action":"text","text":"`+text+`"}}`); code != http.StatusOK {
						t.Fatalf("sending: %d %s", code, answer)
					}
				}
				posted.must(posted.DB().Omit("WaitsForAgent").Create(&model.Message{ID: 5, TaskID: task.ID, UserID: 1, Sender: "human", Text: "older server's words", CreatedAt: time.Now().Add(-time.Minute)}).Error)
				waiting := func() (n int64) {
					posted.must(posted.DB().Model(&model.Message{}).Where("task_id = ? AND waits_for_agent", task.ID).Count(&n).Error)
					return n
				}
				if n := waiting(); n != 2 {
					t.Fatalf("%d messages wait, want 2", n)
				}

				ctx, away := context.WithCancel(t.Context())
				defer away()
				pushes := agent.stream(ctx, back)
				select {
				case got := <-pushes:
					first, second := strings.Index(got, "first words"), strings.Index(got, "second words")
					if first < 0 || second < first || strings.Contains(got, "older server") {
						t.Fatalf("handed over %s, want the first words and then the second", got)
					}
				case <-time.After(20 * time.Second):
					t.Fatal("the agent was not handed the messages")
				}
				for end := time.Now().Add(20 * time.Second); waiting() != 0; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the messages still wait though the agent has them")
					}
				}
				select {
				case got := <-pushes:
					t.Errorf("then pushed %s, want each once", got)
				case <-time.After(300 * time.Millisecond):
				}
			})
		}
	}
}
