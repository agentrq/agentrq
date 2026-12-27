// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// archive has ps find its workspace archived when it asks.
func archive(ps *WorkspaceServer) {
	ps.SetWritableCheck(func(context.Context) error { return entity.ErrWorkspaceArchived })
}

// Neither a saved rule nor allow-all allows a command in an archived
// workspace, and nobody is asked: the agent is told no.
func TestAnArchivedWorkspaceRefusesAPermissionRequest(t *testing.T) {
	for name, allowed := range map[string][]string{"asked": nil, "allowed by a rule": {"Bash"}} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t, allowed...)
			one := attachLink(c.ps, "one")
			archive(c.ps)
			c.ask("one", bash("r", "ls"))
			wantSent(t, one, "r=deny")
			c.want(t, 42, "")
			if got := c.rowStatuses(); got != "" {
				t.Errorf("rows say %q, want none", got)
			}
			if call := callNamed(c.ps, "r"); call != nil {
				t.Error("the request is still held")
			}
		})
	}
}

// An MCP agent is told why, so it does not take the no for a person's.
func TestAnArchivedRefusalSaysWhoseItIs(t *testing.T) {
	c := newCards(t)
	session, log := withMCPSession(t, c.ps)
	archive(c.ps)
	c.ask(session, bash("r", "ls"))
	for i := 0; i < 100 && channelPushesRead(log) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	got := log.String()
	if !strings.Contains(got, "archived and read-only, so the server refused the request to use Bash; no person denied it.") {
		t.Errorf("the agent was not told why: %s", got)
	}
	if !strings.Contains(got, `"behavior":"deny"`) {
		t.Errorf("the agent was not refused: %s", got)
	}
}

// What waited when the workspace was archived can still be refused, and not
// approved.
func TestAnArchivedWorkspaceTakesNoApproval(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	archive(c.ps)
	for _, behavior := range []string{"allow", "allow_always"} {
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, behavior)); !errors.Is(err, ErrArchivedAnswer) {
			t.Errorf("%s: %v", behavior, err)
		}
	}
	wantSent(t, one)
	c.want(t, 42, "pending")
	// Allow-all answers it no more than a person does.
	if n := c.ps.AllowOutstandingRequests(ctx, 42); n != 0 {
		t.Errorf("allow-all answered %d", n)
	}
	wantSent(t, one)
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "deny")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=deny")
}

func TestAnArchivedWorkspaceTakesNoQuestion(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	archive(c.ps)
	res, _, err := c.ps.handleElicit(ctx, nil, ElicitParams{TaskID: monoflake.ID(42).String(), Message: "?", Mode: "url", URL: "https://example.com", TimeoutSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultText(t, res); !res.IsError || got != "workspace is archived and read-only" {
		t.Errorf("elicit: %q", got)
	}
	if _, err := c.ps.AskHuman(ctx, 42, agentlink.Question{Message: "?", Mode: "url", URL: "https://example.com", Timeout: time.Second}); !errors.Is(err, ErrWorkspaceArchived) {
		t.Errorf("a native question: %v", err)
	}
	c.want(t, 42, "")
}

// A question asked before the workspace was archived takes no answer, only a
// dismissal.
func TestAnArchivedWorkspaceTakesNoAnswer(t *testing.T) {
	c := newCards(t)
	ch := c.ps.awaitAnswer("q")
	archive(c.ps)
	if err := c.ps.RespondToElicitation("q", "accept", nil); !errors.Is(err, ErrArchivedAnswer) {
		t.Errorf("accept: %v", err)
	}
	if err := c.ps.RespondToElicitation("q", "decline", nil); err != nil {
		t.Errorf("decline: %v", err)
	}
	select {
	case resp := <-ch:
		if resp.Action != "decline" {
			t.Errorf("the agent got %q", resp.Action)
		}
	default:
		t.Error("the agent got nothing")
	}
}

// A site tool that runs without asking is an automatic allow: an archived
// workspace keeps to the ones that only read.
func TestAnArchivedWorkspaceRunsOnlyReadingSiteTools(t *testing.T) {
	backend := &fakeSiteTools{shares: []entity.SiteShare{githubShare()}, text: "ok"}
	s := newSiteServer(t, backend, "accept", nil)
	archive(s.WorkspaceServer)
	for _, tool := range []string{"fork", "star"} {
		text, isErr := callSite(t, s, CallSiteToolParams{Site: siteGitHub, Tool: tool, TaskID: siteTask})
		if !isErr || len(backend.calls) != 0 {
			t.Errorf("%s ran: %q", tool, text)
		}
	}
	if len(s.asked) != 0 {
		t.Error("the human was asked")
	}
	if text, isErr := callSite(t, s, CallSiteToolParams{Site: siteGitHub, Tool: "search", TaskID: siteTask, Arguments: map[string]any{"q": "x"}}); isErr {
		t.Errorf("a reading tool was refused: %q", text)
	}
}

// A server told its workspace was archived refuses at once, whatever it could
// read.
func TestAServerToldItIsArchivedTakesNoQuestion(t *testing.T) {
	ps, _ := newLinkServer(t)
	at := time.Now()
	ps.UpdateArchivedAt(&at)
	if err := ps.writable(context.Background()); !errors.Is(err, entity.ErrWorkspaceArchived) {
		t.Errorf("writable: %v", err)
	}
	ps.UpdateArchivedAt(nil)
	if err := ps.writable(context.Background()); err != nil {
		t.Errorf("after unarchive: %v", err)
	}

	// Where the workspace can be read, what it says now decides: another
	// server may have unarchived it.
	ps.UpdateArchivedAt(&at)
	ps.SetWritableCheck(func(context.Context) error { return nil })
	if err := ps.writable(context.Background()); err != nil {
		t.Errorf("unarchived elsewhere: %v", err)
	}
}

// A native agent's writes, and the offer of the next task, ask too: a server
// that was never told refuses them.
func TestAServerNeverToldItIsArchivedStillRefuses(t *testing.T) {
	ps, _ := newLinkServer(t)
	archive(ps)
	ctx := context.Background()
	if _, err := ps.PostAgentReply(ctx, "one", 42, "hi"); !errors.Is(err, ErrWorkspaceArchived) {
		t.Errorf("reply: %v", err)
	}
	if _, err := ps.CreateHumanTask(ctx, "t", "b"); !errors.Is(err, ErrWorkspaceArchived) {
		t.Errorf("task: %v", err)
	}
	// A nil lister: no task is even looked for.
	if offered := ps.pollOnce(nil); offered != 0 {
		t.Errorf("offered %d", offered)
	}
}
