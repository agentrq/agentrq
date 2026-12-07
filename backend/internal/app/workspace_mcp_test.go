// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// These tests pin the workspace MCP server as an agent meets it: the whole
// app, built the way main builds it, reached over HTTP with the workspace's
// access token. What they assert is what agents get today, wordings and
// quirks included, so the server can move onto controllers without an agent
// noticing.

const (
	pinUserID      int64 = 4_200_001
	pinWorkspaceID int64 = 4_200_002
	// Another workspace of the same account, and its task.
	pinOtherWorkspaceID int64 = 4_200_010
	pinOtherTaskID      int64 = 4_200_011
)

// pinEnv is the app, its database, the workspace's agent and the CRUD events
// the app published.
type pinEnv struct {
	app    *App
	repo   base.Repository
	agent  *pinAgent
	events *crudEvents
}

// newPinEnv builds the app with one account, its workspace, and an agent
// connected to it as clientName, which a real agent's MCP client sends. Each
// of setup changes the workspace before it is stored, and so before the agent
// connects.
func newPinEnv(t *testing.T, clientName string, setup ...func(*model.Workspace)) *pinEnv {
	t.Helper()
	// Projects on, as the default config has them.
	return newPinEnvOn(t, newTestAppProjects(t, "true"), clientName, setup...)
}

// newTestAppProjects is the test app with its projects block read through
// the config, as main reads it, AGENTRQ_PROJECTS_ENABLED being enabled.
func newTestAppProjects(t *testing.T, enabled string) *App {
	t.Helper()
	t.Setenv("AGENTRQ_PROJECTS_ENABLED", enabled)
	return newTestApp(t, func(c *Config) {
		if err := c.ConfigSvc.Populate("projects", &c.Projects); err != nil {
			t.Fatal(err)
		}
		if c.Projects.Enabled != (enabled == "true") {
			t.Fatalf("projects.enabled = %v from %q", c.Projects.Enabled, enabled)
		}
	})
}

// newPinEnvOn is newPinEnv on the app a.
func newPinEnvOn(t *testing.T, a *App, clientName string, setup ...func(*model.Workspace)) *pinEnv {
	t.Helper()
	repo := base.New(a.db)
	ctx := context.Background()
	if _, err := repo.CreateUser(ctx, model.User{ID: pinUserID, Email: "pins@example.com", Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	ws := model.Workspace{ID: pinWorkspaceID, UserID: pinUserID, Name: "Pins", Description: "The pinned workspace"}
	for _, f := range setup {
		f(&ws)
	}
	if _, err := repo.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	env := &pinEnv{app: a, repo: repo, events: recordCRUDEvents(t, a.pubsub)}
	env.agent = connectPinAgent(t, a, pinUserID, pinWorkspaceID, clientName)
	return env
}

// setWorkspace changes the workspace's stored settings.
func (env *pinEnv) setWorkspace(t *testing.T, change func(*model.Workspace)) {
	t.Helper()
	ctx := context.Background()
	ws, err := env.repo.SystemGetWorkspace(ctx, pinWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	change(&ws)
	if _, err := env.repo.UpdateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
}

// otherWorkspaceTask stores a task in another workspace of the same account,
// which the agent must not reach.
func (env *pinEnv) otherWorkspaceTask(t *testing.T) int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := env.repo.SystemGetWorkspace(ctx, pinOtherWorkspaceID); err != nil {
		if _, err := env.repo.CreateWorkspace(ctx, model.Workspace{ID: pinOtherWorkspaceID, UserID: pinUserID, Name: "Elsewhere"}); err != nil {
			t.Fatal(err)
		}
		if _, err := env.repo.CreateTask(ctx, model.Task{ID: pinOtherTaskID, WorkspaceID: pinOtherWorkspaceID, UserID: pinUserID, CreatedBy: "human", Assignee: "agent", Status: "notstarted", Title: "Elsewhere", Body: "Not this workspace's"}); err != nil {
			t.Fatal(err)
		}
	}
	return pinOtherTaskID
}

// create has the agent create a task, and returns its id.
func (env *pinEnv) create(t *testing.T, payload map[string]any) int64 {
	t.Helper()
	text, refused := env.agent.tool("task", "create", payload)
	b62, ok := strings.CutPrefix(text, "task created with id=")
	id := monoflake.IDFromBase62(b62).Int64()
	if refused || !ok || id == 0 || monoflake.ID(id).String() != b62 {
		t.Fatalf("create answered %q (refused: %v)", text, refused)
	}
	return id
}

// row reads a task of the workspace as stored.
func (env *pinEnv) row(t *testing.T, id int64) taskFields {
	t.Helper()
	m, err := env.repo.GetTaskRow(context.Background(), pinWorkspaceID, id, pinUserID)
	if err != nil {
		t.Fatal(err)
	}
	return taskFields{
		WorkspaceID: m.WorkspaceID, UserID: m.UserID,
		CreatedBy: m.CreatedBy, Assignee: m.Assignee, Status: m.Status,
		Title: m.Title, Body: m.Body, CronSchedule: m.CronSchedule,
		AllowAllCommands: m.AllowAllCommands, ClearContext: m.ClearContext,
		EventID: m.EventID, ParentID: m.ParentID, CreatedByWorkspaceID: m.CreatedByWorkspaceID,
		CompletionTriggerType: m.CompletionTriggerType,
		AgentID:               m.AgentID, AgentModelID: m.AgentModelID, AgentEffortID: m.AgentEffortID,
	}
}

// taskFields is a task row without its id, times, attachments and messages.
type taskFields struct {
	WorkspaceID, UserID                     int64
	CreatedBy, Assignee, Status             string
	Title, Body, CronSchedule               string
	AllowAllCommands, ClearContext          bool
	EventID, ParentID, CreatedByWorkspaceID int64
	CompletionTriggerType                   int16
	AgentID, AgentModelID, AgentEffortID    int64
}

// agentTask is a task the agent created with a title and body alone, in a
// workspace with its settings off.
func agentTask(title, body string) taskFields {
	return taskFields{WorkspaceID: pinWorkspaceID, UserID: pinUserID, CreatedBy: "agent", Assignee: "agent", Status: "notstarted", Title: title, Body: body}
}

// step is a row of a task's status history, without its ids and time.
type step struct {
	From, To              model.TaskState
	AgentID, AgentModelID int64
	ByWorkspaceID         int64
}

func (env *pinEnv) history(t *testing.T, taskID int64) []step {
	t.Helper()
	rows, err := env.repo.ListTaskStateTransitions(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	steps := make([]step, len(rows))
	for i, r := range rows {
		steps[i] = step{From: r.FromState, To: r.ToState, AgentID: r.AgentID, AgentModelID: r.AgentModelID, ByWorkspaceID: r.ByWorkspaceID}
	}
	return steps
}

// agentEvent is an event about one of the workspace's resources that its
// agent's call published.
func agentEvent(action entity.Action, resource entity.ResourceType, id int64) entity.CRUDEvent {
	return entity.CRUDEvent{Action: action, WorkspaceID: pinWorkspaceID, UserID: pinUserID, ResourceType: resource, ResourceID: id, Actor: entity.ActorAgent, Origin: entity.OriginMCP}
}

// pinAgent is an MCP client speaking JSON-RPC over the app's HTTP handler.
type pinAgent struct {
	t       *testing.T
	handler http.Handler
	path    string
	token   string
	session string
	lastID  int
	// initialized is what initialize answered.
	initialized json.RawMessage
}

func connectPinAgent(t *testing.T, a *App, userID, workspaceID int64, clientName string) *pinAgent {
	t.Helper()
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	token, err := tokens.CreateMCPToken(monoflake.ID(userID).String(), monoflake.ID(workspaceID).String(), "access")
	if err != nil {
		t.Fatal(err)
	}
	ag := &pinAgent{t: t, handler: a.server.(http.Handler), path: "/mcp/" + monoflake.ID(workspaceID).String(), token: token}
	ag.initialized = ag.call("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": clientName, "version": "1.0.0"},
	})
	if ag.session == "" {
		t.Fatal("initialize opened no session")
	}
	ag.notify("notifications/initialized")
	return ag
}

func (ag *pinAgent) post(body []byte) *httptest.ResponseRecorder {
	ag.t.Helper()
	// localhost: the app answers only the hosts it serves.
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+ag.path, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+ag.token)
	if ag.session != "" {
		req.Header.Set("Mcp-Session-Id", ag.session)
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	}
	w := httptest.NewRecorder()
	ag.handler.ServeHTTP(w, req)
	return w
}

// call sends a request and returns its result, failing on an error answer.
func (ag *pinAgent) call(method string, params any) json.RawMessage {
	ag.t.Helper()
	ag.lastID++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": ag.lastID, "method": method, "params": params})
	if err != nil {
		ag.t.Fatal(err)
	}
	w := ag.post(body)
	if w.Code != http.StatusOK {
		ag.t.Fatalf("%s answered %d: %s", method, w.Code, w.Body.String())
	}
	if id := w.Header().Get("Mcp-Session-Id"); id != "" && ag.session == "" {
		ag.session = id
	}
	want := strconv.Itoa(ag.lastID)
	for _, line := range strings.Split(w.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &msg) != nil || string(msg.ID) != want {
			continue
		}
		if msg.Error != nil {
			ag.t.Fatalf("%s failed: %d %s", method, msg.Error.Code, msg.Error.Message)
		}
		return msg.Result
	}
	ag.t.Fatalf("%s got no answer: %s", method, w.Body.String())
	return nil
}

func (ag *pinAgent) notify(method string, params ...any) {
	ag.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if len(params) > 0 {
		msg["params"] = params[0]
	}
	body, _ := json.Marshal(msg)
	if w := ag.post(body); w.Code != http.StatusAccepted && w.Code != http.StatusOK {
		ag.t.Fatalf("%s answered %d: %s", method, w.Code, w.Body.String())
	}
}

// tool runs one action of a tool and returns the text it answered, and
// whether it answered it as an error.
func (ag *pinAgent) tool(name, action string, payload map[string]any) (string, bool) {
	ag.t.Helper()
	args := map[string]any{"action": action}
	if payload != nil {
		args["payload"] = payload
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(ag.call("tools/call", map[string]any{"name": name, "arguments": args}), &res); err != nil {
		ag.t.Fatal(err)
	}
	var texts []string
	for _, c := range res.Content {
		texts = append(texts, c.Text)
	}
	return strings.Join(texts, "\n"), res.IsError
}

// crudEvents records the CRUD events the app publishes, which it sends from
// goroutines of their own, in no set order.
type crudEvents struct {
	mu  sync.Mutex
	got []entity.CRUDEvent
}

func recordCRUDEvents(t *testing.T, ps pubsub.Service) *crudEvents {
	t.Helper()
	sub, err := ps.Subscribe(context.Background(), pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		t.Fatal(err)
	}
	ev := &crudEvents{}
	go func() {
		for e := range sub.Events {
			if c, ok := e.(entity.CRUDEvent); ok {
				ev.mu.Lock()
				ev.got = append(ev.got, c)
				ev.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		_ = ps.Unsubscribe(context.Background(), pubsub.UnsubscribeRequest{PubSubID: entity.PubSubTopicCRUD, ID: sub.ID})
	})
	return ev
}

// expect waits for the events about one resource to be want, in any order,
// and a little longer for any more, which fail the test.
func (ev *crudEvents) expect(t *testing.T, resourceID int64, want ...entity.CRUDEvent) {
	t.Helper()
	collect := func() []entity.CRUDEvent {
		ev.mu.Lock()
		defer ev.mu.Unlock()
		var got []entity.CRUDEvent
		for _, e := range ev.got {
			if e.ResourceID == resourceID {
				got = append(got, e)
			}
		}
		return got
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(collect()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	got := collect()
	byAction := func(a, b entity.CRUDEvent) int { return int(a.Action) - int(b.Action) }
	slices.SortFunc(got, byAction)
	want = slices.Clone(want)
	slices.SortFunc(want, byAction)
	if !slices.Equal(got, want) {
		t.Errorf("events about %d:\n got %+v\nwant %+v", resourceID, got, want)
	}
}

// liveEvents records what the app sends a browser watching the workspace:
// the events of its stream, as the stream writes them.
type liveEvents struct {
	ch chan []byte
}

func recordLiveEvents(t *testing.T, a *App) *liveEvents {
	t.Helper()
	ch := a.bus.Subscribe(pinWorkspaceID, "")
	t.Cleanup(func() { a.bus.Unsubscribe(pinWorkspaceID, "", ch) })
	return &liveEvents{ch: ch}
}

// updatedAtField is a task's updatedAt in an event. An agent's status change
// writes the task twice, the change and then the agent's name, and an event
// read from the database on another goroutine may come from either side of
// the second write, so the value is masked.
var updatedAtField = regexp.MustCompile(`"updatedAt":"[^"]*"`)

// expect waits for the stream to have carried want since the last call, in
// any order, each with its updatedAt masked as <updatedAt>, and a little
// longer for any more, which fail the test.
func (l *liveEvents) expect(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	take := func(line []byte) {
		data := strings.TrimSuffix(strings.TrimPrefix(string(line), "data: "), "\n\n")
		got = append(got, updatedAtField.ReplaceAllString(data, `"updatedAt":"<updatedAt>"`))
	}
	deadline := time.After(2 * time.Second)
wait:
	for len(got) < len(want) {
		select {
		case line := <-l.ch:
			take(line)
		case <-deadline:
			break wait
		}
	}
	grace := time.After(50 * time.Millisecond)
more:
	for {
		select {
		case line := <-l.ch:
			take(line)
		case <-grace:
			break more
		}
	}
	slices.Sort(got)
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("live events:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

// With Projects off (projects.enabled false) the workspace server lists
// neither project nor issue, and its workspace tool tells of no projects.
func TestWorkspaceMCP_ProjectsOffListsNoProjectTools(t *testing.T) {
	ag := newPinEnvOn(t, newTestAppProjects(t, "false"), "claude-code").agent
	var listed struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(ag.call("tools/list", map[string]any{}), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) == 0 {
		t.Fatal("no tools listed")
	}
	for _, tool := range listed.Tools {
		if tool.Name == "project" || tool.Name == "issue" || strings.Contains(tool.Description, "projects") {
			t.Errorf("Projects off lists %s: %q", tool.Name, tool.Description)
		}
	}
}
