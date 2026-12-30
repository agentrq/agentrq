// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// parts is an add-on with a part of every kind, which records what the
// server gives it.
type parts struct {
	mu      sync.Mutex
	host    addon.Host
	built   bool
	changed []addon.Task
	heard   []addon.Message
	checked []addon.Trigger
}

type noteParams struct {
	Text string `json:"text" jsonschema:"The note"`
}

func (p *parts) addOn() addon.AddOn {
	return addon.AddOn{Name: "parts", Block: "parts", Hooks: addon.Hooks{TaskChanged: func(_ *gorm.DB, t addon.Task) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.changed = append(p.changed, t)
		return nil
	}}, Build: func(h addon.Host) (addon.Parts, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.host, p.built = h, true
		return addon.Parts{
			Messages: func(_ context.Context, m addon.Message) {
				p.mu.Lock()
				defer p.mu.Unlock()
				p.heard = append(p.heard, m)
			},
			WorkspaceTools: []addon.Tool{{Name: "notes", Summary: "The workspace's notes.", Description: "Notes.", Title: "Notes", Reference: "# Notes\n",
				Actions: []addon.ToolAction{addon.NewToolAction("add", "Add a note.", func(ctx context.Context, call addon.ToolCall, n noteParams) (string, error) {
					if n.Text == "" {
						return "", errors.New("a note has text")
					}
					return fmt.Sprintf("%s by %d in %d, from %s", n.Text, call.UserID, call.WorkspaceID, h.Caller(ctx).Origin), nil
				})}}},
			WorkspaceGet: addon.WorkspaceGet{Summary: "And its notes.", Text: func(context.Context, addon.ToolCall) (string, error) { return "\nNotes: 0", nil }},
			SupervisorTools: []addon.Tool{{Name: "boards", Summary: "Boards.", Setup: "Read the boards.",
				Actions: []addon.ToolAction{addon.NewToolAction("list", "List boards.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "none", nil })}}},
			SupervisorInstructions: "- `boards`: the account's boards.",
			Triggers: &addon.TriggerTarget{Kind: "box",
				Check: func(_ context.Context, t addon.Trigger) error {
					p.mu.Lock()
					defer p.mu.Unlock()
					p.checked = append(p.checked, t)
					if t.TargetID != 7 {
						return addon.ErrNotFound
					}
					return nil
				},
				Fire: func(context.Context, addon.Trigger, string, string) error { return nil },
				Made: func(context.Context, int64, int64) (any, error) { return []string{"a box"}, nil },
				Key:  "boxes",
			},
		}, nil
	}}
}

// partsOn turns the parts add-on on in the app's config.
func partsOn(t *testing.T) func(*Config) {
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"parts": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

// signedIn is a signed-in request of the account userID to a's server.
func signedIn(t *testing.T, a *App, userID int64, method, path string, body any) (int, string) {
	t.Helper()
	email := "pins@example.com"
	if userID == rootaccount.ID {
		email = rootaccount.Email // as a sign-in makes root's session
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(userID).String(), monoflake.ID(userID).String(), email, "Pins", "")
	if err != nil {
		t.Fatal(err)
	}
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req := httptest.NewRequest(method, "http://localhost"+path, r)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// An add-on's parts are served: its hooks run in the server's changes, it
// hears messages, its workspace tools and its part of workspace get are an
// agent's, its triggers are checked and listed, and its host creates tasks
// and tells open pages of its changes.
func TestAnAddOnsPartsAreServed(t *testing.T) {
	p := &parts{}
	withAddOns(t, p.addOn())
	a := newTestApp(t, partsOn(t), keepingAccounts(t), signingIn(t))
	repo := testRepo(a)
	ctx := context.Background()
	if _, err := repo.CreateUser(ctx, model.User{ID: pinUserID, Email: "pins@example.com", Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: pinWorkspaceID, UserID: pinUserID, Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	ag := connectPinAgent(t, a, pinUserID, pinWorkspaceID, "claude-code")

	want := fmt.Sprintf("hi by %d in %d, from mcp", pinUserID, pinWorkspaceID)
	if text, refused := ag.tool("notes", "add", map[string]any{"text": "hi"}); refused || text != want {
		t.Errorf("notes add = %q (refused: %v), want %q", text, refused, want)
	}
	if text, refused := ag.tool("notes", "add", map[string]any{"text": ""}); !refused || !strings.Contains(text, "a note has text") {
		t.Errorf("a refused note = %q (refused: %v)", text, refused)
	}
	if text, _ := ag.tool("workspace", "get", nil); !strings.HasSuffix(text, "\nNotes: 0") {
		t.Errorf("workspace get = %q", text)
	}
	if text, _ := ag.tool("help", "", nil); !strings.Contains(text, "notes") {
		t.Errorf("help lists no notes: %q", text)
	}

	// A task the agent creates is a change the hooks run in; its reply is
	// heard.
	text, refused := ag.tool("task", "create", map[string]any{"title": "Write", "body": "it"})
	b62, ok := strings.CutPrefix(text, "task created with id=")
	if refused || !ok {
		t.Fatalf("create = %q", text)
	}
	if text, refused := ag.tool("task", "reply", map[string]any{"taskId": b62, "text": "done"}); refused {
		t.Fatalf("reply = %q", text)
	}
	taskID := monoflake.IDFromBase62(b62).Int64()
	p.mu.Lock()
	if len(p.changed) == 0 || p.changed[0].ID != taskID {
		t.Errorf("hooks saw %+v", p.changed)
	}
	if len(p.heard) != 1 || p.heard[0].TaskID != taskID || p.heard[0].Text != "done" || p.heard[0].WorkspaceID != pinWorkspaceID {
		t.Errorf("heard %+v", p.heard)
	}
	p.mu.Unlock()

	// The host creates a task as the new task form does, the add-on's rows
	// with it.
	var stored addon.Task
	made, err := p.host.CreateTask(ctx, addon.NewTask{UserID: pinUserID, WorkspaceID: pinWorkspaceID, Title: "From the add-on", AllowAllCommands: true, ChosenModel: "opus"},
		func(tx *gorm.DB, t addon.Task) error { stored = t; return nil })
	if err != nil || made.ID == 0 || stored.ID != made.ID || made.Status != "notstarted" || made.WorkspaceID != pinWorkspaceID {
		t.Fatalf("CreateTask = %+v, %v; stored %+v", made, err, stored)
	}
	row, err := repo.SystemGetTask(ctx, made.ID)
	if err != nil || !row.AllowAllCommands || row.CreatedBy != "human" || row.Assignee != "agent" {
		t.Errorf("the task's row: %+v, %v", row, err)
	}
	// What the server refuses, it words as its REST API does.
	var refusal *addon.Refusal
	if _, err := p.host.CreateTask(ctx, addon.NewTask{UserID: pinUserID, WorkspaceID: pinWorkspaceID, Title: "T", Assignee: "robot"}, nil); !errors.As(err, &refusal) ||
		refusal.Status != http.StatusUnprocessableEntity || refusal.Message != entity.ErrInvalidAssignee.Error() {
		t.Errorf("an assignee there is none of = %v", err)
	}
	// Another account, whose task the rate limit has not counted.
	if _, err := p.host.CreateTask(ctx, addon.NewTask{UserID: pinUserID + 1, WorkspaceID: pinWorkspaceID, Title: "T"}, nil); err != addon.ErrNotFound {
		t.Errorf("a workspace not the account's = %v", err)
	}

	// Open pages are told of the add-on's changes.
	user := monoflake.ID(pinUserID).String()
	if p.host.Listening(pinUserID) || p.host.AnyListening() {
		t.Error("listening with no page open")
	}
	ch := a.bus.Subscribe(0, user, user)
	defer a.bus.Unsubscribe(0, user, ch)
	if !p.host.Listening(pinUserID) || !p.host.AnyListening() {
		t.Error("not listening with a page open")
	}
	p.host.Live(pinUserID, addon.LiveEvent{Type: "parts.updated", Scope: 5, Payload: map[string]int{"n": 1}})
	// The task events of before may come first.
	deadline := time.After(5 * time.Second)
	for told := false; !told; {
		select {
		case got := <-ch:
			var e eventbus.Event
			data, _ := strings.CutPrefix(strings.TrimSpace(string(got)), "data: ")
			if json.Unmarshal([]byte(data), &e) == nil && e.Type == "parts.updated" {
				told = true
				if e.Scope != monoflake.ID(5).String() {
					t.Errorf("a page was told %s", got)
				}
			}
		case <-deadline:
			t.Fatal("no page was told")
		}
	}

	// A trigger into the add-on's target is checked by it, and the event's
	// tasks list what it made.
	ev, err := repo.CreateEvent(ctx, model.Event{ID: 4_200_100, UserID: pinUserID, Name: "shipped"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/events/" + monoflake.ID(ev.ID).String()
	code, body := signedIn(t, a, pinUserID, http.MethodPost, path+"/triggers", map[string]any{
		"title": "Ship", "targetKind": "box", "targetId": monoflake.ID(7).String(), "assignee": "human"})
	if code != http.StatusOK && code != http.StatusCreated || !strings.Contains(body, `"targetKind":"box"`) || strings.Contains(body, `"workspaceId"`) || strings.Contains(body, "human") {
		t.Errorf("POST triggers = %d %s", code, body)
	}
	if code, body := signedIn(t, a, pinUserID, http.MethodPost, path+"/triggers", map[string]any{
		"title": "Ship", "targetKind": "box", "targetId": monoflake.ID(8).String()}); code != http.StatusNotFound {
		t.Errorf("a target the add-on does not have = %d %s", code, body)
	}
	if code, body := signedIn(t, a, pinUserID, http.MethodGet, path+"/tasks", nil); code != http.StatusOK || !strings.Contains(body, `"made":{"boxes":["a box"]}`) {
		t.Errorf("GET tasks = %d %s", code, body)
	}
}

// An add-on's hooks run while it is off: its tables are there, and its rows
// follow the server's changes all the same.
func TestAnOffAddOnsHooksRun(t *testing.T) {
	p := &parts{}
	withAddOns(t, p.addOn())
	a := newTestApp(t, keepingAccounts(t))
	repo := testRepo(a)
	ctx := context.Background()
	if _, err := repo.CreateUser(ctx, model.User{ID: pinUserID, Email: "pins@example.com", Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: pinWorkspaceID, UserID: pinUserID, Name: "Pins"}); err != nil {
		t.Fatal(err)
	}
	task, err := repo.CreateTask(ctx, model.Task{ID: 4_200_200, UserID: pinUserID, WorkspaceID: pinWorkspaceID, Title: "Write", Status: "notstarted", CreatedBy: "human", Assignee: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	task.Status = "ongoing"
	if _, err := repo.UpdateTask(ctx, task, "Status"); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.built {
		t.Error("an add-on that is off was built")
	}
	if len(p.changed) == 0 || p.changed[len(p.changed)-1].ID != task.ID || p.changed[len(p.changed)-1].Status != "ongoing" {
		t.Errorf("hooks saw %+v", p.changed)
	}
}

// probeTool is a tool with one action.
func probeTool(name string) addon.Tool {
	return addon.Tool{Name: name, Actions: []addon.ToolAction{addon.NewToolAction("get", "Get.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "", nil })}}
}

func TestCheckAddOnParts(t *testing.T) {
	fire := func(context.Context, addon.Trigger, string, string) error { return nil }
	check := func(context.Context, addon.Trigger) error { return nil }
	made := func(context.Context, int64, int64) (any, error) { return nil, nil }
	before := []builtAddOn{{name: "first", parts: addon.Parts{
		WorkspaceTools: []addon.Tool{probeTool("notes")}, SupervisorTools: []addon.Tool{probeTool("boards")},
		Triggers: &addon.TriggerTarget{Kind: "box", Check: check, Fire: fire},
	}}}
	for name, tc := range map[string]struct {
		parts addon.Parts
		want  string
	}{
		"fine": {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("pads")}, SupervisorTools: []addon.Tool{probeTool("pads")},
			Triggers: &addon.TriggerTarget{Kind: "crate", Check: check, Fire: fire, Made: made, Key: "crates"}}, ""},
		"not a name":       {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("Notes2")}}, `workspace tool "Notes2" is not a name`},
		"a core tool":      {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("memory")}}, "the workspace server has its own memory tool"},
		"a retired tool":   {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("reply")}}, "the workspace server has its own reply tool"},
		"a supervisor one": {addon.Parts{SupervisorTools: []addon.Tool{probeTool("machines")}}, "the supervisor server has its own machines tool"},
		"another's":        {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("notes")}}, "first already has a tool notes"},
		"another's, there": {addon.Parts{SupervisorTools: []addon.Tool{probeTool("notes")}}, "first already has a tool notes"},
		"a supervisor's":   {addon.Parts{WorkspaceTools: []addon.Tool{probeTool("machines")}}, "the supervisor server has its own machines tool"},
		"twice":            {addon.Parts{SupervisorTools: []addon.Tool{probeTool("pads"), probeTool("pads")}}, "it has the supervisor tool pads twice"},
		"no actions":       {addon.Parts{WorkspaceTools: []addon.Tool{{Name: "pads"}}}, "workspace tool pads has no actions"},
		"a bare action":    {addon.Parts{WorkspaceTools: []addon.Tool{{Name: "pads", Actions: []addon.ToolAction{{Name: "get"}}}}}, `action "get" is not made by NewToolAction`},
		"an action twice": {addon.Parts{WorkspaceTools: []addon.Tool{{Name: "pads", Actions: append(probeTool("x").Actions, probeTool("x").Actions...)}}},
			`action "get" is not made by NewToolAction, or is there twice`},
		"not a kind":   {addon.Parts{Triggers: &addon.TriggerTarget{Kind: "Box", Check: check, Fire: fire}}, `trigger target "Box" is not a kind`},
		"no fire":      {addon.Parts{Triggers: &addon.TriggerTarget{Kind: "crate", Check: check}}, "needs Check and Fire"},
		"made, no key": {addon.Parts{Triggers: &addon.TriggerTarget{Kind: "crate", Check: check, Fire: fire, Made: made}}, "names Made and Key together"},
		"another kind": {addon.Parts{Triggers: &addon.TriggerTarget{Kind: "box", Check: check, Fire: fire}}, "first already has the trigger target box"},
		"no version":   {addon.Parts{AccountData: &addon.AccountData{}}, "AccountData needs a Version from 1, Export, Check and Write"},
		"no write": {addon.Parts{AccountData: &addon.AccountData{Version: 1,
			Export: func(context.Context, int64) (json.RawMessage, error) { return nil, nil },
			Check: func(*gorm.DB, addon.AccountDataImport) (addon.AccountDataResult, error) {
				return addon.AccountDataResult{}, nil
			},
		}}, "AccountData needs"},
	} {
		err := checkAddOnParts("second", tc.parts, before)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	// buildAddOns refuses an add-on whose parts clash.
	svc, err := config.Overlay(bundledConfig(t), map[string][]byte{"clash": []byte("enabled: true\n")})
	if err != nil {
		t.Fatal(err)
	}
	withAddOns(t, addon.AddOn{Name: "clash", Block: "clash", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{WorkspaceTools: []addon.Tool{probeTool("task")}}, nil
	}})
	if _, _, err := buildAddOns(svc, noHost); err == nil || !strings.Contains(err.Error(), "own task tool") {
		t.Errorf("a clashing add-on was built: %v", err)
	}
}

// The sections reach the controller in the order their add-ons registered,
// each under its add-on's name.
func TestAddOnAccountData(t *testing.T) {
	got := addOnCrud([]builtAddOn{
		{name: "teams", parts: addon.Parts{AccountData: &addon.AccountData{Version: 2}}}, {name: "none"},
		{name: "projects", parts: addon.Parts{AccountData: &addon.AccountData{Version: 1}, Triggers: &addon.TriggerTarget{Kind: "project"}}},
	}).AccountData
	if len(got) != 2 || got[0].TriggerKind != "" || got[1].TriggerKind != "project" {
		t.Errorf("the sections' triggers are of %+v", got)
	}
	if len(got) != 2 || got[0].Name != "teams" || got[0].Version != 2 || got[1].Name != "projects" {
		t.Errorf("sections %+v", got)
	}
}

// Sign-up reads the seats every add-on reserves, at the time it asks; any
// failure stops it.
func TestAddOnReservedSeats(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1700000000, 0)
	boom := errors.New("boom")
	reserve := func(addrs []string, err error) func(context.Context, time.Time) ([]string, error) {
		return func(_ context.Context, at time.Time) ([]string, error) {
			if !at.Equal(now) {
				t.Errorf("asked at %v", at)
			}
			return addrs, err
		}
	}
	c := addOnCrud([]builtAddOn{{name: "a", parts: addon.Parts{ReservedSeats: reserve([]string{"x@example.com"}, nil)}}, {name: "b"},
		{name: "c", parts: addon.Parts{ReservedSeats: reserve([]string{"y@example.com", "x@example.com"}, nil)}}})
	if got, err := c.ReservedSeats(ctx, now); err != nil || strings.Join(got, ",") != "x@example.com,y@example.com,x@example.com" {
		t.Errorf("reserved %v, %v", got, err)
	}
	c = addOnCrud([]builtAddOn{{name: "a", parts: addon.Parts{ReservedSeats: reserve(nil, boom)}}, {name: "c", parts: addon.Parts{ReservedSeats: reserve([]string{"y@example.com"}, nil)}}})
	if _, err := c.ReservedSeats(ctx, now); !errors.Is(err, boom) {
		t.Errorf("a failing add-on: %v", err)
	}
}

// The consent page reads every add-on's labels, in the order they
// registered; one with none to read gives nothing.
func TestAddOnConsentLabels(t *testing.T) {
	none := func(context.Context, int64) (map[int64][]string, error) { return nil, nil }
	c := addOnCrud([]builtAddOn{{name: "a", parts: addon.Parts{ConsentLabels: &addon.ConsentLabels{Labels: none, Find: "board"}}}, {name: "b"},
		{name: "c", parts: addon.Parts{ConsentLabels: &addon.ConsentLabels{Find: "nothing"}}}})
	if len(c.ConsentLabels) != 1 || c.ConsentLabels[0].Find != "board" {
		t.Errorf("labels %+v", c.ConsentLabels)
	}
}

// A workspace's agent reads every add-on's texts, in the order they
// registered; any failure stops the read, and with none there is no reader.
func TestAddOnWorkspaceTexts(t *testing.T) {
	ctx := context.Background()
	give := func(name string, err error) func(context.Context, int64) ([]addon.WorkspaceText, error) {
		return func(_ context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
			return []addon.WorkspaceText{{SourceName: name, SourceID: workspaceID}}, err
		}
	}
	if addOnWorkspaceTexts([]builtAddOn{{name: "a"}}) != nil {
		t.Error("a reader with no add-on texts")
	}
	read := addOnWorkspaceTexts([]builtAddOn{{name: "a", parts: addon.Parts{WorkspaceTexts: give("a", nil)}}, {name: "b"}, {name: "c", parts: addon.Parts{WorkspaceTexts: give("c", nil)}}})
	texts, err := read(ctx, 7)
	if err != nil || len(texts) != 2 || texts[0].SourceName != "a" || texts[1].SourceName != "c" || texts[1].SourceID != 7 {
		t.Errorf("texts %+v, %v", texts, err)
	}
	boom := errors.New("boom")
	if _, err := addOnWorkspaceTexts([]builtAddOn{{name: "a", parts: addon.Parts{WorkspaceTexts: give("a", boom)}}})(ctx, 7); !errors.Is(err, boom) {
		t.Errorf("a failing add-on: %v", err)
	}
	if addOnCrud([]builtAddOn{{name: "a", parts: addon.Parts{WorkspaceTexts: give("a", nil)}}}).WorkspaceTexts == nil {
		t.Error("crud reads no add-on texts")
	}
}

// A doc an account does not own is read as the owner the first add-on to
// give access names; an add-on's failure is passed on, and with none to
// give any there is no access.
func TestAddOnPanoAccess(t *testing.T) {
	ctx := context.Background()
	give := func(docID, owner int64, err error) func(context.Context, int64, int64) (int64, error) {
		return func(_ context.Context, _, id int64) (int64, error) {
			if err != nil {
				return 0, err
			}
			if id != docID {
				return 0, addon.ErrNotFound
			}
			return owner, nil
		}
	}
	if addOnPanoAccess([]builtAddOn{{name: "a"}}) != nil {
		t.Error("access with no add-on to give it")
	}
	access := addOnPanoAccess([]builtAddOn{{name: "a", parts: addon.Parts{PanoAccess: give(1, 10, nil)}}, {name: "b"}, {name: "c", parts: addon.Parts{PanoAccess: give(2, 20, nil)}}})
	for doc, want := range map[int64]int64{1: 10, 2: 20} {
		if owner, err := access(ctx, 5, doc); err != nil || owner != want {
			t.Errorf("doc %d: owner %d, %v; want %d", doc, owner, err, want)
		}
	}
	if _, err := access(ctx, 5, 3); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a doc no add-on gives: %v", err)
	}
	boom := errors.New("boom")
	failing := addOnPanoAccess([]builtAddOn{{name: "a", parts: addon.Parts{PanoAccess: give(0, 0, boom)}}, {name: "c", parts: addon.Parts{PanoAccess: give(2, 20, nil)}}})
	if _, err := failing(ctx, 5, 2); !errors.Is(err, boom) {
		t.Errorf("a failing add-on: %v", err)
	}
}

// One add-on's shared memory, the first registered that gives one, named;
// Git Sync pushes its peers, and none when no add-on gives any.
func TestAddOnWorkspaceMemory(t *testing.T) {
	first, second := &addon.WorkspaceMemory{NotPeer: "first"}, &addon.WorkspaceMemory{NotPeer: "second"}
	if got, by := addOnWorkspaceMemory([]builtAddOn{{name: "a"}, {name: "b", parts: addon.Parts{WorkspaceMemory: first}}, {name: "c", parts: addon.Parts{WorkspaceMemory: second}}}); got != first || by != "b" {
		t.Errorf("memory %+v, by %q", got, by)
	}
	if got, by := addOnWorkspaceMemory([]builtAddOn{{name: "a"}}); got != nil || by != "" || memoryPeers(nil) != nil {
		t.Error("shared memory with no add-on to give it")
	}
	first.Peers = func(context.Context, int64, int64) ([]addon.MemoryPeer, error) {
		return []addon.MemoryPeer{{WorkspaceID: 9}}, nil
	}
	if peers, err := memoryPeers(first)(context.Background(), 1, 2); err != nil || len(peers) != 1 || peers[0].WorkspaceID != 9 {
		t.Errorf("peers %v, %v", peers, err)
	}
}

func TestAddOnPartsOfEachServer(t *testing.T) {
	var heard []string
	hear := func(name string) func(context.Context, addon.Message) {
		return func(context.Context, addon.Message) { heard = append(heard, name) }
	}
	box := &addon.TriggerTarget{Kind: "box"}
	text := func(context.Context, addon.ToolCall) (string, error) { return "", nil }
	built := []builtAddOn{
		{name: "a", parts: addon.Parts{Messages: hear("a"), WorkspaceTools: []addon.Tool{probeTool("notes")}, WorkspaceGet: addon.WorkspaceGet{Summary: "A."},
			SupervisorTools: []addon.Tool{probeTool("boards")}, SupervisorInstructions: "- boards", Triggers: box}},
		{name: "b"},
		{name: "c", parts: addon.Parts{Messages: hear("c"), WorkspaceGet: addon.WorkspaceGet{Text: text}}},
	}
	all := []addon.AddOn{{Name: "a"}, {Name: "b", Hooks: addon.Hooks{WorkspaceDeleted: func(*gorm.DB, int64) error { return nil }}}, {Name: "c"}}
	if hooks := addOnHooks(all); len(hooks) != 3 || hooks[1].WorkspaceDeleted == nil {
		t.Errorf("hooks %+v", hooks)
	}
	c := addOnCrud(built)
	c.Messages(context.Background(), addon.Message{})
	if strings.Join(heard, ",") != "a,c" || len(c.Triggers) != 1 || c.Triggers[0] != box {
		t.Errorf("heard by %v, triggers %v", heard, c.Triggers)
	}
	if c := addOnCrud(built[1:2]); c.Messages != nil || c.Triggers != nil || c.ReservedSeats != nil {
		t.Errorf("an add-on with neither: %+v", c)
	}
	tools, gets := addOnWorkspaceParts(built)
	if len(tools) != 1 || tools[0].Name != "notes" || len(gets) != 2 || gets[0].Summary != "A." || gets[1].Text == nil {
		t.Errorf("workspace parts %+v, %+v", tools, gets)
	}
	register := func(_ context.Context, a entity.TaskAgent) entity.TaskAgent { return a }
	sup := addOnSupervisorParts(built, register)
	if len(sup.Tools) != 1 || sup.Tools[0].Name != "boards" || strings.Join(sup.Instructions, "") != "- boards" ||
		strings.Join(sup.TriggerKinds, "") != "box" || sup.RegisterTaskAgent == nil {
		t.Errorf("supervisor parts %+v", sup)
	}
	if labels := addOnToolLabels(built); len(labels) != 2 || labels["notes"] != "a.notes" || labels["boards"] != "a.boards" {
		t.Errorf("tool labels %v", labels)
	}
}

// tasksStoring records the task request Host.CreateTask makes, and runs its
// store on a task row.
type tasksStoring struct {
	got entity.CreateTaskRequest
	err error
}

func (c *tasksStoring) CreateTaskStoring(_ context.Context, req entity.CreateTaskRequest, store crud.TaskStore) (*entity.CreateTaskResponse, error) {
	c.got = req
	if c.err != nil {
		return nil, c.err
	}
	if store != nil {
		if err := store(nil, model.Task{ID: 9, Title: req.Task.Title}); err != nil {
			return nil, fmt.Errorf("create task: %w", err)
		}
	}
	return &entity.CreateTaskResponse{Task: entity.Task{ID: 9, UserID: 1, WorkspaceID: req.Task.WorkspaceID, Title: req.Task.Title, Status: req.Task.Status}}, nil
}

// An add-on's task is made as the new task form makes one, or as an agent
// makes one when an agent makes the change.
func TestCreateAddOnTask(t *testing.T) {
	c := &tasksStoring{}
	got, err := createAddOnTask(context.Background(), c, addon.NewTask{UserID: 1, WorkspaceID: 2, Title: "T", Body: "B", Assignee: "human",
		AllowAllCommands: true, ClearContext: true, ChosenAgent: "claude", ChosenModel: "opus", ChosenEffort: "high"}, nil)
	want := entity.Task{WorkspaceID: 2, CreatedBy: "human", Assignee: "human", Title: "T", Body: "B", Status: "notstarted",
		AllowAllCommands: true, ClearContext: true, ChosenAgent: "claude", ChosenModel: "opus", ChosenEffort: "high"}
	if err != nil || got.ID != 9 || c.got.UserID != monoflake.ID(1).String() || c.got.BySupervisor {
		t.Errorf("created %+v, %v from %+v", got, err, c.got)
	}
	if g := c.got.Task; g.WorkspaceID != want.WorkspaceID || g.CreatedBy != want.CreatedBy || g.Assignee != want.Assignee || g.Title != want.Title ||
		g.Body != want.Body || g.Status != want.Status || g.AllowAllCommands != want.AllowAllCommands || g.ClearContext != want.ClearContext ||
		g.ChosenAgent != want.ChosenAgent || g.ChosenModel != want.ChosenModel || g.ChosenEffort != want.ChosenEffort {
		t.Errorf("asked %+v, want %+v", g, want)
	}
	// The supervisor's, or over MCP, is an agent's; with no assignee, for
	// an agent.
	var stored addon.Task
	if _, err := createAddOnTask(context.Background(), c, addon.NewTask{BySupervisor: true}, func(_ *gorm.DB, t addon.Task) error { stored = t; return nil }); err != nil ||
		c.got.Task.CreatedBy != "agent" || c.got.Task.Assignee != "agent" || !c.got.BySupervisor || stored.ID != 9 {
		t.Errorf("by the supervisor: %+v, %v, stored %+v", c.got, err, stored)
	}
	if _, err := createAddOnTask(entity.WithOrigin(context.Background(), entity.OriginMCP), c, addon.NewTask{}, nil); err != nil || c.got.Task.CreatedBy != "agent" {
		t.Errorf("over MCP: %+v, %v", c.got, err)
	}
	// The store's error is the add-on's, as it is, even one that reads as
	// the server's.
	failing := errors.New("rate limit exceeded")
	var refusal *addon.Refusal
	if _, err := createAddOnTask(context.Background(), c, addon.NewTask{}, func(*gorm.DB, addon.Task) error { return failing }); !errors.Is(err, failing) || errors.As(err, &refusal) {
		t.Errorf("a store that refuses: %v", err)
	}
	// The server's refusals are worded as its REST API words them; not
	// found is addon.ErrNotFound, and anything else is as it is.
	for _, tc := range []struct {
		err    error
		status int
		msg    string
	}{
		{fmt.Errorf("rate limit exceeded"), http.StatusTooManyRequests, "rate limit exceeded"},
		{entity.ErrInvalidAssignee, http.StatusUnprocessableEntity, entity.ErrInvalidAssignee.Error()},
	} {
		c.err = tc.err
		_, err := createAddOnTask(context.Background(), c, addon.NewTask{}, nil)
		if !errors.As(err, &refusal) || refusal.Status != tc.status || refusal.Message != tc.msg || err.Error() != tc.msg {
			t.Errorf("%v = %#v", tc.err, err)
		}
	}
	c.err = fmt.Errorf("get workspace: %w", entity.ErrNotFound)
	if _, err := createAddOnTask(context.Background(), c, addon.NewTask{}, nil); err != addon.ErrNotFound {
		t.Errorf("no workspace: %v", err)
	}
	unknown := errors.New("disk full")
	c.err = unknown
	if _, err := createAddOnTask(context.Background(), c, addon.NewTask{}, nil); err != unknown {
		t.Errorf("a task that failed: %v", err)
	}
}

// One add-on's workspace skills, the first registered that gives some.
func TestAddOnWorkspaceSkills(t *testing.T) {
	first, second := &addon.WorkspaceSkills{SaveFields: []addon.SkillField{{Name: "a"}}}, &addon.WorkspaceSkills{}
	if got := addOnWorkspaceSkills([]builtAddOn{{name: "a"}, {name: "b", parts: addon.Parts{WorkspaceSkills: first}}, {name: "c", parts: addon.Parts{WorkspaceSkills: second}}}); got != first {
		t.Errorf("skills %+v", got)
	}
	if addOnWorkspaceSkills([]builtAddOn{{name: "a"}}) != nil {
		t.Error("workspace skills with no add-on to give them")
	}
}

// Every add-on that takes part in Git Sync does, in the order they
// registered, under its name.
func TestAddOnGitSync(t *testing.T) {
	kit, crews := &addon.GitSync{}, &addon.GitSync{}
	got := addOnGitSync([]builtAddOn{{name: "a"}, {name: "kit", parts: addon.Parts{GitSync: kit}}, {name: "crews", parts: addon.Parts{GitSync: crews}}})
	if len(got) != 2 || got[0].Name != "kit" || got[0].GitSync != kit || got[1].Name != "crews" || got[1].GitSync != crews {
		t.Fatalf("git sync parts %+v", got)
	}
	if addOnGitSync(nil) != nil {
		t.Fatal("no add-on gave parts")
	}
}

// A kind of file says all the server needs of it, and is nobody else's.
func TestCheckDataFiles(t *testing.T) {
	whole := func() addon.DataFile {
		may := func(context.Context, addon.DataFileQuery) error { return nil }
		bring := func(*gorm.DB, addon.DataFileImport) (addon.DataFileResult, error) { return addon.DataFileResult{}, nil }
		return addon.DataFile{
			Kind: "team", Version: 1, Name: "a team's export", Where: "in its settings", PerDay: 10, MayExport: may, MayImport: may, Check: bring, Write: bring,
			Export: func(context.Context, addon.DataFileQuery, addon.DataFileWriter) ([]addon.DataNote, error) {
				return nil, nil
			},
		}
	}
	before := []builtAddOn{{name: "teams", parts: addon.Parts{DataFiles: []addon.DataFile{{Kind: "taken"}}}}}
	for want, change := range map[string]func(d *addon.DataFile){
		"":                                        func(*addon.DataFile) {},
		`data file "Team" is not a kind`:          func(d *addon.DataFile) { d.Kind = "Team" },
		"there is a data file account already":    func(d *addon.DataFile) { d.Kind = "account" },
		"there is a data file taken already":      func(d *addon.DataFile) { d.Kind = "taken" },
		"team needs a Version and PerDay from 1":  func(d *addon.DataFile) { d.PerDay = 0 },
		"team needs MayExport, Export, MayImport": func(d *addon.DataFile) { d.Check = nil },
		"team needs both Store and Drop":          func(d *addon.DataFile) { d.Drop = func(context.Context, addon.DataFileQuery, any) {} },
	} {
		d := whole()
		change(&d)
		err := checkAddOnParts("new", addon.Parts{DataFiles: []addon.DataFile{d}}, before)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("answered %v, want %q", err, want)
		}
	}
	if err := checkAddOnParts("new", addon.Parts{DataFiles: []addon.DataFile{whole(), whole()}}, nil); err == nil {
		t.Error("one kind twice is taken")
	}
	if got := addOnCrud([]builtAddOn{{parts: addon.Parts{DataFiles: []addon.DataFile{whole()}}}}).DataFiles; len(got) != 1 || got[0].Kind != "team" {
		t.Errorf("the controller is given %+v", got)
	}
}

func TestAddOnCrud_DataFilesAndNotes(t *testing.T) {
	say := func(context.Context, int64, int64) ([]addon.DataNote, error) { return nil, nil }
	c := addOnCrud([]builtAddOn{{name: "a", parts: addon.Parts{ExportNotes: say, DataFiles: []addon.DataFile{{Kind: "team"}}}}, {name: "b"}})
	if len(c.ExportNotes) != 1 || len(c.DataFiles) != 1 {
		t.Errorf("wired %d notes and %d files", len(c.ExportNotes), len(c.DataFiles))
	}
}
