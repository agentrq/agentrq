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

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
)

// asker records the requests for a secret it opened.
type asker struct {
	got []entity.SecretAsk
	err error
}

func (a *asker) Ask(_ context.Context, ask entity.SecretAsk) (string, error) {
	a.got = append(a.got, ask)
	return "https://rq/secrets/request/tok", a.err
}

func secretParams() ElicitParams {
	return ElicitParams{TaskID: monoflake.ID(42).String(), Message: "The PagerDuty hook needs its webhook secret.", Mode: "secret", SecretName: "PD_SECRET"}
}

func TestHandleElicit_ASecretIsAskedForByLinkAndAnsweredWithItsName(t *testing.T) {
	e, closed := a2uiElicitEnv(t)
	a := &asker{}
	e.ps.SetSecrets(a)
	go func() {
		for range 500 {
			if e.ps.RespondToSecretElicitation(monoflake.ID(900).String()) == nil {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Error("the question was never asked")
	}()

	before := time.Now()
	res, _, err := e.ps.handleElicit(context.Background(), nil, secretParams())
	if err != nil || res.IsError {
		t.Fatalf("elicit = %v, %v", res, err)
	}
	if got := res.Content[0].(*mcp.TextContent).Text; got != `{"action":"accept","content":{"secretName":"PD_SECRET"}}` {
		t.Fatalf("answer = %s", got)
	}
	if len(a.got) != 1 {
		t.Fatalf("asked %d times", len(a.got))
	}
	ask := a.got[0]
	if ask.UserID != 7 || ask.WorkspaceID != 100 || ask.TaskID != 42 || ask.Name != "PD_SECRET" || ask.ElicitationID != monoflake.ID(900).String() ||
		ask.Message != "The PagerDuty hook needs its webhook secret." {
		t.Errorf("ask = %+v", ask)
	}
	// The link lasts as long as the question: 15 minutes unless asked.
	if d := ask.ExpiresAt.Sub(before); d < 15*time.Minute || d > 15*time.Minute+time.Minute {
		t.Errorf("the link expires in %v, want 15 minutes", d)
	}
	meta := e.metadata.(map[string]any)
	if meta["mode"] != "secret" || meta["url"] != "https://rq/secrets/request/tok" || meta["secretName"] != "PD_SECRET" ||
		meta["requestId"] != monoflake.ID(900).String() {
		t.Errorf("stored question = %v", meta)
	}
	if (*closed)["status"] != "accept" {
		t.Errorf("closed = %v", *closed)
	}
}

func TestHandleElicit_ASecretsLinkLastsTheTimeoutAsked(t *testing.T) {
	e, _ := a2uiElicitEnv(t)
	a := &asker{}
	e.ps.SetSecrets(a)
	p := secretParams()
	p.TimeoutSeconds = 1
	before := time.Now()
	res, _, _ := e.ps.handleElicit(context.Background(), nil, p)
	if res.IsError || res.Content[0].(*mcp.TextContent).Text != `{"action":"cancel"}` {
		t.Fatalf("elicit = %v", res.Content[0])
	}
	if d := a.got[0].ExpiresAt.Sub(before); d > 2*time.Second {
		t.Errorf("the link expires in %v, want the second asked", d)
	}
}

func TestHandleElicit_SecretRefusals(t *testing.T) {
	cases := []struct {
		name    string
		edit    func(p *ElicitParams)
		asker   SecretAsker
		refusal string
	}{
		{"no name", func(p *ElicitParams) { p.SecretName = "" }, &asker{}, "secretName is required when mode is 'secret'"},
		{"a url too", func(p *ElicitParams) { p.URL = "https://example.com" }, &asker{}, "mode 'secret' takes secretName, not requestedSchema or url"},
		{"a schema too", func(p *ElicitParams) { p.RequestedSchema = map[string]any{"type": "object"} }, &asker{}, "mode 'secret' takes secretName"},
		{"a name on a link", func(p *ElicitParams) { p.Mode, p.URL = "url", "https://example.com" }, &asker{}, "secretName needs mode 'secret'"},
		{"no secrets kept", func(*ElicitParams) {}, nil, "this server keeps no secrets"},
		{"a bad name", func(*ElicitParams) {}, &asker{err: &entity.SecretError{Kind: entity.SecretInvalid, Message: "secretName is capital letters"}}, "secretName is capital letters"},
		{"a failed save", func(*ElicitParams) {}, &asker{err: errors.New("db down")}, "failed to ask for the secret"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newA2UIReplyEnv(t)
			if c.asker != nil {
				e.ps.SetSecrets(c.asker)
			}
			p := secretParams()
			c.edit(&p)
			res, _, err := e.ps.handleElicit(context.Background(), nil, p)
			if err != nil || !res.IsError || !strings.HasPrefix(res.Content[0].(*mcp.TextContent).Text, c.refusal) {
				t.Errorf("elicit = %v, %v; want refused with %q", res.Content[0], err, c.refusal)
			}
			if e.replies != 0 {
				t.Errorf("a refused question was posted")
			}
		})
	}
}

// A secret's question is accepted only by its secure page: from anywhere
// else an accept is refused, and a decline reaches the agent with no content.
func TestHandleElicit_ASecretsQuestionIsAcceptedOnlyByItsPage(t *testing.T) {
	e, _ := a2uiElicitEnv(t)
	e.ps.SetSecrets(&asker{})
	requestID := monoflake.ID(900).String()
	refused := make(chan error, 1)
	go func() {
		for range 500 {
			err := e.ps.RespondToElicitation(requestID, "accept", map[string]any{"secretName": "PD_SECRET", "value": "s3cr3t"})
			if errors.Is(err, ErrSecretAnsweredOnItsPage) {
				refused <- err
				_ = e.ps.RespondToElicitation(requestID, "decline", map[string]any{"value": "s3cr3t"})
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		refused <- errors.New("the question was never asked")
	}()
	res, _, err := e.ps.handleElicit(context.Background(), nil, secretParams())
	if err != nil || res.IsError {
		t.Fatalf("elicit = %v, %v", res, err)
	}
	if err := <-refused; !errors.Is(err, ErrSecretAnsweredOnItsPage) {
		t.Fatalf("an accept from the task = %v", err)
	}
	if got := res.Content[0].(*mcp.TextContent).Text; got != `{"action":"decline"}` {
		t.Fatalf("the agent got %s", got)
	}
}

func TestRespondToSecretElicitation_OnlyASecretsQuestion(t *testing.T) {
	e, _ := a2uiElicitEnv(t)
	requestID := monoflake.ID(900).String()
	answered := make(chan error, 1)
	go func() {
		for range 500 {
			e.ps.elicitationsMu.Lock()
			_, asked := e.ps.elicitations[requestID]
			e.ps.elicitationsMu.Unlock()
			if asked {
				answered <- e.ps.RespondToSecretElicitation(requestID)
				_ = e.ps.RespondToElicitation(requestID, "cancel", nil)
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		answered <- nil
	}()
	_, _, _ = e.ps.handleElicit(context.Background(), nil, a2uiElicitParams(a2uiTestQuestion))
	if err := <-answered; err == nil {
		t.Fatal("a question that is not a secret's took a secret's answer")
	}
	if err := e.ps.RespondToSecretElicitation("gone"); err == nil {
		t.Fatal("an unknown question took an answer")
	}
}
