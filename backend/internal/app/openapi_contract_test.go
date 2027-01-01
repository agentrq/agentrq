// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/apitest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The API as openapi.yaml describes it, checked against the real server: each
// call below goes to the app main builds, and its request and its answer are
// validated against the document (addon/apitest). A field renamed, dropped or
// retyped on either side fails here, in CI, rather than in a client generated
// from the document. An add-on checks its own routes so, with its document
// merged in.
//
// TestOpenAPIDocumentsEveryRoute keeps the document's routes and the server's
// in step; this keeps what they say in step.

func newContractChecker(t *testing.T) *apitest.Checker {
	t.Helper()
	server, signIn := signedInApp(t)
	// newTestApp works from cmd/server.
	return apitest.New(t, server, signIn, "../../openapi.yaml")
}

// contractUser is the account signedInApp signs in.
const contractUser = int64(482467435371298817)

// signedInApp is the app main builds and what signs a request in to it.
func signedInApp(t *testing.T) (http.Handler, func(*http.Request)) {
	t.Helper()
	a := newTestApp(t, keepingAccounts(t), signingIn(t))
	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := testAccounts().Create(db, addon.Account{ID: contractUser, Email: "contract@example.com", Name: "Contract"}); err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(contractUser).String(), monoflake.ID(contractUser).String(), "contract@example.com", "Contract", "")
	if err != nil {
		t.Fatal(err)
	}
	return a.server.(http.Handler), func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "at", Value: token}) }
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
			t.Fatalf("no %s in %s", path, apitest.Clip(raw))
		}
		v = m[k]
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s is not a string in %s", path, apitest.Clip(raw))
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
			t.Fatalf("no %s in %s", path, apitest.Clip(raw))
		}
		v = m[k]
	}
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("%s is not a number in %s", path, apitest.Clip(raw))
	}
	return n
}

// contractSkippedGets are listed GETs this test does not call: a redirect to
// a provider that is not configured here, or a stream that never ends.
var contractSkippedGets = map[string]string{
	"/browser/connect":   "a WebSocket",
	"/events/stream":     "an endless stream",
	"/push/subscription": "needs a push endpoint registered first",
}

func TestOpenAPIContract(t *testing.T) {
	c := newContractChecker(t)

	// Every GET that takes no path parameter, as a signed-in account with
	// nothing yet.
	for _, path := range c.Gets() {
		if _, skip := contractSkippedGets[path]; skip {
			continue
		}
		c.Call(http.MethodGet, path, nil)
	}

	// A workspace, from its creation to its deletion.
	ws := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces", map[string]any{
		"workspace": map[string]any{"name": "contract", "description": "openapi contract"},
	}), "workspace.id")
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws, nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/token", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats/latency", nil)

	// A task, through the calls the web app makes on one.
	task := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks", map[string]any{
		"task": map[string]any{"title": "Contract task", "body": "check the document", "createdBy": "human", "assignee": "agent", "status": "notstarted"},
	}), "task.id")
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/counts", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task, nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/tool-calls", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/plan", nil)
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/title", map[string]any{"title": map[string]any{"value": "Contract task, renamed"}})
	// One new task a second.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	waiting := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks", map[string]any{
		"task": map[string]any{"title": "Waiting task", "body": "after the first", "createdBy": "human", "assignee": "agent"}, "blockerTaskIds": []string{task},
	}), "task.id")
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+waiting, nil)
	c.Expect(http.StatusConflict, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/blockers", map[string]any{"addTaskIds": []string{waiting}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+waiting+"/blockers", map[string]any{"removeTaskIds": []string{task}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "ongoing"}})
	c.Expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/reply", map[string]any{"reply": map[string]any{"text": "a reply"}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/order", map[string]any{"order": map[string]any{"value": 1.5}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/allow_all", map[string]any{"allowAll": map[string]any{"value": true}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/assignee", map[string]any{"assignee": map[string]any{"value": "human"}})
	var thread struct {
		Task struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
		} `json:"task"`
	}
	if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task, nil), &thread); err != nil || len(thread.Task.Messages) == 0 {
		t.Fatalf("the task's thread: %v %+v", err, thread)
	}
	// An account makes one task a second: the fork waits for the next one.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	forked := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/fork", map[string]any{
		"messageId": thread.Task.Messages[len(thread.Task.Messages)-1].ID}), "task.id")
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/tasks/"+forked, nil)
	// What needs a running agent or a question waiting: a documented refusal.
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/permission", map[string]any{"requestId": "req-1", "behavior": "allow"})
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/elicitation", map[string]any{"requestId": "req-2", "action": "accept", "content": map[string]any{}})
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/a2ui/actions", map[string]any{"messageId": thread.Task.Messages[0].ID, "surfaceId": "s", "name": "go", "sourceComponentId": "go"})
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/respond", map[string]any{"response": map[string]any{"action": "allow"}})
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/stop", nil)
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/end-turn", nil)
	c.Call(http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/handoff", map[string]any{"agent": "codex"})
	c.Call(http.MethodPost, "/workspaces/"+ws+"/agent/effort", map[string]any{"effort": "high"})
	c.Call(http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/attachments/no-such-file", nil)
	// An ongoing task's schedule cannot be edited: a conflict with its state.
	c.Expect(http.StatusConflict, http.MethodPut, "/workspaces/"+ws+"/tasks/"+task+"/scheduled", map[string]any{"task": map[string]any{"title": "Contract task", "cronSchedule": "0 9 * * *"}})
	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "completed"}})
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/tasks/"+task, nil)

	// The workspace's own settings and what it reads.
	for _, sub := range []string{"memories", "skills", "git-sync"} {
		c.Call(http.MethodGet, "/workspaces/"+ws+"/"+sub, nil)
	}

	// Presets, the account's and the workspace's.
	c.Expect(http.StatusCreated, http.MethodPost, "/account/presets", map[string]any{"name": "contract-account", "body": "for every workspace"})
	c.Expect(http.StatusOK, http.MethodPut, "/account/presets/contract-account", map[string]any{"body": "for every workspace, changed"})
	c.Expect(http.StatusNoContent, http.MethodDelete, "/account/presets/contract-account", nil)
	c.Expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/presets", map[string]any{"name": "contract-ws", "body": "for this one"})
	c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/presets", nil)
	c.Expect(http.StatusOK, http.MethodPut, "/workspaces/"+ws+"/presets/contract-ws", map[string]any{"body": "for this one, changed"})
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/presets/contract-ws", nil)

	// A Pano doc: written, read, replaced, commented on, deleted.
	saved := c.Expect(http.StatusCreated, http.MethodPost, "/pano", map[string]any{"title": "Contract doc", "markdown": "- [ ] check the document"})
	doc := field(t, saved, "doc.id")
	c.Expect(http.StatusOK, http.MethodGet, "/pano/"+doc, nil)
	c.Expect(http.StatusOK, http.MethodPut, "/pano/"+doc, map[string]any{
		"version": number(t, saved, "doc.version"), "title": "Contract doc", "markdown": "- [x] check the document"})
	c.Expect(http.StatusCreated, http.MethodPost, "/pano/"+doc+"/comments", map[string]any{"body": "Looks right."})
	c.Expect(http.StatusNoContent, http.MethodDelete, "/pano/"+doc, nil)

	// An event, a trigger on it, and a workflow that starts with it.
	event := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/events", map[string]any{
		"name": "contract_done", "payloadGuidelines": "what was checked"}), "event.id")
	c.Expect(http.StatusOK, http.MethodGet, "/events/"+event, nil)
	c.Expect(http.StatusOK, http.MethodPatch, "/events/"+event, map[string]any{"payloadGuidelines": "what was checked, and how"})
	trigger := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/events/"+event+"/triggers", map[string]any{
		"workspaceId": ws, "title": "Follow up", "body": "{{EVENT_PAYLOAD}}", "assignee": "agent"}), "eventTrigger.id")
	c.Expect(http.StatusOK, http.MethodGet, "/events/"+event+"/triggers", nil)
	c.Expect(http.StatusOK, http.MethodPatch, "/events/"+event+"/triggers/"+trigger, map[string]any{
		"workspaceId": ws, "title": "Follow up, again", "body": "{{EVENT_PAYLOAD}}", "assignee": "agent"})
	c.Expect(http.StatusOK, http.MethodGet, "/events/"+event+"/tasks", nil)
	c.Expect(http.StatusNoContent, http.MethodDelete, "/events/"+event+"/triggers/"+trigger, nil)

	flow := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workflows", map[string]any{
		"name": "contract_flow", "startEventId": event}), "workflow.id")
	c.Expect(http.StatusOK, http.MethodGet, "/workflows/"+flow, nil)
	c.Expect(http.StatusOK, http.MethodPatch, "/workflows/"+flow, map[string]any{"name": "contract_flow_renamed"})
	step := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workflows/"+flow+"/steps", map[string]any{
		"eventId": event, "workspaceId": ws, "title": "A step", "body": "do it", "assignee": "agent"}), "workflowStep.id")
	c.Expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/steps", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/tasks", nil)
	c.Expect(http.StatusOK, http.MethodGet, "/workflows/"+flow+"/text", nil)
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workflows/"+flow+"/steps/"+step, nil)
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workflows/"+flow, nil)
	c.Expect(http.StatusNoContent, http.MethodDelete, "/events/"+event, nil)

	c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws, map[string]any{"workspace": map[string]any{"name": "contract", "description": "openapi contract, changed"}})
	c.Expect(http.StatusOK, http.MethodPut, "/account/settings", map[string]any{"display": map[string]any{"timeFormat": "24h"}})
	c.Expect(http.StatusOK, http.MethodPost, "/workspaces/supervisor", nil)

	// A fork, merged back; the workspace archived and brought back.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	fork := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/forks", map[string]any{"name": "contract-fork"}), "workspace.id")
	c.Expect(http.StatusOK, http.MethodPost, "/workspaces/"+fork+"/merge", map[string]any{"deleteFolder": false})
	c.Expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/archive", nil)
	c.Expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/unarchive", nil)

	// What needs Slack, a git provider or a running agent, none of which this
	// server has: whatever it answers must be documented.
	// Slack never authorized: a conflict with the account's state.
	c.Expect(http.StatusConflict, http.MethodPut, "/workspaces/"+ws+"/slack", map[string]any{"channelId": "C123", "channelName": "contract"})
	c.Expect(http.StatusUnprocessableEntity, http.MethodPost, "/workspaces/"+ws+"/slack", map[string]any{"code": "c", "state": "not-one-of-ours"})
	c.Call(http.MethodDelete, "/workspaces/"+ws+"/slack", nil)
	c.Call(http.MethodPut, "/workspaces/"+ws+"/git-sync", map[string]any{"provider": "github", "repo": "acme/contract"})
	c.Call(http.MethodDelete, "/workspaces/"+ws+"/git-sync", nil)
	c.Call(http.MethodGet, "/workspaces/"+ws+"/memories/memory.md", nil)
	c.Call(http.MethodPost, "/workspaces/"+ws+"/agent/model", map[string]any{"modelId": "opus"})

	// The account's own connections and tickets. Nothing here reaches an
	// outside service: imports and provider callbacks are left out.
	c.Expect(http.StatusOK, http.MethodPost, "/browser/ticket", nil)
	c.Call(http.MethodPost, "/telemetry", map[string]any{"action": "workspace_view", "workspaceId": ws})
	endpoint := "https://push.example.com/contract"
	c.Call(http.MethodPost, "/push/subscribe", map[string]any{"endpoint": endpoint, "workspaceId": ws,
		"keys": map[string]any{"p256dh": "BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM", "auth": "tBHItJI5svbpez7KI4CCXg"}})
	c.Call(http.MethodGet, "/push/subscription?workspaceId="+ws+"&endpoint="+endpoint, nil)
	c.Call(http.MethodDelete, "/push/subscribe", map[string]any{"endpoint": endpoint})
	c.Call(http.MethodDelete, "/gitlab/connection", nil)
	// A skill the account does not have: each answers its documented 404.
	c.Expect(http.StatusNotFound, http.MethodGet, "/skills/no-such-skill", nil)
	c.Expect(http.StatusNotFound, http.MethodPatch, "/skills/no-such-skill", map[string]any{"enabled": false})
	c.Expect(http.StatusNotFound, http.MethodGet, "/workspaces/"+ws+"/skills/no-such-skill", nil)
	c.Call(http.MethodPatch, "/workspaces/"+ws+"/skills/no-such-skill", map[string]any{"enabled": true})

	// Hooks, with no built-in hook installed here: each refuses what does not
	// exist, as documented.
	c.Call(http.MethodPost, "/hooks/registrations", map[string]any{"hookId": "0n00000000Z", "name": "contract"})
	c.Call(http.MethodGet, "/hooks/registrations/0n00000000Z", nil)
	c.Call(http.MethodPatch, "/hooks/registrations/0n00000000Z", map[string]any{"name": "contract"})
	c.Call(http.MethodPost, "/hooks/registrations/0n00000000Z/rotateToken", nil)
	c.Call(http.MethodGet, "/hooks/registrations/0n00000000Z/deliveries", nil)
	c.Call(http.MethodPost, "/hooks/registrations/0n00000000Z/deliveries/0n00000000Z/replay", nil)
	c.Call(http.MethodDelete, "/hooks/registrations/0n00000000Z", nil)
	c.Call(http.MethodPost, "/hooks/in/0n00000000Z?agentrq_hook_token=abcd1234", map[string]any{"event": "contract"})
	c.Call(http.MethodDelete, "/skills/no-such-skill", nil)
	c.Call(http.MethodGet, "/skills/no-such-skill/files/SKILL.md", nil)
	c.Call(http.MethodGet, "/workspaces/"+ws+"/skills/no-such-skill/files/SKILL.md", nil)
	c.Call(http.MethodDelete, "/github/installations/1", nil)
	c.Call(http.MethodDelete, "/push/subscription", map[string]any{"endpoint": endpoint})

	// A new id, last: the old one stops answering.
	ws = field(t, c.Expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/reset-id", nil), "id")
	c.Expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws, nil)

	// The session's own calls, last: logging out ends it.
	c.Call(http.MethodPost, "/auth/root/login", map[string]any{"token": "not-the-root-token"})
	c.Call(http.MethodPost, "/auth/refresh", nil)
	c.Call(http.MethodPost, "/auth/logout", nil)

	t.Logf("not called:\n%s", strings.Join(c.Uncalled(), "\n"))
}
