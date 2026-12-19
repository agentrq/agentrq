// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildHook builds a built-in hook from wasm-hooks/ for wasip1.
func buildHook(t *testing.T, name string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), name+".wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", out, "./"+name)
	cmd.Dir = "../../../../wasm-hooks"
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", name, err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return wasm
}

// The built-in hooks are what the server runs, so each must pass its own
// checks, and the GitHub, Jira, Linear and Sentry ones must turn a genuine delivery
// into an event.
func TestBuiltInHooksRunOnTheServer(t *testing.T) {
	s := newService(t)
	s.maxPayloadSize = 65536
	// Each array input shows its own example, never another hook's (#1422).
	wantPlaceholders := map[string]map[string]string{
		"generic": {},
		"github":  {"branches": "main, release/*", "repositories": "agentrq/agentrq", "labels": "code-review", "authors": "octocat"},
		"jira":    {"assignees": "5b10ac8d82e05b22cc7d4ef5", "actors": "5b10ac8d82e05b22cc7d4ef5", "projects": "ABC, OPS", "labels": "bug, backend", "ignore": "712020:5c8f3d2a-9b1e-4c6d-8f7a-2e4b6d8a0c1f", "fields": "status, assignee", "commentKeywords": "/agent", "site": "https://acme.atlassian.net"},
		"linear":  {"assignees": "2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b", "actors": "2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b", "teams": "ENG, OPS", "labels": "agent, bug", "ignore": "9c1d7e3a-6f2b-4a8c-b5d4-3e7f1a9c2b6d", "fields": "status, assignee", "commentKeywords": "/agent"},
		"sentry":  {"projects": "backend, web"},
	}
	for name, want := range wantPlaceholders {
		m, _, err := s.Inspect(context.Background(), buildHook(t, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := map[string]string{}
		for _, in := range m.Inputs {
			if in.Placeholder != "" {
				got[in.Name] = in.Placeholder
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("the %s hook's inputs have placeholders %v, want %v", name, got, want)
		}
		// Only a secret the provider issues comes from it; one the human
		// makes up keeps the form's Generate button.
		var fromProvider []string
		for _, in := range m.Inputs {
			if in.FromProvider {
				fromProvider = append(fromProvider, in.Name)
			}
		}
		if wantFrom := map[string]string{"linear": "webhookSecret", "sentry": "clientSecret"}[name]; strings.Join(fromProvider, ",") != wantFrom {
			t.Errorf("the %s hook's secrets from the provider are %v, want %q", name, fromProvider, wantFrom)
		}
		if !strings.HasPrefix(m.Icon, "data:image/svg+xml;base64,") {
			t.Errorf("the %s hook has no SVG icon: %.40q", name, m.Icon)
		}
	}

	wasm := buildHook(t, "github")
	m, sum, err := s.Inspect(context.Background(), wasm)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"action":"completed","repository":{"full_name":"o/r"},"workflow_run":{"name":"test","head_branch":"main","head_sha":"5c9201cf","conclusion":"failure","html_url":"https://github.com/o/r/actions/runs/1"}}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	res, err := s.Handle(context.Background(),
		Module{SHA256: sum, Load: func(context.Context) ([]byte, error) { return wasm, nil }}, m,
		HandleInput{
			RegistrationID: "0ls4JilchmO",
			Request: Request{Method: "POST", Body: body, Headers: map[string][]string{
				"x-github-event":      {"workflow_run"},
				"x-github-delivery":   {"d-1"},
				"x-hub-signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))},
			}},
			Inputs: map[string]any{"webhookSecret": "s3cret", "branches": []string{"main"}},
			Now:    time.Now(),
		})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Accept || len(res.Events) != 1 || res.Events[0].Name != "ci.failed" || res.Events[0].DedupKey != "d-1" ||
		!strings.HasPrefix(res.Events[0].Payload, "Workflow `test` failed on `main`") {
		t.Errorf("result = %+v", res)
	}
	if want := "CI failed on main: test"; res.Events[0].Subject != want {
		t.Errorf("the github hook gave the subject %q, want %q", res.Events[0].Subject, want)
	}
}

// Sentry signs the body with the integration's client secret, as bare hex.
func TestBuiltInSentryHookRunsOnTheServer(t *testing.T) {
	s := newService(t)
	s.maxPayloadSize = 65536
	wasm := buildHook(t, "sentry")
	m, sum, err := s.Inspect(context.Background(), wasm)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"action":"created","data":{"issue":{"id":"42","shortId":"WEB-1","title":"TypeError: x is undefined","culprit":"app.js","level":"error","count":"1","userCount":1,"web_url":"https://acme.sentry.io/issues/42/","project":{"slug":"web"}}}}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	handle := func(sig string) (Result, error) {
		return s.Handle(context.Background(),
			Module{SHA256: sum, Load: func(context.Context) ([]byte, error) { return wasm, nil }}, m,
			HandleInput{
				RegistrationID: "0ls4JilchmO",
				Request: Request{Method: "POST", Body: body, Headers: map[string][]string{
					"sentry-hook-resource":  {"issue"},
					"request-id":            {"r-1"},
					"sentry-hook-signature": {sig},
				}},
				Inputs: map[string]any{"clientSecret": "s3cret", "projects": []string{"web"}},
				Now:    time.Now(),
			})
	}
	res, err := handle(hex.EncodeToString(mac.Sum(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Accept || len(res.Events) != 1 || res.Events[0].Name != "issue.created" || res.Events[0].DedupKey != "issue:42:created" ||
		!strings.HasPrefix(res.Events[0].Payload, "Sentry issue WEB-1 created in web") {
		t.Errorf("result = %+v", res)
	}
	if want := "Sentry WEB-1: TypeError: x is undefined"; res.Events[0].Subject != want {
		t.Errorf("the sentry hook gave the subject %q, want %q", res.Events[0].Subject, want)
	}
	if res, err := handle("00"); err != nil || res.Accept {
		t.Errorf("a wrong signature = %+v, %v", res, err)
	}
}

// A Jira Automation rule cannot sign, so it sends the secret as a bearer
// token.
func TestBuiltInJiraHookRunsOnTheServer(t *testing.T) {
	s := newService(t)
	s.maxPayloadSize = 65536
	wasm := buildHook(t, "jira")
	m, sum, err := s.Inspect(context.Background(), wasm)
	if err != nil {
		t.Fatal(err)
	}
	handle := func(auth string) (Result, error) {
		return s.Handle(context.Background(),
			Module{SHA256: sum, Load: func(context.Context) ([]byte, error) { return wasm, nil }}, m,
			HandleInput{
				RegistrationID: "0ls4JilchmO",
				Request: Request{Method: "POST", Headers: map[string][]string{"authorization": {auth}},
					Body: []byte(`{"user":{"accountId":"u-1"},"issue":{"self":"https://acme.atlassian.net/rest/api/2/issue/1","key":"ABC-7","fields":{"summary":"Login fails","project":{"key":"ABC"},"assignee":{"accountId":"a-1"}}}}`)},
				Inputs: map[string]any{"webhookSecret": "s3cret", "assignees": []string{"a-1"}, "actors": []string{"u-1"}, "projects": []string{"ABC"}},
				Now:    time.Now(),
			})
	}
	res, err := handle("Bearer s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Accept || len(res.Events) != 1 || res.Events[0].Name != "jira.issue.sent" ||
		res.Events[0].Payload != "Jira issue ABC-7 sent: Login fails\nhttps://acme.atlassian.net/browse/ABC-7" {
		t.Errorf("result = %+v", res)
	}
	if want := "Jira issue ABC-7: Login fails"; res.Events[0].Subject != want {
		t.Errorf("the jira hook gave the subject %q, want %q", res.Events[0].Subject, want)
	}
	if res, err := handle("Bearer nope"); err != nil || res.Accept {
		t.Errorf("a wrong token = %+v, %v", res, err)
	}
}

// Linear signs the body with the webhook's signing secret, as bare hex.
func TestBuiltInLinearHookRunsOnTheServer(t *testing.T) {
	s := newService(t)
	s.maxPayloadSize = 65536
	wasm := buildHook(t, "linear")
	m, sum, err := s.Inspect(context.Background(), wasm)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"action":"create","type":"Issue","actor":{"id":"u-1","name":"Uma"},"url":"https://linear.app/acme/issue/ENG-7/login-fails","data":{"identifier":"ENG-7","title":"Login fails","url":"https://linear.app/acme/issue/ENG-7/login-fails","assigneeId":"a-1","team":{"key":"ENG","name":"Engineering"}},"webhookTimestamp":1}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	handle := func(sig string) (Result, error) {
		return s.Handle(context.Background(),
			Module{SHA256: sum, Load: func(context.Context) ([]byte, error) { return wasm, nil }}, m,
			HandleInput{
				RegistrationID: "0ls4JilchmO",
				Request: Request{Method: "POST", Body: body, Headers: map[string][]string{
					"linear-event":     {"Issue"},
					"linear-delivery":  {"d-1"},
					"linear-signature": {sig},
				}},
				Inputs: map[string]any{"webhookSecret": "s3cret", "assignees": []string{"a-1"}, "actors": []string{"u-1"}, "teams": []string{"ENG"}},
				Now:    time.Now(),
			})
	}
	res, err := handle(hex.EncodeToString(mac.Sum(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Accept || len(res.Events) != 1 || res.Events[0].Name != "linear.issue.created" || res.Events[0].DedupKey != "d-1" ||
		res.Events[0].Payload != "Linear issue ENG-7 created by Uma: Login fails\nhttps://linear.app/acme/issue/ENG-7/login-fails\nTeam: Engineering" {
		t.Errorf("result = %+v", res)
	}
	if want := "Linear issue ENG-7: Login fails"; res.Events[0].Subject != want {
		t.Errorf("the linear hook gave the subject %q, want %q", res.Events[0].Subject, want)
	}
	if res, err := handle("00"); err != nil || res.Accept {
		t.Errorf("a wrong signature = %+v, %v", res, err)
	}
}
