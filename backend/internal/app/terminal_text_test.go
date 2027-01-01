// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/daemon/wire"
)

// standIn is an agentrqd enrolled with a server, its agent running.
type standIn struct {
	ws                     *websocket.Conn
	workspaceID, machineID string
	sessionID              uint64
	controls               chan wire.Control
	disconnected           chan struct{}
}

func (d *standIn) say(t *testing.T, op wire.Op, body any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.ControlFrame(wire.Control{Op: op, Body: b})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ws.WriteMessage(websocket.BinaryMessage, msg); err != nil {
		t.Fatal(err)
	}
}

// ask is a request root's page makes of a.
func ask(t *testing.T, a *App, method, path string, body, into any) int {
	t.Helper()
	status, out := signedIn(t, a, rootaccount.ID, method, "/api/v1"+path, body)
	if into != nil && status < 300 {
		if err := json.Unmarshal([]byte(out), into); err != nil {
			t.Fatalf("%s %s = %d %s", method, path, status, out)
		}
	}
	return status
}

// runAgent enrols a stand-in agentrqd with a, and launches an agent on it.
func runAgent(t *testing.T, a *App) *standIn {
	t.Helper()
	srv := httptest.NewServer(a.server.(http.Handler))
	t.Cleanup(srv.Close)
	var ws struct{ Workspace struct{ ID string } }
	if st := ask(t, a, http.MethodPost, "/workspaces", map[string]any{"workspace": map[string]any{"name": "w"}}, &ws); st >= 300 {
		t.Fatalf("workspace: %d", st)
	}
	var code struct{ Code string }
	if st := ask(t, a, http.MethodPost, "/machines/codes", map[string]any{}, &code); st >= 300 {
		t.Fatalf("code: %d", st)
	}
	rec := asRequest(a, http.MethodPost, "/api/v1/machines/enroll", `{"code":"`+code.Code+`","name":"box"}`, nil)
	var enrolled struct{ MachineID, UserID, MachineToken string }
	if err := json.Unmarshal(rec.Body.Bytes(), &enrolled); err != nil || enrolled.MachineToken == "" {
		t.Fatalf("enrol = %d %s", rec.Code, rec.Body)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/daemon/connect", http.Header{
		"Authorization": {"Bearer " + enrolled.MachineToken}, "X-Agentrq-Machine-Id": {enrolled.MachineID}, "X-Agentrq-User-Id": {enrolled.UserID}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	d := &standIn{ws: conn, workspaceID: ws.Workspace.ID, machineID: enrolled.MachineID, controls: make(chan wire.Control, 64)}
	d.disconnected = make(chan struct{})
	go func() {
		defer close(d.disconnected)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if f, err := wire.Decode(msg); err == nil && f.Type == wire.TypeControl {
				if c, err := wire.ParseControl(f); err == nil {
					d.controls <- c
				}
			}
		}
	}()
	d.say(t, wire.OpHello, wire.Hello{Version: wire.MinRemoteControlVersion})

	var launched struct{ Session struct{ ID string } }
	eventually(t, "the agent was never launched", func() bool {
		return ask(t, a, http.MethodPost, "/workspaces/"+d.workspaceID+"/agent",
			map[string]any{"machineId": d.machineID, "kind": "claude-code"}, &launched) < 300
	})
	d.sessionID = uint64(monoflake.IDFromBase62(launched.Session.ID).Int64())
	d.say(t, wire.OpSessionState, wire.SessionState{SessionID: d.sessionID, State: "running"})
	return d
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// waitEnded waits until the server has taken the agent's end: its session is
// removed then.
func waitEnded(t *testing.T, a *App, d *standIn) {
	t.Helper()
	eventually(t, "the agent's end was never taken", func() bool {
		return ask(t, a, http.MethodGet, "/sessions/"+monoflake.ID(d.sessionID).String(), nil, nil) == http.StatusNotFound
	})
}

type shownText struct{ Question, QuestionSessionID, Screen, ScreenSessionID, ScreenAt string }

func pageText(t *testing.T, a *App, d *standIn) shownText {
	t.Helper()
	var got shownText
	if st := ask(t, a, http.MethodGet, "/workspaces/"+d.workspaceID+"/terminal-text", nil, &got); st != http.StatusOK {
		t.Fatalf("terminal text: %d", st)
	}
	return got
}

const theQuestion = "Bash command\nrm -rf build/\nDo you want to proceed?\n❯ 1. Yes"

// The text of a question and the last screen travel from agentrqd to the
// page, and go when the machine is removed.
func TestTheTerminalTextReachesThePageAndGoesWithTheMachine(t *testing.T) {
	a := newTestApp(t)
	d := runAgent(t, a)
	if got := pageText(t, a, d); got != (shownText{}) {
		t.Errorf("before anything: %+v", got)
	}

	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID, Asking: true, Question: theQuestion})
	eventually(t, "the question never reached the page", func() bool { return pageText(t, a, d).Question == theQuestion })
	if got := pageText(t, a, d).QuestionSessionID; got != monoflake.ID(d.sessionID).String() {
		t.Errorf("session = %q", got)
	}

	// Answered, then stopped: the screen is what is left.
	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID})
	eventually(t, "an answered question stayed", func() bool { return pageText(t, a, d).Question == "" })
	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID, Asking: true, Question: theQuestion})
	d.say(t, wire.OpSessionScreen, wire.SessionScreen{SessionID: d.sessionID, Text: "Goodbye"})
	d.say(t, wire.OpSessionState, wire.SessionState{SessionID: d.sessionID, State: "exited"})
	waitEnded(t, a, d)
	if got := pageText(t, a, d); got.Screen != "Goodbye" || got.Question != "" || got.ScreenAt == "" {
		t.Errorf("after the stop: %+v", got)
	}

	if st := ask(t, a, http.MethodDelete, "/machines/"+d.machineID, nil, nil); st >= 300 {
		t.Fatalf("removing the machine: %d", st)
	}
	if got := pageText(t, a, d); got != (shownText{}) {
		t.Errorf("after the machine went: %+v", got)
	}
}

// Disabling the machine is losing the terminal too.
func TestADisabledMachinesTextGoes(t *testing.T) {
	a := newTestApp(t)
	d := runAgent(t, a)
	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID, Asking: true, Question: theQuestion})
	eventually(t, "the question never reached the page", func() bool { return pageText(t, a, d).Question != "" })
	if st := ask(t, a, http.MethodPatch, "/machines/"+d.machineID, map[string]any{"enabled": false}, nil); st >= 300 {
		t.Fatalf("disabling: %d", st)
	}
	if st := ask(t, a, http.MethodPatch, "/machines/"+d.machineID, map[string]any{"enabled": true}, nil); st >= 300 {
		t.Fatalf("enabling: %d", st)
	}
	// Enabled again, what was held before is not there again.
	if got := pageText(t, a, d); got != (shownText{}) {
		t.Errorf("after disabling: %+v", got)
	}
}

// inDatabase names the columns of the database at dsn that hold needle.
func inDatabase(t *testing.T, dsn, needle string) []string {
	t.Helper()
	db := openPostgres(t, dsn)
	var columns []struct{ TableName, ColumnName string }
	if err := db.Raw(`SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = 'public'`).Scan(&columns).Error; err != nil || len(columns) == 0 {
		t.Fatalf("columns: %v", err)
	}
	var found []string
	for _, c := range columns {
		var n int64
		// Names the database itself gave.
		if err := db.Raw(fmt.Sprintf(`SELECT count(*) FROM %q WHERE %q::text LIKE ?`, c.TableName, c.ColumnName), "%"+needle+"%").Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			found = append(found, c.TableName+"."+c.ColumnName)
		}
	}
	return found
}

// onOneServerOnly shows a question to a, which holds the machine, and checks
// b, on the same database, shows the waiting alone: the text crosses no
// database and no event.
func onOneServerOnly(t *testing.T, dsn string, a, b *App) {
	t.Helper()
	d := runAgent(t, a)
	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID, Asking: true, Question: theQuestion})
	eventually(t, "the server with the machine never showed the question", func() bool { return pageText(t, a, d).Question == theQuestion })
	eventually(t, "the other server never saw it waiting", func() bool {
		var ws struct{ Workspace struct{ AgentAsking bool } }
		ask(t, b, http.MethodGet, "/workspaces/"+d.workspaceID, nil, &ws)
		return ws.Workspace.AgentAsking
	})
	if got := pageText(t, b, d); got != (shownText{}) {
		t.Errorf("the other server shows %+v", got)
	}
	d.say(t, wire.OpSessionScreen, wire.SessionScreen{SessionID: d.sessionID, Text: "Goodbye rm -rf build/"})
	d.say(t, wire.OpSessionState, wire.SessionState{SessionID: d.sessionID, State: "exited"})
	waitEnded(t, a, d)
	if pageText(t, a, d).Screen == "" {
		t.Error("the last screen is not shown")
	}
	if got := pageText(t, b, d); got != (shownText{}) {
		t.Errorf("the other server shows %+v", got)
	}
	if found := inDatabase(t, dsn, "rm -rf build"); len(found) != 0 {
		t.Errorf("the database holds the terminal's text in %v", found)
	}
}

func TestPGTwoServersShowTheTerminalTextOnlyWhereTheMachineIs(t *testing.T) {
	dsn := freshPostgres(t)
	a := newTestApp(t, onPostgres(t, dsn, sqliteOff), func(c *Config) { c.Idgen.Node = 7 })
	b := newTestApp(t, onPostgres(t, dsn, sqliteOff), func(c *Config) { c.Idgen.Node = 8 })
	onOneServerOnly(t, dsn, a, b)
}

// In a cluster the proxy sends an account's pages and its agentrqd to one
// instance, which holds the text; no instance asks another for it.
func TestPGAClusterShowsTheTerminalTextOnTheInstanceWithTheMachine(t *testing.T) {
	dsn, a, b := terminalCluster(t)
	onOneServerOnly(t, dsn, a, b)
}

func terminalCluster(t *testing.T) (string, *App, *App) {
	t.Helper()
	dsn := freshPostgres(t)
	a := newTestApp(t, clusterOn(t, freeAddr(t)), onPostgres(t, dsn, sqliteOff))
	b := newTestApp(t, clusterOn(t, freeAddr(t)), onPostgres(t, dsn, sqliteOff), func(c *Config) {
		c.Idgen.Node, c.Cluster.InstanceID, c.Cluster.UpstreamAddr = 8, "agentrq-1", "127.0.0.1:8081"
	})
	for _, n := range []*App{a, b} {
		waitMembers(t, 30*time.Second, "both instances serving", func() bool { return !n.cluster.accounts.Fenced() })
		waitUntil(t, "the listener", func() bool { return clusterMetric(n, "agentrq_cluster_notify_listening") == 1 })
	}
	return dsn, a, b
}

func TestPGClusterRevokesAnIdleMachineOnAnotherServer(t *testing.T) {
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			_, a, b := terminalCluster(t)
			d := runAgent(t, a)
			var body any
			if method == http.MethodPatch {
				body = map[string]any{"enabled": false}
			}
			if st := ask(t, b, method, "/machines/"+d.machineID, body, nil); st >= 300 {
				t.Fatalf("%s machine: %d", method, st)
			}
			select {
			case <-d.disconnected:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s left the other server's socket open", method)
			}
		})
	}
}

// A daemon whose connection here ended may be connected to another server now.
func TestAQuestionGoesWithTheDaemonsConnection(t *testing.T) {
	a := newTestApp(t)
	d := runAgent(t, a)
	d.say(t, wire.OpSessionAsking, wire.SessionAsking{SessionID: d.sessionID, Asking: true, Question: theQuestion})
	eventually(t, "the question never reached the page", func() bool { return pageText(t, a, d).Question == theQuestion })

	_ = d.ws.Close()
	eventually(t, "the question stayed after the connection ended", func() bool { return pageText(t, a, d).Question == "" })
}
