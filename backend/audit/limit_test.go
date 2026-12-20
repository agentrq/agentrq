// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// freshLimits gives the test its own clock; capture, its own limiter.
func freshLimits(t *testing.T) *time.Time {
	t.Helper()
	oldNow := now
	clock := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = oldNow })
	return &clock
}

func lines(buf *bytes.Buffer) []map[string]any {
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for sc.Scan() {
		var l map[string]any
		_ = json.Unmarshal(sc.Bytes(), &l)
		out = append(out, l)
	}
	return out
}

// A client refused over and over writes its first refusals, one line saying
// the rest are not written, then nothing until the window ends; another
// client is not held to its count.
func TestRefusalsPerClientAreBounded(t *testing.T) {
	clock := freshLimits(t)
	buf := capture(t)
	for range maxRefusals + 10 {
		ClientFailure("203.0.113.7", AdminLogin, ActorAdmin, RequestSourceAPI, "invalid_token").Msg("refused")
	}
	got := lines(buf)
	if len(got) != maxRefusals+1 {
		t.Fatalf("%d lines, want %d", len(got), maxRefusals+1)
	}
	if last := got[maxRefusals]; last["action"] != "audit.suppressed" || last["refused_action"] != "admin.login" || last["ip"] != "203.0.113.7" {
		t.Errorf("the line past the limit = %v", last)
	}
	if got[0]["ip"] != "203.0.113.7" || got[0]["reason"] != "invalid_token" {
		t.Errorf("first line = %v", got[0])
	}

	buf.Reset()
	ClientFailure("198.51.100.1", AdminLogin, ActorAdmin, RequestSourceAPI, "invalid_token").Msg("refused")
	if len(lines(buf)) != 1 {
		t.Error("another client's refusal was not written")
	}

	buf.Reset()
	*clock = clock.Add(refusalWindow)
	ClientFailure("203.0.113.7", AdminLogin, ActorAdmin, RequestSourceAPI, "invalid_token").Msg("refused")
	if len(lines(buf)) != 1 {
		t.Error("a new window wrote nothing")
	}
}

// Refusals from more addresses than the limiter keeps write nothing more,
// so a flood from many addresses can't fill the trail or the memory; once
// their windows pass, there is room again.
func TestTooManyClientsAreNotKept(t *testing.T) {
	clock := freshLimits(t)
	buf := capture(t)
	for i := range maxRefusalPeers + 5 {
		ClientFailure(fmt.Sprintf("10.0.%d.%d", i/256, i%256), HookRequest, ActorService, RequestSourceWebhook, "invalid_token").Msg("")
	}
	if n := len(lines(buf)); n != maxRefusalPeers {
		t.Errorf("%d lines, want %d", n, maxRefusalPeers)
	}
	if len(refusals.peers) != maxRefusalPeers {
		t.Errorf("kept %d clients", len(refusals.peers))
	}
	buf.Reset()
	*clock = clock.Add(refusalWindow)
	ClientFailure("192.0.2.1", HookRequest, ActorService, RequestSourceWebhook, "invalid_token").Msg("")
	if len(lines(buf)) != 1 || len(refusals.peers) != 1 {
		t.Errorf("after the window: %d lines, %d kept", len(lines(buf)), len(refusals.peers))
	}
}

// Every refusal with a client goes through the limit.
func TestEveryRefusalWithAClientIsBounded(t *testing.T) {
	freshLimits(t)
	buf := capture(t)
	r := httpRequest("203.0.113.9:1", strings.Repeat("A", 4000))
	ctx := ContextWithClient(t.Context(), ClientFromRequest(r, ActorUser, RequestSourceAPI, "0u"))
	for range maxRefusals {
		RequestFailure(r, OAuthToken, ActorAgent, RequestSourceMCP, "invalid_token").Msg("")
	}
	FailureFromContext(ctx, TaskCreate, "limit_reached").Msg("")
	RequestFailure(r, OAuthToken, ActorAgent, RequestSourceMCP, "invalid_token").Msg("")
	got := lines(buf)
	if len(got) != maxRefusals+1 || got[maxRefusals]["action"] != "audit.suppressed" {
		t.Fatalf("%d lines; last %v", len(got), got[len(got)-1])
	}
	if ua, _ := got[0]["user_agent"].(string); len(ua) != maxUserAgent {
		t.Errorf("user_agent is %d bytes, want %d", len(ua), maxUserAgent)
	}
	// With no client, the server's own refusal is always written.
	buf.Reset()
	for range maxRefusals + 2 {
		FailureFromContext(t.Context(), TaskDelete, "not_found").Msg("")
	}
	if n := len(lines(buf)); n != maxRefusals+2 {
		t.Errorf("%d system refusals written, want all %d", n, maxRefusals+2)
	}
}

func TestTrimUserAgent(t *testing.T) {
	if got := TrimUserAgent("curl/8"); got != "curl/8" {
		t.Errorf("a short user agent became %q", got)
	}
	if got := TrimUserAgent(strings.Repeat("x", 300)); len(got) != maxUserAgent {
		t.Errorf("a long one is %d bytes", len(got))
	}
}

func httpRequest(addr, ua string) *http.Request {
	return &http.Request{RemoteAddr: addr, Header: http.Header{"User-Agent": {ua}}}
}
