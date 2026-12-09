// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The API as openapi.yaml describes it, checked against the real server: each
// call below goes to the app main builds, and its request and its answer are
// validated against the document — the status among the documented ones, the
// body against its schema. A field renamed, dropped or retyped on either side
// fails here, in CI, rather than in a client generated from the document.
//
// TestOpenAPIDocumentsEveryRoute keeps the document's routes and the server's
// in step; this keeps what they say in step.

// contractHost is where the document's server is put, so its router matches.
const contractHost = "http://localhost"

type contractClient struct {
	t       *testing.T
	handler http.Handler
	router  routers.Router
	doc     *openapi3.T
	cookie  string
	seen    map[string]bool
}

func newContractClient(t *testing.T) *contractClient {
	t.Helper()
	a := newTestApp(t)
	// newTestApp works from cmd/server.
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../openapi.yaml")
	if err != nil {
		t.Fatalf("openapi.yaml: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("openapi.yaml is not a valid document: %v", err)
	}
	doc.Servers = openapi3.Servers{{URL: contractHost + "/api/v1"}}
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}

	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	const userID = int64(482467435371298817)
	if err := db.Create(&model.User{ID: userID, Email: "contract@example.com", Name: "Contract"}).Error; err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(userID).String(), "contract@example.com", "Contract", "")
	if err != nil {
		t.Fatal(err)
	}
	return &contractClient{t: t, handler: a.server.(http.Handler), router: router, doc: doc, cookie: token, seen: map[string]bool{}}
}

// call sends method path (under /api/v1) with body as JSON, validates both
// ends against the document, and returns the answer's status and body.
func (c *contractClient) call(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, contractHost+"/api/v1"+path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: "at", Value: c.cookie})

	route, params, err := c.router.FindRoute(req)
	if err != nil {
		c.t.Errorf("%s %s: not in openapi.yaml: %v", method, path, err)
		return 0, nil
	}
	c.seen[method+" "+route.Path] = true
	in := &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, MultiError: true}}
	if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
		c.t.Errorf("%s %s: the request does not match openapi.yaml: %v", method, path, err)
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))

	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := rec.Result()
	got, _ := io.ReadAll(res.Body)
	out := &openapi3filter.ResponseValidationInput{RequestValidationInput: in, Status: res.StatusCode, Header: res.Header,
		Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true}}
	out.SetBodyBytes(got)
	if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
		c.t.Errorf("%s %s answered %d, which does not match openapi.yaml: %v\nbody: %s", method, path, res.StatusCode, err, clip(got))
	}
	return res.StatusCode, got
}

// expect is call, failing the test unless the status is want.
func (c *contractClient) expect(want int, method, path string, body any) []byte {
	c.t.Helper()
	status, got := c.call(method, path, body)
	if status != want {
		c.t.Errorf("%s %s answered %d, want %d: %s", method, path, status, want, clip(got))
	}
	return got
}

func clip(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "…"
	}
	return string(b)
}

// field reads a string at a dotted path of a JSON object, such as "task.id".
func field(t *testing.T, raw []byte, path string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("no %s in %s", path, clip(raw))
		}
		v = m[k]
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s is not a string in %s", path, clip(raw))
	}
	return s
}

// number reads a number at a dotted path of a JSON object, such as "doc.version".
func number(t *testing.T, raw []byte, path string) float64 {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("no %s in %s", path, clip(raw))
		}
		v = m[k]
	}
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("%s is not a number in %s", path, clip(raw))
	}
	return n
}

// contractSkippedGets are listed GETs this test does not call: a redirect to
// a provider that is not configured here, or a stream that never ends.
var contractSkippedGets = map[string]string{
	"/auth/google/login":    "redirects to a provider",
	"/auth/google/callback": "a provider's callback",
	"/auth/github/login":    "redirects to a provider",
	"/auth/github/callback": "a provider's callback",
	"/browser/connect":      "a WebSocket",
	"/events/stream":        "an endless stream",
	"/push/subscription":    "needs a push endpoint registered first",
}

func TestOpenAPIContract(t *testing.T) {
	// A webhook's endpoint, which answers a check with its challenge.
	t.Setenv("AGENTRQ_WEBHOOKS_ALLOW_PRIVATE_NETWORKS", "true")
	receiver := newPrivateServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Data struct {
				Challenge string `json:"challenge"`
			} `json:"data"`
		}
		_ = json.NewDecoder(r.Body).Decode(&v)
		_, _ = w.Write([]byte(v.Data.Challenge))
	}))
	c := newContractClient(t)

	// Every GET that takes no path parameter, as a signed-in account with
	// nothing yet.
	var gets []string
	for path, item := range c.doc.Paths.Map() {
		if item.Get != nil && !strings.Contains(path, "{") {
			gets = append(gets, path)
		}
	}
	sort.Strings(gets)
	for _, path := range gets {
		if _, skip := contractSkippedGets[path]; skip {
			continue
		}
		c.call(http.MethodGet, path, nil)
	}

	// A workspace, from its creation to its deletion.
	ws := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces", map[string]any{
		"workspace": map[string]any{"name": "contract", "description": "openapi contract"},
	}), "workspace.id")
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws, nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/token", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats/latency", nil)

	// A task, through the calls the web app makes on one.
	task := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks", map[string]any{
		"task": map[string]any{"title": "Contract task", "body": "check the document", "createdBy": "human", "assignee": "agent", "status": "notstarted"},
	}), "task.id")
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/counts", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task, nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/tool-calls", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/plan", nil)
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/title", map[string]any{"title": map[string]any{"value": "Contract task, renamed"}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "ongoing"}})
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/reply", map[string]any{"reply": map[string]any{"text": "a reply"}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/order", map[string]any{"order": map[string]any{"value": 1.5}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/allow_all", map[string]any{"allowAll": map[string]any{"value": true}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/assignee", map[string]any{"assignee": map[string]any{"value": "human"}})
	var thread struct {
		Task struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
		} `json:"task"`
	}
	if err := json.Unmarshal(c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task, nil), &thread); err != nil || len(thread.Task.Messages) == 0 {
		t.Fatalf("the task's thread: %v %+v", err, thread)
	}
	// An account makes one task a second: the fork waits for the next one.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	forked := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/fork", map[string]any{
		"messageId": thread.Task.Messages[len(thread.Task.Messages)-1].ID}), "task.id")
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/tasks/"+forked, nil)
	// What needs a running agent or a question waiting: a documented refusal.
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/permission", map[string]any{"requestId": "req-1", "behavior": "allow"})
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/elicitation", map[string]any{"requestId": "req-2", "action": "accept", "content": map[string]any{}})
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/a2ui/actions", map[string]any{"messageId": thread.Task.Messages[0].ID, "surfaceId": "s", "name": "go", "sourceComponentId": "go"})
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/respond", map[string]any{"response": map[string]any{"action": "allow"}})
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/stop", nil)
	c.call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/handoff", map[string]any{"agent": "codex"})
	c.call(http.MethodPost, "/workspaces/"+ws+"/agent/effort", map[string]any{"effort": "high"})
	c.call(http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/attachments/no-such-file", nil)
	// An ongoing task's schedule cannot be edited: a conflict with its state.
	c.expect(http.StatusConflict, http.MethodPut, "/workspaces/"+ws+"/tasks/"+task+"/scheduled", map[string]any{"task": map[string]any{"title": "Contract task", "cronSchedule": "0 9 * * *"}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "completed"}})
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/tasks/"+task, nil)

	// The workspace's own settings and what it reads.
	for _, sub := range []string{"memories", "skills", "git-sync", "shares", "team-skills", "teammate-memories"} {
		c.call(http.MethodGet, "/workspaces/"+ws+"/"+sub, nil)
	}

	// Presets, the account's and the workspace's.
	c.expect(http.StatusCreated, http.MethodPost, "/account/presets", map[string]any{"name": "contract-account", "body": "for every workspace"})
	c.expect(http.StatusOK, http.MethodPut, "/account/presets/contract-account", map[string]any{"body": "for every workspace, changed"})
	c.expect(http.StatusNoContent, http.MethodDelete, "/account/presets/contract-account", nil)
	c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/presets", map[string]any{"name": "contract-ws", "body": "for this one"})
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/presets", nil)
	c.expect(http.StatusOK, http.MethodPut, "/workspaces/"+ws+"/presets/contract-ws", map[string]any{"body": "for this one, changed"})
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/presets/contract-ws", nil)

	// A Pano doc: written, read, replaced, commented on, deleted.
	saved := c.expect(http.StatusCreated, http.MethodPost, "/pano", map[string]any{"title": "Contract doc", "markdown": "- [ ] check the document"})
	doc := field(t, saved, "doc.id")
	c.expect(http.StatusOK, http.MethodGet, "/pano/"+doc, nil)
	c.expect(http.StatusOK, http.MethodPut, "/pano/"+doc, map[string]any{
		"version": number(t, saved, "doc.version"), "title": "Contract doc", "markdown": "- [x] check the document"})
	c.expect(http.StatusCreated, http.MethodPost, "/pano/"+doc+"/comments", map[string]any{"body": "Looks right."})
	c.expect(http.StatusOK, http.MethodGet, "/pano/"+doc+"/shares", nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/pano/"+doc, nil)

	// An event, a trigger on it, and a workflow that starts with it.
	event := field(t, c.expect(http.StatusCreated, http.MethodPost, "/events", map[string]any{
		"name": "contract_done", "payloadGuidelines": "what was checked"}), "event.id")
	c.expect(http.StatusOK, http.MethodGet, "/events/"+event, nil)
	c.expect(http.StatusOK, http.MethodPatch, "/events/"+event, map[string]any{"payloadGuidelines": "what was checked, and how"})
	trigger := field(t, c.expect(http.StatusCreated, http.MethodPost, "/events/"+event+"/triggers", map[string]any{
		"workspaceId": ws, "title": "Follow up", "body": "{{EVENT_PAYLOAD}}", "assignee": "agent"}), "eventTrigger.id")
	c.expect(http.StatusOK, http.MethodGet, "/events/"+event+"/triggers", nil)
	c.expect(http.StatusOK, http.MethodPatch, "/events/"+event+"/triggers/"+trigger, map[string]any{
		"workspaceId": ws, "title": "Follow up, again", "body": "{{EVENT_PAYLOAD}}", "assignee": "agent"})
	c.expect(http.StatusOK, http.MethodGet, "/events/"+event+"/tasks", nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/events/"+event+"/triggers/"+trigger, nil)

	flow := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workflows", map[string]any{
		"name": "contract_flow", "startEventId": event}), "workflow.id")
	c.expect(http.StatusOK, http.MethodGet, "/workflows/"+flow, nil)
	c.expect(http.StatusOK, http.MethodPatch, "/workflows/"+flow, map[string]any{"name": "contract_flow_renamed"})
	step := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workflows/"+flow+"/steps", map[string]any{
		"eventId": event, "workspaceId": ws, "title": "A step", "body": "do it", "assignee": "agent"}), "workflowStep.id")
	c.expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/steps", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/tasks", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/text", nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/workflows/"+flow+"/steps/"+step, nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/workflows/"+flow, nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/events/"+event, nil)

	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws, map[string]any{"workspace": map[string]any{"name": "contract", "description": "openapi contract, changed"}})
	c.expect(http.StatusOK, http.MethodPut, "/account/settings", map[string]any{"display": map[string]any{"timeFormat": "24h"}})
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/supervisor", nil)

	// A fork, merged back; the workspace archived and brought back.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	fork := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/forks", map[string]any{"name": "contract-fork"}), "workspace.id")
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+fork+"/merge", map[string]any{"deleteFolder": false})
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/archive", nil)
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/unarchive", nil)

	// What needs Slack, a git provider or a running agent, none of which this
	// server has: whatever it answers must be documented.
	// Slack never authorized: a conflict with the account's state.
	c.expect(http.StatusConflict, http.MethodPut, "/workspaces/"+ws+"/slack", map[string]any{"channelId": "C123", "channelName": "contract"})
	c.call(http.MethodDelete, "/workspaces/"+ws+"/slack", nil)
	c.call(http.MethodPut, "/workspaces/"+ws+"/git-sync", map[string]any{"provider": "github", "repo": "acme/contract"})
	c.call(http.MethodDelete, "/workspaces/"+ws+"/git-sync", nil)
	c.call(http.MethodGet, "/workspaces/"+ws+"/memories/memory.md", nil)
	c.call(http.MethodPost, "/workspaces/"+ws+"/agent/model", map[string]any{"modelId": "opus"})

	// A team: renamed, the workspace shared into it and back.
	created := c.expect(http.StatusCreated, http.MethodPost, "/teams", map[string]any{"name": "Contract team"})
	team := field(t, created, "id")
	version := func(raw []byte) string { return strconv.FormatInt(int64(number(t, raw, "version")), 10) }
	v := version(created)
	c.expect(http.StatusOK, http.MethodGet, "/teams/"+team, nil)
	renamed := c.expect(http.StatusOK, http.MethodPatch, "/teams/"+team, map[string]any{"name": "Contract team, renamed", "version": number(t, created, "version")})
	v = version(renamed)
	for _, sub := range []string{"members", "invitations", "activities", "workspaces", "tasks", "analytics", "pano"} {
		c.call(http.MethodGet, "/teams/"+team+"/"+sub, nil)
	}
	// Invitations are off on a server with no mail: documented as a 403.
	c.expect(http.StatusForbidden, http.MethodPost, "/teams/"+team+"/invitations", map[string]any{"email": "teammate@example.com", "version": number(t, renamed, "version")})
	shared := c.expect(http.StatusOK, http.MethodPut, "/workspaces/"+ws+"/shares/"+team, map[string]any{"version": number(t, renamed, "version")})
	v = version(shared)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/shares", nil)
	var listed struct {
		Workspaces []struct {
			TeamWorkspaceID string `json:"teamWorkspaceId"`
		} `json:"workspaces"`
	}
	_ = json.Unmarshal(c.expect(http.StatusOK, http.MethodGet, "/teams/"+team+"/workspaces", nil), &listed)
	tw := "0n00000000Z"
	if len(listed.Workspaces) > 0 && listed.Workspaces[0].TeamWorkspaceID != "" {
		tw = listed.Workspaces[0].TeamWorkspaceID
	}
	base := "/teams/" + team + "/team-workspaces/" + tw
	c.call(http.MethodGet, base, nil)
	c.call(http.MethodPut, base, map[string]any{"version": number(t, shared, "version")})
	c.call(http.MethodGet, base+"/git-sync", nil)
	c.call(http.MethodPut, base+"/git-sync", map[string]any{"provider": "github", "repo": "acme/contract", "version": number(t, shared, "version")})
	c.call(http.MethodDelete, base+"/git-sync?version="+version(shared), nil)
	c.call(http.MethodGet, base+"/skills", nil)
	c.call(http.MethodPost, base+"/skills", map[string]any{"name": "contract-skill", "content": "---\nname: contract-skill\ndescription: a skill\n---\nDo it."})
	c.call(http.MethodGet, base+"/skills/0n00000000Z", nil)
	c.call(http.MethodGet, base+"/skills/0n00000000Z/files/SKILL.md", nil)
	c.call(http.MethodPut, base+"/skills/0n00000000Z/files/notes.md", map[string]any{"content": "notes"})
	c.call(http.MethodDelete, base+"/skills/0n00000000Z/files/notes.md", nil)
	c.call(http.MethodDelete, base+"/skills/0n00000000Z", nil)
	c.call(http.MethodPut, "/workspaces/"+ws+"/team-skills/0n00000000Z", map[string]any{"on": true})
	c.call(http.MethodPost, "/workspaces/"+ws+"/skills/no-such-skill/give", map[string]any{"teamWorkspaceId": tw})
	c.call(http.MethodGet, "/teams/"+team+"/tasks/0n00000000Z", nil)
	c.call(http.MethodGet, "/teams/"+team+"/tasks/0n00000000Z/attachments/no-such-file", nil)
	c.call(http.MethodPost, "/teams/"+team+"/tasks/0n00000000Z/clone", map[string]any{"workspaceId": ws})
	c.call(http.MethodGet, "/teams/"+team+"/pano/0n00000000Z", nil)
	c.call(http.MethodGet, "/teams/"+team+"/pano/0n00000000Z/files/0n00000000Z", nil)
	c.call(http.MethodGet, "/workspaces/"+ws+"/teammate-memories/0n00000000Z/memories", nil)
	c.call(http.MethodGet, "/workspaces/"+ws+"/teammate-memories/0n00000000Z/memories/memory.md", nil)
	c.call(http.MethodPut, "/workspaces/"+ws+"/teammate-memories/0n00000000Z", map[string]any{"included": true})
	c.call(http.MethodDelete, "/teams/"+team+"/members/0n00000000Z?version="+version(shared), nil)
	c.call(http.MethodDelete, "/teams/"+team+"/invitations/0n00000000Z?version="+version(shared), nil)
	// The team-workspace calls above may have moved the version on.
	v = version(c.expect(http.StatusOK, http.MethodGet, "/teams/"+team, nil))
	unshared := c.expect(http.StatusOK, http.MethodDelete, "/workspaces/"+ws+"/shares/"+team+"?version="+v, nil)
	v = version(unshared)
	c.expect(http.StatusNoContent, http.MethodDelete, "/teams/"+team+"?version="+v, nil)

	// The account's own connections and tickets. Nothing here reaches an
	// outside service: imports and provider callbacks are left out.
	c.expect(http.StatusOK, http.MethodPost, "/browser/ticket", nil)
	c.call(http.MethodPost, "/telemetry", map[string]any{"action": "workspace_view", "workspaceId": ws})
	endpoint := "https://push.example.com/contract"
	c.call(http.MethodPost, "/push/subscribe", map[string]any{"endpoint": endpoint, "workspaceId": ws,
		"keys": map[string]any{"p256dh": "BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM", "auth": "tBHItJI5svbpez7KI4CCXg"}})
	c.call(http.MethodGet, "/push/subscription?workspaceId="+ws+"&endpoint="+endpoint, nil)
	c.call(http.MethodDelete, "/push/subscribe", map[string]any{"endpoint": endpoint})
	c.call(http.MethodDelete, "/gitlab/connection", nil)
	// A skill the account does not have: each answers its documented 404.
	c.expect(http.StatusNotFound, http.MethodGet, "/skills/no-such-skill", nil)
	c.expect(http.StatusNotFound, http.MethodPatch, "/skills/no-such-skill", map[string]any{"enabled": false})
	c.expect(http.StatusNotFound, http.MethodGet, "/workspaces/"+ws+"/skills/no-such-skill", nil)
	c.call(http.MethodPatch, "/workspaces/"+ws+"/skills/no-such-skill", map[string]any{"enabled": true})

	// Hooks, with no built-in hook installed here, and invitations, with none
	// sent: each refuses what does not exist, as documented.
	c.call(http.MethodPost, "/hooks/registrations", map[string]any{"hookId": "0n00000000Z", "name": "contract"})
	c.call(http.MethodGet, "/hooks/registrations/0n00000000Z", nil)
	c.call(http.MethodPatch, "/hooks/registrations/0n00000000Z", map[string]any{"name": "contract"})
	c.call(http.MethodPost, "/hooks/registrations/0n00000000Z/rotateToken", nil)
	c.call(http.MethodGet, "/hooks/registrations/0n00000000Z/deliveries", nil)
	c.call(http.MethodPost, "/hooks/registrations/0n00000000Z/deliveries/0n00000000Z/replay", nil)
	c.call(http.MethodDelete, "/hooks/registrations/0n00000000Z", nil)
	c.expect(http.StatusOK, http.MethodGet, "/webhooks/eventTypes", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/webhooks", nil)
	hook := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/webhooks",
		map[string]any{"url": receiver.URL, "events": []string{"task.*"}, "description": "contract"}), "webhook.id")
	c.expect(http.StatusUnprocessableEntity, http.MethodPost, "/workspaces/"+ws+"/webhooks", map[string]any{"url": "ftp://x", "events": []string{"*"}})
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/webhooks/"+hook, nil)
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/webhooks/"+hook, map[string]any{"description": "changed"})
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/webhooks/"+hook+"/secret/reveal", nil)
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/webhooks/"+hook+"/secret/rotate", nil)
	c.expect(http.StatusAccepted, http.MethodPost, "/workspaces/"+ws+"/webhooks/"+hook+"/test", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/webhooks/"+hook+"/deliveries?limit=5", nil)
	c.expect(http.StatusNotFound, http.MethodPost, "/workspaces/"+ws+"/webhooks/"+hook+"/deliveries/0n00000000Z/redeliver", nil)
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/webhooks/"+hook, nil)
	c.call(http.MethodPost, "/hooks/in/0n00000000Z?agentrq_hook_token=abcd1234", map[string]any{"event": "contract"})
	c.call(http.MethodPost, "/invitations/preview", map[string]any{"token": "not-a-token"})
	c.call(http.MethodPost, "/invitations/accept", map[string]any{"token": "not-a-token"})
	c.call(http.MethodPost, "/invitations/0n00000000Z/accept", nil)
	c.call(http.MethodPost, "/invitations/0n00000000Z/decline", nil)
	c.call(http.MethodDelete, "/skills/no-such-skill", nil)
	c.call(http.MethodGet, "/skills/no-such-skill/files/SKILL.md", nil)
	c.call(http.MethodGet, "/workspaces/"+ws+"/skills/no-such-skill/files/SKILL.md", nil)
	c.call(http.MethodDelete, "/github/installations/1", nil)
	c.call(http.MethodDelete, "/push/subscription", map[string]any{"endpoint": endpoint})

	// A new id, last: the old one stops answering.
	ws = field(t, c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/reset-id", nil), "id")
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws, nil)

	// The session's own calls, last: logging out ends it.
	c.call(http.MethodPost, "/auth/root/login", map[string]any{"token": "not-the-root-token"})
	c.call(http.MethodPost, "/auth/refresh", nil)
	c.call(http.MethodPost, "/auth/logout", nil)

	t.Logf("exercised %d operations of openapi.yaml", len(c.seen))
	var missing []string
	for path, item := range c.doc.Paths.Map() {
		for method := range item.Operations() {
			if !c.seen[method+" "+path] {
				missing = append(missing, method+" "+path)
			}
		}
	}
	sort.Strings(missing)
	t.Logf("not exercised:\n%s", strings.Join(missing, "\n"))
}

// newPrivateServer serves h on this machine's private network address: a
// webhook may reach a private network when the server allows it, but never
// loopback, where httptest listens.
func newPrivateServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() {
			continue
		}
		l, err := net.Listen("tcp", net.JoinHostPort(n.IP.String(), "0"))
		if err != nil {
			continue
		}
		s := httptest.NewUnstartedServer(h)
		s.Listener.Close()
		s.Listener = l
		s.Start()
		t.Cleanup(s.Close)
		return s
	}
	t.Fatal("no private IPv4 address to serve a webhook receiver on")
	return nil
}
