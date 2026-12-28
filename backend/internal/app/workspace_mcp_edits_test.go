// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The agent changes a card already in its task by replying with a ui that
// creates no surface, and its tool calls are recorded as it asks to run
// them. These pin what is stored and sent.

const pinCard = `[
 {"version":"1.0","createSurface":{"surfaceId":"pr-1","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},
 {"version":"1.0","updateComponents":{"surfaceId":"pr-1","components":[
  {"id":"root","component":"Card","child":"col"},
  {"id":"col","component":"Column","children":["title","chart"]},
  {"id":"title","component":"Text","text":"PR opened"},
  {"id":"chart","component":"Image","url":"attachment:chart.png"}
 ]}}
]`

// pinCardUpdate retitles the card and adds a second image of the file its
// reply attached.
const pinCardUpdate = `[{"version":"1.0","updateComponents":{"surfaceId":"pr-1","components":[
 {"id":"col","component":"Column","children":["title","chart","again"]},
 {"id":"title","component":"Text","text":"PR merged"},
 {"id":"again","component":"Image","url":"attachment:chart.png"}
]}}]`

func TestWorkspaceMCP_UpdateCard(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	id := env.create(t, map[string]any{"title": "Card", "body": "Show a card"})
	b62 := monoflake.ID(id).String()
	ui := func(s string) any {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	stored := func(t *testing.T) model.Message {
		t.Helper()
		ms, err := env.repo.ListMessages(ctx, id)
		if err != nil || len(ms) != 1 {
			t.Fatalf("%d messages (%v), want the card's one", len(ms), err)
		}
		return ms[0]
	}

	if text, refused := env.agent.tool("task", "reply", map[string]any{"taskId": b62, "text": "PR opened", "ui": ui(pinCard),
		"attachments": []map[string]any{{"filename": "chart.png", "mimeType": "image/png", "data": "iVBORw0KGgo="}}}); text != "reply sent" || refused {
		t.Fatalf("reply answered %q (refused: %v)", text, refused)
	}
	card := stored(t)
	var atts []struct{ ID string }
	if err := json.Unmarshal(card.Attachments, &atts); err != nil || len(atts) != 1 {
		t.Fatalf("attachments stored as %s (%v)", card.Attachments, err)
	}
	url := "http://localhost:3000/storage/artifacts/w-" + monoflake.ID(pinWorkspaceID).String() + "/" + b62 + "/" + atts[0].ID
	image := func(id string) string {
		return `{"component":"Image","id":"` + id + `","url":"` + url + `"}`
	}
	surface := func(components string) string {
		return `{"type":"a2ui","version":"1.0","surfaceId":"pr-1","messages":[` +
			`{"createSurface":{"catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","surfaceId":"pr-1"},"version":"1.0"},` +
			`{"updateComponents":{"components":[` + components + `],"surfaceId":"pr-1"},"version":"1.0"}]}`
	}
	if want := surface(`{"child":"col","component":"Card","id":"root"},` +
		`{"children":["title","chart"],"component":"Column","id":"col"},` +
		`{"component":"Text","id":"title","text":"PR opened"},` + image("chart")); string(card.Metadata) != want {
		t.Fatalf("posted\n %s\nwant\n %s", card.Metadata, want)
	}

	t.Run("an update: the same message, its card merged and its text replaced", func(t *testing.T) {
		text, refused := env.agent.tool("task", "reply", map[string]any{"taskId": b62, "text": "PR merged", "ui": ui(pinCardUpdate)})
		if want := `card "pr-1" updated in message ` + monoflake.ID(card.ID).String(); text != want || refused {
			t.Fatalf("update answered %q (refused: %v), want %q", text, refused, want)
		}
		got := stored(t)
		want := surface(`{"child":"col","component":"Card","id":"root"},` +
			`{"children":["title","chart","again"],"component":"Column","id":"col"},` +
			`{"component":"Text","id":"title","text":"PR merged"},` +
			image("chart") + "," + image("again"))
		if got.ID != card.ID || got.Text != "PR merged" || string(got.Metadata) != want || string(got.Attachments) != string(card.Attachments) {
			t.Errorf("stored %q\n %s\nwant %q\n %s", got.Text, got.Metadata, "PR merged", want)
		}
	})

	t.Run("refused, and the card left as it was", func(t *testing.T) {
		before := stored(t)
		for _, c := range []struct {
			payload map[string]any
			want    string
		}{
			{map[string]any{"taskId": b62, "text": "x", "ui": ui(pinCardUpdate),
				"attachments": []map[string]any{{"filename": "b.txt", "mimeType": "text/plain", "data": "aGk="}}},
				`ui updates card "pr-1", which shows only the files its own reply attached: send the update without attachments, or a new card that starts with createSurface`},
			{map[string]any{"taskId": b62, "text": "x", "ui": ui(`[{"version":"1.0","updateComponents":{"surfaceId":"nope","components":[]}}]`)},
				`no card with surfaceId "nope" in task ` + b62 + `: a ui without createSurface updates a card already in the task; start a new one with createSurface`},
			{map[string]any{"taskId": b62, "text": "x", "ui": ui(`[{"version":"1.0","updateComponents":{"surfaceId":"pr-1","components":[{"id":"col","component":"Column","children":["gone"]}]}}]`)},
				`ui is not valid A2UI v1.0: ui[1].updateComponents.components[1] "col": children[0] names "gone", which is not a component in this ui. ` +
					`Guide: skills {"action": "load", "payload": {"uri": "skill://agentrq/references/a2ui.md"}}`},
		} {
			if text, refused := env.agent.tool("task", "reply", c.payload); text != c.want || !refused {
				t.Errorf("reply %v answered %q (refused: %v), want %q refused", c.payload["ui"], text, refused, c.want)
			}
		}
		if got := stored(t); got.Text != before.Text || string(got.Metadata) != string(before.Metadata) {
			t.Errorf("changed to %q %s", got.Text, got.Metadata)
		}
	})

	t.Run("an answered card is refused", func(t *testing.T) {
		answered := strings.Replace(string(stored(t).Metadata), `{"type":"a2ui",`, `{"answered":{"by":"human"},"type":"a2ui",`, 1)
		if err := env.repo.EditMessage(ctx, id, card.ID, func(m model.Message) (string, []byte, error) {
			return m.Text, []byte(answered), nil
		}); err != nil {
			t.Fatal(err)
		}
		text, refused := env.agent.tool("task", "reply", map[string]any{"taskId": b62, "text": "x", "ui": ui(pinCardUpdate)})
		if want := `card "pr-1" was answered, so it cannot be updated: send a new card that starts with createSurface`; text != want || !refused {
			t.Errorf("answered %q (refused: %v), want %q", text, refused, want)
		}
		if got := stored(t); string(got.Metadata) != answered {
			t.Errorf("changed to %s", got.Metadata)
		}
	})
}

// toolCallEvents are the toolCall.updated events among a stream's next ones.
func (l *liveEvents) toolCallEvents(t *testing.T, n int) []string {
	t.Helper()
	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < n {
		select {
		case line := <-l.ch:
			if data := strings.TrimSuffix(strings.TrimPrefix(string(line), "data: "), "\n\n"); strings.HasPrefix(data, `{"type":"toolCall.updated"`) {
				got = append(got, data)
			}
		case <-deadline:
			t.Fatalf("%d toolCall.updated events, want %d", len(got), n)
		}
	}
	return got
}

func TestWorkspaceMCP_ToolCalls(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	live := recordLiveEvents(t, env.app)
	ws := monoflake.ID(pinWorkspaceID).String()
	ask := func(taskID int64, requestID, preview string) {
		env.agent.notify("notifications/claude/channel/permission_request", map[string]any{
			"request_id": requestID, "task_id": monoflake.ID(taskID).String(),
			"tool_name": "Bash", "description": "List files", "input_preview": preview,
		})
	}
	calls := func(t *testing.T, taskID int64) []model.ToolCall {
		t.Helper()
		tcs, err := env.repo.ListToolCalls(ctx, taskID, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return tcs
	}
	event := func(tc model.ToolCall) string {
		return `{"type":"toolCall.updated","payload":{"workspaceId":"` + ws + `","toolCall":{"id":"` + monoflake.ID(tc.ID).String() +
			`","createdAt":"` + tc.CreatedAt.Format(time.RFC3339Nano) + `","taskId":"` + monoflake.ID(tc.TaskID).String() +
			`","toolName":"Bash","description":"List files","inputPreview":` + jsonString(tc.InputPreview) + `,"status":"` + tc.Status + `"}}}`
	}

	t.Run("a request the human must answer: a pending call", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Ask", "body": "Ask first"})
		ask(id, "req-1", "ls -la")
		got := live.toolCallEvents(t, 1)
		tcs := calls(t, id)
		if len(tcs) != 1 {
			t.Fatalf("%d tool calls, want 1", len(tcs))
		}
		tc := tcs[0]
		if tc.TaskID != id || tc.WorkspaceID != pinWorkspaceID || tc.ToolName != "Bash" || tc.Description != "List files" ||
			tc.InputPreview != "ls -la" || tc.Status != "pending" || tc.Output != "" || tc.ID == 0 {
			t.Errorf("stored %+v", tc)
		}
		if got[0] != event(tc) {
			t.Errorf("live event\n %s\nwant\n %s", got[0], event(tc))
		}
	})

	t.Run("a task that allows every command: an auto-allowed call, its preview cut", func(t *testing.T) {
		id := env.create(t, map[string]any{"title": "Trusted", "body": "Run anything"})
		if _, err := env.repo.UpdateTask(ctx, model.Task{ID: id, AllowAllCommands: true}, "AllowAllCommands"); err != nil {
			t.Fatal(err)
		}
		ask(id, "req-2", strings.Repeat("é", 1500))
		got := live.toolCallEvents(t, 1)
		tcs := calls(t, id)
		if len(tcs) != 1 {
			t.Fatalf("%d tool calls, want 1", len(tcs))
		}
		tc := tcs[0]
		if tc.Status != "auto_allowed" || tc.InputPreview != strings.Repeat("é", 1000)+"…" {
			t.Errorf("stored %q with a preview of %d bytes", tc.Status, len(tc.InputPreview))
		}
		if got[0] != event(tc) {
			t.Errorf("live event\n %s\nwant\n %s", got[0], event(tc))
		}
	})
}

// The human answers a permission request through the API: the request's
// message gains the answer, merged into what it held, and the tool call takes
// its status.
func TestWorkspaceMCP_PermissionAnswer(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	live := recordLiveEvents(t, env.app)
	id := env.create(t, map[string]any{"title": "Answer", "body": "Ask first"})
	b62, ws := monoflake.ID(id).String(), monoflake.ID(pinWorkspaceID).String()
	env.agent.notify("notifications/claude/channel/permission_request", map[string]any{
		"request_id": "req-3", "task_id": b62, "tool_name": "Bash", "description": "List files", "input_preview": "ls",
	})
	live.toolCallEvents(t, 1)
	ms, err := env.repo.ListMessages(ctx, id)
	if err != nil || len(ms) != 1 {
		t.Fatalf("%d messages (%v), want the request's one", len(ms), err)
	}
	asked := ms[0]
	// The card says which recorded call it asks about.
	recorded, err := env.repo.ListToolCalls(ctx, id, 0, 10)
	if err != nil || len(recorded) != 1 {
		t.Fatalf("tool calls %+v (%v), want the request's one", recorded, err)
	}
	call := `"toolCallId":"` + monoflake.ID(recorded[0].ID).String() + `",`
	if want := `{"description":"List files","inputPreview":"ls","requestId":"req-3","status":"pending",` + call + `"toolName":"Bash","type":"permission_request"}`; string(asked.Metadata) != want {
		t.Fatalf("request stored as %s, want %s", asked.Metadata, want)
	}

	heard := env.agent.listen(t)
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	token, err := tokens.CreateToken(monoflake.ID(pinUserID).String(), monoflake.ID(pinUserID).String(), "pins@example.com", "Pins", "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/workspaces/"+ws+"/tasks/"+b62+"/permission",
		strings.NewReader(`{"requestId":"req-3","behavior":"allow"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	w := httptest.NewRecorder()
	env.app.server.(http.Handler).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("the answer got %d: %s", w.Code, w.Body.String())
	}

	select {
	case got := <-heard:
		if want := `{"jsonrpc":"2.0","method":"notifications/claude/channel/permission","params":{"behavior":"allow","request_id":"req-3"}}`; got != want {
			t.Errorf("the agent heard\n %s\nwant\n %s", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the agent heard nothing")
	}

	// Kept for the agent until it answers the ping that follows.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		ms, err = env.repo.ListMessages(ctx, id)
		if err != nil || len(ms) != 1 {
			t.Fatalf("%d messages (%v), want the request's one", len(ms), err)
		}
		if !strings.Contains(string(ms[0].Metadata), "heldForAgent") || time.Now().After(end) {
			break
		}
	}
	if want := `{"description":"List files","inputPreview":"ls","requestId":"req-3","status":"allow",` + call + `"toolName":"Bash","type":"permission_request"}`; string(ms[0].Metadata) != want || ms[0].Text != asked.Text {
		t.Errorf("request now %q %s, want %q %s", ms[0].Text, ms[0].Metadata, asked.Text, want)
	}
	tcs, err := env.repo.ListToolCalls(ctx, id, 0, 10)
	if err != nil || len(tcs) != 1 || tcs[0].Status != "allowed" {
		t.Fatalf("tool calls %+v (%v), want the one, allowed", tcs, err)
	}
	if got, want := live.toolCallEvents(t, 1)[0], `{"type":"toolCall.updated","payload":{"workspaceId":"`+ws+`","toolCall":{"id":"`+monoflake.ID(tcs[0].ID).String()+
		`","createdAt":"`+tcs[0].CreatedAt.Format(time.RFC3339Nano)+`","taskId":"`+b62+`","toolName":"Bash","description":"List files","inputPreview":"ls","status":"allowed"}}}`; got != want {
		t.Errorf("live event\n %s\nwant\n %s", got, want)
	}
	// The card changes as it is answered, and as the agent has the answer.
	answered := entity.CRUDEvent{Action: entity.ActionMessageUpdate, WorkspaceID: pinWorkspaceID, UserID: pinUserID, ResourceType: entity.ResourceMessage, ResourceID: asked.ID, Actor: entity.ActorHuman, Origin: entity.OriginAPI}
	env.events.expect(t, asked.ID, agentEvent(entity.ActionMessageCreate, entity.ResourceMessage, asked.ID), answered, answered)
}

// listen opens the agent's stream for what the server sends it unasked, as
// an agent does, and returns each message's data. It answers the pings.
func (ag *pinAgent) listen(t *testing.T) <-chan string {
	t.Helper()
	srv := httptest.NewServer(ag.handler)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+ag.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost"
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+ag.token)
	req.Header.Set("Mcp-Session-Id", ag.session)
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream answered %d", resp.StatusCode)
	}
	t.Cleanup(func() {
		cancel()
		resp.Body.Close()
		srv.Close()
	})
	out := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal([]byte(data), &m) == nil && m.Method == "ping" {
				ag.post([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":{}}`))
				continue
			}
			out <- data
		}
	}()
	return out
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
