// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// archive has ps find its workspace archived when it asks.
func archive(ps *WorkspaceServer) {
	ps.SetWritableCheck(func(context.Context, bool) error { return entity.ErrWorkspaceArchived })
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
	// The notice goes first and the answer after it: waited for is the answer.
	for i := 0; i < 500 && !strings.Contains(log.String(), `"behavior":"deny"`); i++ {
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
	if err := c.ps.RespondToElicitation(context.Background(), "q", "accept", nil); !errors.Is(err, ErrArchivedAnswer) {
		t.Errorf("accept: %v", err)
	}
	if err := c.ps.RespondToElicitation(context.Background(), "q", "decline", nil); err != nil {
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
	ps.SetWritableCheck(func(context.Context, bool) error { return nil })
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

// The card of a request that waited through a restart is closed as it is
// refused: left pending, no one could answer it. It does not say a person
// denied it, and its row waits for nobody.
func TestAnArchivedWorkspaceClosesTheCardItRefuses(t *testing.T) {
	c := newCards(t)
	attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.want(t, 42, "pending")
	c.ps.calls = nil // the restart
	archive(c.ps)
	three := attachLink(c.ps, "three")
	c.ps.sessionTasks["three"] = 42
	c.ask("three", bash("r", "ls"))
	wantSent(t, three, "r=deny")
	c.want(t, 42, "cancelled")
	if got := c.rowStatuses(); got != "cancelled" {
		t.Errorf("rows say %q, want cancelled", got)
	}
}

// Reading stays: this server's actions that change nothing need no person,
// who could not approve them here.
func TestAnArchivedWorkspaceLetsItsOwnReadingToolsThrough(t *testing.T) {
	for name, tc := range map[string]struct{ tool, preview, want string }{
		"reading":             {"mcp__agentrq__memory", `{"action":"load"}`, "allow"},
		"the other name":      {"mcp__agentrq-workspace__task", `{"action":"get","payload":{}}`, "allow"},
		"help":                {"mcp__agentrq__help", `{}`, "allow"},
		"a tool's help":       {"mcp__agentrq__task", `{"action":"help"}`, "allow"},
		"writing":             {"mcp__agentrq__skills", `{"action":"save"}`, "deny"},
		"cut short":           {"mcp__agentrq__memory", `{"payload":{"name":"a`, "deny"},
		"an unknown tool":     {"mcp__agentrq__shell", `{"action":"load"}`, "deny"},
		"another server":      {"mcp__github__memory", `{"action":"load"}`, "deny"},
		"not an MCP tool":     {"Bash", `{"action":"load"}`, "deny"},
		"no tool in the name": {"mcp__agentrq", `{"action":"load"}`, "deny"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			one := attachLink(c.ps, "one")
			archive(c.ps)
			c.ask("one", agentlink.PermissionRequest{RequestID: "r", ToolName: tc.tool, InputPreview: tc.preview})
			wantSent(t, one, "r="+tc.want)
			c.want(t, 42, "")
			if got := c.rowStatuses(); got != "" {
				t.Errorf("rows say %q, want none", got)
			}
		})
	}
}

// The check is told what this server was told, for when the workspace cannot
// be read.
func TestTheWritableCheckHearsWhatTheServerWasTold(t *testing.T) {
	ps := &WorkspaceServer{}
	var told []bool
	ps.SetWritableCheck(func(_ context.Context, archived bool) error {
		told = append(told, archived)
		return nil
	})
	_ = ps.writable(context.Background())
	now := time.Now()
	ps.UpdateArchivedAt(&now)
	_ = ps.writable(context.Background())
	if !slices.Equal(told, []bool{false, true}) {
		t.Errorf("told %v", told)
	}
}

// A native agent's call has its row already: it says how the call was answered
// here, and waits for nobody.
func TestAnArchivedAnswerMovesTheRowTheCallHas(t *testing.T) {
	for name, tc := range map[string]struct{ tool, preview, sent, row string }{
		"refused": {"Bash", `{}`, "deny", "cancelled"},
		"reading": {"mcp__agentrq__memory", `{"action":"load"}`, "allow", "auto_allowed"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			one := attachLink(c.ps, "one")
			row := c.ps.persistToolCall(context.Background(), 42, agentlink.PermissionRequest{ToolName: tc.tool}, "pending")
			archive(c.ps)
			c.ask("one", agentlink.PermissionRequest{RequestID: "r", ToolName: tc.tool, InputPreview: tc.preview, ToolCallRowID: row})
			wantSent(t, one, "r="+tc.sent)
			if got := c.rowStatuses(); got != tc.row {
				t.Errorf("rows say %q, want %q", got, tc.row)
			}
		})
	}
}

// An allow that its agent has not got when the workspace is archived is a no,
// whoever gave it, and its card and tool call say so.
func TestAKeptAllowInAnArchivedWorkspaceIsANo(t *testing.T) {
	ctx := context.Background()
	t.Run("on its way to a native agent", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		archive(m.ps)
		if b, ok := m.ps.AnswerNow(ctx, lineID, "acp1:line:s1:c1"); !ok || b != "deny" {
			t.Errorf("the agent hears %q, %v, want deny", b, ok)
		}
		m.ps.AgentHasAnswer(ctx, lineID, "acp1:line:s1:c1")
		m.wants(t, "deny", false)
		if md := m.card(t, 5); md[messageMetadataClosed] != taskArchived {
			t.Errorf("the card is %v", md)
		}
		m.row(t, "denied")
	})
	t.Run("kept until the agent asks again", func(t *testing.T) {
		c := newCards(t)
		attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		c.ps.DetachAgentLink(ctx, "one")
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
			t.Fatalf("answered %v, want it held", err)
		}
		archive(c.ps)
		two := attachLink(c.ps, "two")
		c.ask("two", bash("r", "ls"))
		wantSent(t, two, "r=deny")
		c.want(t, 42, "deny")
	})
	t.Run("given by a rule", func(t *testing.T) {
		m := newMoving(t)
		link := &fakeLink{id: lineID}
		m.ps.AttachAgentLink(lineLink{link})
		archive(m.ps)
		call := &permissionCall{p: lsCall, taskID: 42, row: 7, session: lineID, answer: entity.PermissionVerdict{Behavior: "allow"}}
		if !m.ps.tellVerdict(ctx, lineID, call, "allow") || call.lost != taskArchived || !slices.Equal(link.verdicts, []string{call.p.RequestID + "=deny"}) {
			t.Errorf("told %q, its task was %q", link.verdicts, call.lost)
		}
	})
	t.Run("the answer to a question", func(t *testing.T) {
		m := newMoving(t)
		m.ps.keepAnswer("q", askedQuestion{link: lineID, taskID: 42}, "accept", time.Now())
		archive(m.ps)
		if b, ok := m.ps.AnswerNow(ctx, lineID, "q"); !ok || b != "cancel" {
			t.Errorf("the agent hears %q, %v, want cancel", b, ok)
		}
	})
	t.Run("but reading goes on", func(t *testing.T) {
		m := newMoving(t)
		m.line()
		archive(m.ps)
		read := agentlink.PermissionRequest{RequestID: "r", ToolName: "mcp__agentrq__memory", InputPreview: `{"action":"load"}`}
		m.ps.keepUnheard(&unheardVerdict{sessID: lineID, requestID: "r", taskID: 42, call: &permissionCall{p: read}, given: "allow"})
		if b, ok := m.ps.AnswerNow(ctx, lineID, "r"); !ok || b != "allow" {
			t.Errorf("the agent hears %q, %v, want allow", b, ok)
		}
	})
}

// archiving is what a workspace's row says of its archive.
type archiving struct {
	now   bool
	until time.Time
	fails int // reads, from now on
	reads int
}

func (a *archiving) of(ps *WorkspaceServer) *archiving {
	ps.SetArchivedCheck(func(context.Context) (bool, time.Time, error) {
		a.reads++
		if a.fails--; a.fails >= 0 {
			return false, time.Time{}, errNoDatabase
		}
		return a.now, a.until, nil
	})
	return a
}

// An approval in a workspace that cannot be read is tried again, and is a no
// if that does not help.
func TestAnApprovalInAWorkspaceThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:line:s1:c1"
	for n, want := range map[int]string{answerTries - 1: "allow", answerTries: "deny"} {
		m := newMoving(t)
		m.allowed(t)
		(&archiving{fails: n}).of(m.ps)
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != want {
			t.Errorf("%d reads fail: the agent hears %q, %v, want %q", n, b, ok, want)
		}
	}

	// Pressed now: the person may press again.
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	row := (&archiving{fails: 1000}).of(m.ps)
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); !errors.Is(err, entity.ErrAnswerNotSaved) || len(link.told()) != 0 {
		t.Fatalf("answered %v, the agent heard %v", err, link.told())
	}
	m.wants(t, "pending", false)
	row.fails = 0
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); err != nil || len(link.told()) != 1 {
		t.Fatalf("answered again: %v, the agent heard %v", err, link.told())
	}

	// A rule's has no card to wait on.
	row.fails = 1000
	call := &permissionCall{p: lsCall, taskID: 42, row: 7, session: lineID, answer: entity.PermissionVerdict{Behavior: "allow"}}
	if !m.ps.tellVerdict(ctx, lineID, call, "allow") || call.lost != taskUnread || !strings.HasSuffix(link.told()[1], "=deny") {
		t.Errorf("told %q, its task was %q", link.told(), call.lost)
	}
}

// An allow whose workspace was archived before its agent had it stays a no once
// the workspace is taken out again; one given after that counts.
func TestAnAllowFromBeforeTheArchive(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:line:s1:c1"
	for _, since := range []bool{true, false} {
		want, action := "allow", "accept"
		until := time.Now().Add(-time.Minute)
		if since {
			want, action, until = "deny", "cancel", time.Now().Add(time.Minute)
		}
		name := map[bool]string{true: "archived since", false: "archived before"}[since]
		t.Run(name+", on its way to a native agent", func(t *testing.T) {
			m := newMoving(t)
			m.allowed(t)
			(&archiving{until: until}).of(m.ps)
			if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != want {
				t.Errorf("the agent hears %q, %v, want %q", b, ok, want)
			}
			m.ps.AgentHasAnswer(ctx, lineID, id)
			m.wants(t, want, false)
			if md := m.card(t, 5); (md[messageMetadataClosed] == taskArchived) != since || md[messageMetadataAnswered] != nil {
				t.Errorf("the card is %v", md)
			}
		})
		t.Run(name+", kept until the agent asks again", func(t *testing.T) {
			c := newCards(t)
			attachLink(c.ps, "one")
			c.ask("one", bash("r", "ls"))
			c.ps.DetachAgentLink(ctx, "one")
			if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
				t.Fatalf("answered %v, want it held", err)
			}
			(&archiving{until: until}).of(c.ps)
			two := attachLink(c.ps, "two")
			c.ask("two", bash("r", "ls"))
			wantSent(t, two, "r="+want)
			c.want(t, 42, want)
		})
		t.Run(name+", kept here while the turn moves", func(t *testing.T) {
			m := newMoving(t)
			m.ps.routed = false // the card goes on waiting
			m.asked(t)
			if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); !errors.Is(err, ErrVerdictHeld) {
				t.Fatalf("answered %v, want it held", err)
			}
			m.wants(t, "pending", false)
			m.line()
			(&archiving{until: until}).of(m.ps)
			if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); b != want {
				t.Errorf("the agent hears %q, want %q", b, want)
			}
		})
		t.Run(name+", read off its card by another server", func(t *testing.T) {
			m := newMoving(t)
			m.line()
			at, _ := json.Marshal(time.Now())
			m.says(5, 1, "agent", strings.Replace(lsCard, `"status":"pending"`, `"status":"allow","heldForAgent":true,"answeredAt":`+string(at), 1))
			(&archiving{until: until}).of(m.ps)
			if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); b != want {
				t.Errorf("the agent hears %q, want %q", b, want)
			}
		})
		t.Run(name+", the answer to a question", func(t *testing.T) {
			m := newMoving(t)
			m.line()
			m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
			q := agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID}
			q.Card = m.ps.TakenQuestion(ctx, m.turn, q)
			if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); err != nil {
				t.Fatal(err)
			}
			(&archiving{until: until}).of(m.ps)
			if a, err := m.ps.AskHuman(ctx, 42, q); err != nil || a.Action != action {
				t.Errorf("answered %+v, %v, want %s", a, err, action)
			}
			if _, err := time.Parse(time.RFC3339, fmt.Sprint(m.card(t, 6)[messageMetadataAnswered])); err != nil {
				t.Errorf("the card does not say when: %v", m.card(t, 6))
			}
		})
	}
}

// An allow its agent had and did not act on is given again: its card still says
// when it was given, so an archive from before it does not make it a no.
func TestAnAllowGivenAgainAfterAnOlderArchive(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	(&archiving{until: time.Now().Add(-time.Hour)}).of(m.ps)
	m.allowed(t)
	m.ps.AnswerNow(ctx, lineID, lineRequest)
	m.ps.AgentHasAnswer(ctx, lineID, lineRequest)
	m.wants(t, "allow", false)
	again := lsCall
	again.Answered = true
	if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", again, noWait); b != "allow" {
		t.Errorf("the agent hears %q, want allow", b)
	}
}

// An answer to a question is weighed by when it was given, also one given
// before the question's waiting began.
func TestAnAnswerIsStampedAsItIsGiven(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.line()
	m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
	q := agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID}
	q.Card = m.ps.TakenQuestion(ctx, m.turn, q)
	if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	(&archiving{until: time.Now()}).of(m.ps) // archived and taken out since
	if a, err := m.ps.AskHuman(ctx, 42, q); err != nil || a.Action != "cancel" {
		t.Errorf("answered %+v, %v, want cancel", a, err)
	}
}

// A card refused as it was answered carries no mark of an answer still kept.
func TestARefusedCardIsNotKept(t *testing.T) {
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	(&archiving{now: true}).of(m.ps)
	_ = m.ps.SendPermissionVerdict(context.Background(), byID(42, "acp1:line:s1:c1", "allow"))
	if md := m.card(t, 5); md["status"] != "deny" || md[messageMetadataClosed] != taskArchived || md[messageMetadataHeld] != nil {
		t.Errorf("the card is %v", md)
	}
	if !slices.Equal(link.told(), []string{"acp1:line:s1:c1=deny"}) {
		t.Errorf("the agent heard %v", link.told())
	}
}
