// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// company is what a sign-in add-on says of who works on alice's account.
type company struct {
	mu     sync.Mutex
	others bool
	down   error
	// ran counts the runs of the tools' own-account actions.
	ran map[string]int
}

func (c *company) set(others bool, down error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.others, c.down = others, down
}

func (c *company) runs(tool string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ran[tool]
}

// vault is a tool with one action for anyone working in the account, one for
// its own person alone, and one that is theirs alone for some payloads.
func (c *company) vault(name string) addon.Tool {
	run := func(string) func(context.Context, addon.ToolCall, struct{}) (string, error) {
		return func(context.Context, addon.ToolCall, struct{}) (string, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.ran[name]++
			return "done", nil
		}
	}
	keep := addon.NewToolAction("keep", "Keep a key.", run("keep"))
	keep.OwnAccountOnly = true
	peek := addon.NewToolAction("peek", "Look.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "seen", nil })
	peek.Reads = true
	lend := addon.NewToolAction("lend", "Lend a paper, or a key.", func(ctx context.Context, call addon.ToolCall, p struct {
		Key bool `json:"key,omitempty"`
	}) (string, error) {
		if p.Key {
			if err := call.OwnAccount(ctx); err != nil {
				return "", err
			}
		}
		return "lent", nil
	})
	return addon.Tool{Name: name, Summary: "A vault.", Description: "A vault.", Title: "Vault", Actions: []addon.ToolAction{keep, peek, lend}}
}

func (c *company) start(t *testing.T, postgres bool) *Server {
	t.Helper()
	g := &signer{email: "alice@example.com"}
	signIn := g.addOn()
	build := signIn.Build
	signIn.Build = func(h addon.Host) (addon.Parts, error) {
		parts, err := build(h)
		parts.Authn.WorksOn = func(context.Context, int64, int64) (bool, error) { return false, nil }
		parts.Authn.Shared = func(_ context.Context, account int64) (bool, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.others && account == alice, c.down
		}
		return parts, err
	}
	vaults := addon.AddOn{Name: "vaults", Block: "vaults", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{SupervisorTools: []addon.Tool{c.vault("vault")}, WorkspaceTools: []addon.Tool{c.vault("drawer")}}, nil
	}}
	c.ran = map[string]int{}
	s := Start(t, Options{AddOns: append(keeping(signIn), vaults), Hosts: map[string]http.Handler{idHost: provider(&g.email)}, Postgres: postgres})
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddWorkspace(api, alice, "api")
	s.AddWorkspace(bobs, bob, "bobs")
	s.AddWorkspace(supervisor, alice, model.SupervisorWorkspaceName)
	return s
}

// bobs is bob's workspace, and supervisor alice's supervisor workspace.
const (
	bobs       = 9001
	supervisor = 9002
)

// account calls a tool of the supervisor server with token, and answers what
// the agent reads.
func account(s *Server, token, tool, arguments string) string {
	s.t.Helper()
	w := as(s, http.MethodPost, "/mcp", token, "application/json",
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+arguments+`}}`)
	if w.Code != http.StatusOK {
		s.t.Fatalf("%s: %d %s", tool, w.Code, w.Body)
	}
	return w.Body.String()
}

func TestWhileOthersWorkInAnAccountItsAgentsHaveAMembersRights(t *testing.T) {
	for name, postgres := range map[string]bool{"SQLite": false, "Postgres": true} {
		t.Run(name, func(t *testing.T) {
			c := &company{}
			s := c.start(t, postgres)
			token := func(of int64, launched bool) string {
				got, err := s.tokens.CreateSupervisorToken(b62(of), "", auth.SupervisorResource, "access")
				if launched {
					got, err = s.tokens.CreateSupervisorLaunchToken(b62(of), "", b62(supervisor), 0)
				}
				s.must(err)
				return got
			}
			// Connected while alice is alone, and kept for the whole test.
			running := s.Agent(alice, api)
			allowed, launched, bobsToken := token(alice, false), token(alice, true), token(bob, false)

			// The actions of the account's own person alone, as the supervisor
			// and the workspace's running agent reach them.
			own := map[string]func() string{
				"the enrolment code, an allowed app": func() string { return account(s, allowed, "machines", `{"action":"createEnrolmentCode"}`) },
				"the enrolment code, a launched agent": func() string {
					return account(s, launched, "machines", `{"action":"createEnrolmentCode"}`)
				},
				"the enrolment code, by its old name": func() string { return account(s, launched, "createEnrolmentCode", `{}`) },
				"an add-on's supervisor tool":         func() string { return account(s, launched, "vault", `{"action":"keep"}`) },
				"an add-on's workspace tool": func() string {
					text, _ := running.Tool("drawer", "keep", map[string]any{})
					return text
				},
			}
			check := func(when, refusal string) {
				t.Helper()
				before := [2]int{c.runs("vault"), c.runs("drawer")}
				var codes int64
				s.must(s.db.Table("enrolment_codes").Count(&codes).Error)
				for what, call := range own {
					got := call()
					if refusal == "" && strings.Contains(got, `"isError":true`) {
						t.Errorf("%s, %s: %s", when, what, got)
					}
					if refusal != "" && !strings.Contains(got, refusal) {
						t.Errorf("%s, %s: %s, want %q", when, what, got, refusal)
					}
				}
				// An action that asks for itself hears the same.
				lent := map[string]string{
					"the supervisor's": account(s, launched, "vault", `{"action":"lend","payload":{"key":true}}`),
				}
				if text, refused := running.Tool("drawer", "lend", map[string]any{"key": true}); refused {
					lent["the workspace's"] = `"isError":true ` + text
				} else {
					lent["the workspace's"] = text
				}
				for whose, got := range lent {
					if refusal == "" && strings.Contains(got, `"isError":true`) || refusal != "" && !strings.Contains(got, refusal) {
						t.Errorf("%s, %s own ask: %s, want %q", when, whose, got, refusal)
					}
				}
				after := [2]int{c.runs("vault"), c.runs("drawer")}
				var made int64
				s.must(s.db.Table("enrolment_codes").Count(&made).Error)
				if refusal == "" && (after != [2]int{before[0] + 1, before[1] + 1} || made != codes+3) {
					t.Errorf("%s: ran %v then %v, %d codes then %d", when, before, after, codes, made)
				}
				if refusal != "" && (after != before || made != codes) {
					t.Errorf("%s: a refused action ran: %v then %v, %d codes then %d", when, before, after, codes, made)
				}
			}

			check("alone", "")

			c.set(true, nil)
			check("once somebody joins", auth.ErrAgentNotOwner.Error())
			check("asked again", auth.ErrAgentNotOwner.Error())

			// The agent's own work goes on: a task, a message, a doc, a memory
			// and another agent's workspace.
			for what, got := range map[string]string{
				"a task":      account(s, launched, "task", `{"action":"create","payload":{"workspaceId":"`+b62(api)+`","title":"t","body":"b"}}`),
				"a doc":       account(s, launched, "pano", `{"action":"save","payload":{"title":"t","markdown":"m"}}`),
				"a workspace": account(s, launched, "workspace", `{"action":"create","payload":{"name":"new-one"}}`),
				"a fork":      account(s, launched, "workspace", `{"action":"fork","payload":{"workspaceId":"`+b62(api)+`","name":"api-fork"}}`),
				"an event":    account(s, launched, "events", `{"action":"create","payload":{"name":"release_tagged"}}`),
				"machines":    account(s, launched, "machines", `{"action":"list"}`),
				"a look":      account(s, launched, "vault", `{"action":"peek"}`),
				"a paper":     account(s, launched, "vault", `{"action":"lend"}`),
			} {
				if strings.Contains(got, `"isError":true`) || strings.Contains(got, `"error":`) {
					t.Errorf("while others work in the account, %s: %s", what, got)
				}
			}
			for action, payload := range map[string]map[string]any{
				"create": {"title": "t", "body": "b", "assignee": "human"},
			} {
				if text, refused := running.Tool("task", action, payload); refused {
					t.Errorf("the running agent's task %s: %s", action, text)
				}
			}

			// Another account is nobody else's.
			if got := account(s, bobsToken, "machines", `{"action":"createEnrolmentCode"}`); strings.Contains(got, `"isError":true`) {
				t.Errorf("bob, alone in theirs: %s", got)
			}

			c.set(false, errors.New("the database at 10.0.0.1 is away"))
			check("with no answer", auth.ErrAgentRightsUnknown.Error())
			if got := account(s, launched, "vault", `{"action":"keep"}`); strings.Contains(got, "10.0.0.1") {
				t.Errorf("the agent reads why the server failed: %s", got)
			}

			c.set(false, nil)
			check("alone again", "")
		})
	}
}
