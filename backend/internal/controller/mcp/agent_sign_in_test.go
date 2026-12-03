// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/mustafaturan/monoflake"
)

// signInEvents reads the agent.signIn events published so far: the sign-in
// each carried, nil for none.
func signInEvents(t *testing.T, events chan []byte) []map[string]any {
	t.Helper()
	var got []map[string]any
	for {
		select {
		case raw := <-events:
			var e struct {
				Type    string `json:"type"`
				Payload struct {
					WorkspaceID string         `json:"workspaceId"`
					SignIn      map[string]any `json:"signIn"`
				} `json:"payload"`
			}
			line := strings.TrimSpace(strings.TrimPrefix(string(raw), "data: "))
			if err := json.Unmarshal([]byte(line), &e); err != nil || e.Type != "agent.signIn" {
				continue
			}
			if e.Payload.WorkspaceID != monoflake.ID(100).String() {
				t.Fatalf("event named workspace %q, want the server's", e.Payload.WorkspaceID)
			}
			got = append(got, e.Payload.SignIn)
		case <-time.After(50 * time.Millisecond):
			return got
		}
	}
}

// signInServer is a link server that can show a sign-in, with the events it
// publishes.
func signInServer(t *testing.T) (*WorkspaceServer, chan []byte) {
	t.Helper()
	ps, events := newLinkServer(t)
	ps.idgen = &fakeIDs{}
	return ps, events
}

// shown waits for the server to show a sign-in, and returns it.
func shown(t *testing.T, ps *WorkspaceServer) *agentlink.SignInRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if req := ps.AgentSignIn(); req != nil {
			return req
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no sign-in was shown")
	return nil
}

func TestAskToSignIn(t *testing.T) {
	ctx := context.Background()
	link := agentlink.Question{Mode: "url", Message: "Enter code ABCD-1234", URL: "https://auth.example/device"}

	t.Run("the link is shown on the workspace until the human answers", func(t *testing.T) {
		ps, events := signInServer(t)
		done := make(chan agentlink.Answer, 1)
		go func() {
			ans, err := ps.AskToSignIn(ctx, link)
			if err != nil {
				t.Errorf("AskToSignIn returned %v", err)
			}
			done <- ans
		}()

		req := shown(t, ps)
		if req.Message != link.Message || req.URL != link.URL || req.RequestID == "" ||
			req.ExpiresAt.Before(time.Now().Add(59*time.Minute)) || req.ExpiresAt.Nanosecond() != 0 {
			t.Fatalf("shown %+v, want the link for an hour, to the second", req)
		}
		if err := ps.RespondToElicitation(req.RequestID, "accept", nil); err != nil {
			t.Fatal(err)
		}
		if ans := <-done; ans.Action != "accept" {
			t.Fatalf("answered %+v, want accept", ans)
		}
		if ps.AgentSignIn() != nil {
			t.Fatal("the sign-in was still shown once answered")
		}
		got := signInEvents(t, events)
		if len(got) != 2 || got[0]["requestId"] != req.RequestID || got[0]["url"] != link.URL ||
			got[0]["message"] != link.Message || got[0]["expiresAt"] != req.ExpiresAt.Format(time.RFC3339) || got[1] != nil {
			t.Fatalf("events were %v, want the sign-in then none", got)
		}
	})

	t.Run("a second link replaces the first, which is cancelled", func(t *testing.T) {
		ps, events := signInServer(t)
		first := make(chan agentlink.Answer, 1)
		go func() {
			ans, _ := ps.AskToSignIn(ctx, link)
			first <- ans
		}()
		old := shown(t, ps)

		second := make(chan agentlink.Answer, 1)
		next := agentlink.Question{Mode: "url", Message: "Enter code EFGH-5678", URL: "https://auth.example/device2"}
		go func() {
			ans, _ := ps.AskToSignIn(ctx, next)
			second <- ans
		}()
		if ans := <-first; ans.Action != "cancel" {
			t.Fatalf("the first was answered %+v, want cancel", ans)
		}
		req := shown(t, ps)
		if req.RequestID == old.RequestID || req.URL != next.URL {
			t.Fatalf("shown %+v, want the second link", req)
		}
		if err := ps.RespondToElicitation(req.RequestID, "cancel", nil); err != nil {
			t.Fatal(err)
		}
		if ans := <-second; ans.Action != "cancel" {
			t.Fatalf("the second was answered %+v, want the human's cancel", ans)
		}
		// The first leaving does not clear the second: only the shown one does.
		got := signInEvents(t, events)
		if len(got) != 3 || got[0]["url"] != link.URL || got[1]["url"] != next.URL || got[2] != nil {
			t.Fatalf("events were %v, want the first, the second, then none", got)
		}
	})

	t.Run("the agent finishing the sign-in itself answers accept", func(t *testing.T) {
		ps, _ := signInServer(t)
		askCtx, stop := context.WithCancelCause(ctx)
		go func() {
			shown(t, ps)
			stop(agentlink.ErrQuestionCompleted)
		}()
		ans, err := ps.AskToSignIn(askCtx, link)
		if err != nil || ans.Action != "accept" {
			t.Fatalf("AskToSignIn returned (%+v, %v), want accept", ans, err)
		}
	})

	t.Run("an agent that stops waiting is told so", func(t *testing.T) {
		ps, _ := signInServer(t)
		askCtx, stop := context.WithCancel(ctx)
		go func() {
			shown(t, ps)
			stop()
		}()
		if _, err := ps.AskToSignIn(askCtx, link); !errors.Is(err, errAskCancelled) {
			t.Fatalf("AskToSignIn returned %v, want errAskCancelled", err)
		}
		if ps.AgentSignIn() != nil {
			t.Fatal("the sign-in was still shown")
		}
	})

	t.Run("a link nobody answers is cancelled when it expires", func(t *testing.T) {
		ps, _ := signInServer(t)
		ans, err := ps.AskToSignIn(ctx, agentlink.Question{Mode: "url", Message: link.Message, URL: link.URL, Timeout: time.Millisecond})
		if err != nil || ans.Action != "cancel" {
			t.Fatalf("AskToSignIn returned (%+v, %v), want cancel", ans, err)
		}
	})

	t.Run("only a url with its message and a web link is shown", func(t *testing.T) {
		ps, events := signInServer(t)
		for name, q := range map[string]agentlink.Question{
			"a form":     {Mode: "form", Message: "?", URL: "https://auth.example"},
			"no message": {Mode: "url", URL: "https://auth.example"},
			"no link":    {Mode: "url", Message: "?"},
			"a script":   {Mode: "url", Message: "?", URL: "javascript:alert(1)"},
			"a file":     {Mode: "url", Message: "?", URL: "file:///etc/passwd"},
			"no host":    {Mode: "url", Message: "?", URL: "https:///device"},
			"a relative": {Mode: "url", Message: "?", URL: "/device"},
			"not a url":  {Mode: "url", Message: "?", URL: "https://auth.example/%zz"},
		} {
			if _, err := ps.AskToSignIn(ctx, q); !errors.Is(err, ErrBadQuestion) {
				t.Errorf("%s: AskToSignIn returned %v, want ErrBadQuestion", name, err)
			}
		}
		if got := signInEvents(t, events); len(got) != 0 {
			t.Fatalf("events were %v, want none", got)
		}
	})

	t.Run("the payload of no sign-in is nil", func(t *testing.T) {
		if got := agentSignInPayload(nil); got != nil {
			t.Fatalf("payload was %v, want nil", got)
		}
	})
}

func TestPostSignInRequired(t *testing.T) {
	ctx := context.Background()

	t.Run("the note names the agent for the page's Sign in", func(t *testing.T) {
		rec := newEntryServer(t)
		id, err := rec.ps.PostSignInRequired(ctx, "acp1:a", 42, "⚠️ The agent needs you to sign in: press Sign in.", "example-agent")
		if err != nil || id == 0 {
			t.Fatalf("PostSignInRequired returned (%d, %v), want the message's id", id, err)
		}
		posted := rec.postedMessages()
		if len(posted) != 1 || posted[0].chatID != monoflake.ID(42).String() ||
			posted[0].metadata["type"] != "sign_in_required" || posted[0].metadata["agent"] != "example-agent" {
			t.Fatalf("posted %+v, want one sign_in_required note naming the agent", posted)
		}
	})

	t.Run("an archived workspace takes no note", func(t *testing.T) {
		rec := newEntryServer(t)
		now := time.Now()
		rec.ps.archivedAt = &now
		if _, err := rec.ps.PostSignInRequired(ctx, "acp1:a", 42, "note", "example-agent"); !errors.Is(err, ErrWorkspaceArchived) {
			t.Fatalf("PostSignInRequired returned %v, want ErrWorkspaceArchived", err)
		}
	})
}
