// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
)

// hungCrud is a database that answers nothing while hung is set.
type hungCrud struct {
	flakyCrud
	hung atomic.Bool
}

func (c *hungCrud) CheckWorkspaceAccess(ctx context.Context, id int64, user string) (bool, error) {
	if c.hung.Load() {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return c.flakyCrud.CheckWorkspaceAccess(ctx, id, user)
}

// flakyCrud answers the access check as it was last told to.
type flakyCrud struct {
	mockCrud
	mu      sync.Mutex
	allowed bool
	err     error
}

func (c *flakyCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.allowed, c.err
}

func (c *flakyCrud) says(allowed bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.allowed, c.err = allowed, err
}

// doorProcess is a server whose workspace has task 42 ongoing, and counts the
// cards it posts.
func doorProcess(t *testing.T, door crud.Controller) (*process, *atomic.Int32) {
	t.Helper()
	var cards atomic.Int32
	task := entity.Task{ID: 42, Status: "ongoing", Assignee: "agent"}
	manager := mcpctrl.NewManager(func(workspaceID int64, userID string) *mcpctrl.WorkspaceServer {
		return mcpctrl.NewWorkspaceServer(
			workspaceID, 0, userID, "http://localhost",
			nil, nil, nil,
			func(context.Context, int64) (entity.Task, error) { return task, nil },
			func(context.Context, mcpctrl.ListTasksFilter) ([]entity.Task, error) { return []entity.Task{task}, nil },
			nil,
			func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
				return 700 + int64(cards.Add(1)), nil
			},
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, streamTokens, nil,
		)
	})
	mux := http.NewServeMux()
	New(Params{MCPManager: manager, TokenSvc: streamTokens, Crud: door, CIMD: &fakeCIMD{}, BaseURL: "https://agentrq.com", Mux: mux})
	p := &process{manager: manager, server: httptest.NewServer(mux)}
	t.Cleanup(func() {
		p.server.Close()
		manager.Remove(streamWorkspace)
	})
	return p, &cards
}

const askBody = `{"jsonrpc":"2.0","method":"notifications/claude/channel/permission_request","params":{"request_id":"r1","tool_name":"Bash","description":"run","input_preview":"ls"}}`

// Claude Code sends a permission request once. One that comes while the access
// check cannot be made is taken: asked if the check can be made within a few
// seconds, and refused otherwise, with word to ask again once it can.
func TestAPermissionRequestSentWhileTheDatabaseIsAway(t *testing.T) {
	away := errors.New("database unavailable")
	for name, backAfter := range map[string]time.Duration{"back within the tries": 100 * time.Millisecond, "away for longer": 0} {
		t.Run(name, func(t *testing.T) {
			crud := &flakyCrud{allowed: true}
			p, cards := doorProcess(t, crud)
			token := mintWorkspaceToken(t, streamWorkspaceID, "access")
			session := initialize(t, p, token)
			lines := p.open(t, token, session)
			until := func(words string) {
				t.Helper()
				for line := next(t, lines); !strings.Contains(line, words); line = next(t, lines) {
				}
			}

			crud.says(false, away)
			if backAfter != 0 {
				time.AfterFunc(backAfter, func() { crud.says(true, nil) })
			}
			if status, _, _ := p.post(t, token, session, askBody); status != http.StatusOK {
				t.Fatalf("the request was answered %d, want 200", status)
			}
			if backAfter != 0 {
				if n := cards.Load(); n != 1 {
					t.Fatalf("%d cards, want one", n)
				}
				return
			}
			until(`"behavior":"deny"`)
			crud.says(true, nil)
			until("Ask again if you still need it.")
			if n := cards.Load(); n != 1 { // the word of it on the task, and no card
				t.Errorf("%d messages posted", n)
			}
		})
	}
}

// The server closes the stream of a client that leaves its ping unanswered, and
// one refused does not come back: the answer it waits for would never reach it.
func TestAPingIsStillAnsweredWhileTheDatabaseIsAway(t *testing.T) {
	crud := &flakyCrud{allowed: true}
	p, _ := doorProcess(t, crud)
	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	session := initialize(t, p, token)
	const pong = `{"jsonrpc":"2.0","id":1,"result":{}}`

	crud.says(false, errors.New("database unavailable"))
	if status, _, _ := p.post(t, token, session, pong); status != http.StatusAccepted {
		t.Errorf("an answer to a ping was answered %d, want 202", status)
	}
	for name, tc := range map[string]struct{ session, body string }{
		"of an unknown session":    {"nobody", pong},
		"an answer with something": {session, `{"jsonrpc":"2.0","id":1,"result":{"action":"accept"}}`},
		"an error":                 {session, `{"jsonrpc":"2.0","id":1,"error":{"code":1,"message":"no"}}`},
		"no id":                    {session, `{"jsonrpc":"2.0","result":{}}`},
	} {
		if status, _, _ := p.post(t, token, tc.session, tc.body); status != http.StatusForbidden {
			t.Errorf("%s: answered %d, want 403", name, status)
		}
	}

	// Somebody the check can name as without access still gets nothing.
	crud.says(false, nil)
	if status, _, _ := p.post(t, token, session, pong); status == http.StatusAccepted {
		t.Error("an answer of somebody with no access was taken")
	}
}

// A database that hangs must not cost the stream either: the server waits only
// so long for the answer to its ping.
func TestAPingIsAnsweredInTimeWhileTheDatabaseHangs(t *testing.T) {
	was := pingCheckTimeout
	pingCheckTimeout = 50 * time.Millisecond
	t.Cleanup(func() { pingCheckTimeout = was })
	crud := &hungCrud{flakyCrud: flakyCrud{allowed: true}}
	p, _ := doorProcess(t, crud)
	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	session := initialize(t, p, token)

	crud.hung.Store(true)
	start := time.Now()
	if status, _, _ := p.post(t, token, session, `{"jsonrpc":"2.0","id":1,"result":{}}`); status != http.StatusAccepted {
		t.Errorf("answered %d, want 202", status)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("answered after %s", took)
	}
}

// Only a permission request of a session connected here is taken: the rest is
// refused as before.
func TestOnlyAConnectedSessionsPermissionRequestIsTaken(t *testing.T) {
	crud := &flakyCrud{allowed: true}
	p, _ := doorProcess(t, crud)
	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	session := initialize(t, p, token)
	crud.says(false, errors.New("database unavailable"))

	for name, tc := range map[string]struct{ session, body string }{
		"an unknown session": {"nobody", askBody},
		"a tool call":        {session, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`},
	} {
		if status, _, _ := p.post(t, token, tc.session, tc.body); status != http.StatusForbidden {
			t.Errorf("%s: answered %d, want 403", name, status)
		}
	}
	// A workspace with no server here yet: none is made for it.
	other := monoflake.ID(778).String()
	if status, _, _ := p.post(t, mintWorkspaceToken(t, other, "access"), session, askBody); status != http.StatusForbidden {
		t.Errorf("a workspace with no server: answered %d, want 403", status)
	}
	if p.manager.Running(778) != nil {
		t.Error("a server was made for a request that could not be checked")
	}
}
