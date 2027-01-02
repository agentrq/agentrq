// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// A controller's line names the client its entry point put in ctx.
func TestALineFromContextNamesItsClient(t *testing.T) {
	r := &http.Request{RemoteAddr: "203.0.113.7:51234", Header: http.Header{"User-Agent": {"agentrqd/1.0"}}}
	ctx := ContextWithClient(context.Background(), ClientFromRequest(r, ActorAgent, RequestSourceCoreMCP, "0abc"))
	if c, ok := ClientFromContext(ctx); !ok || c.IP != "203.0.113.7" {
		t.Fatalf("ClientFromContext = %+v, %v", c, ok)
	}

	buf := capture(t)
	SuccessFromContext(ctx, WorkspaceCreate).Str("task_id", "0t").Msg("task created")
	want := map[string]any{"level": "info", "audit": float64(1), "action": "workspace.create", "outcome": "success", "actor": "agent",
		"request_source": "coremcp", "user_id": "0abc", "ip": "203.0.113.7", "user_agent": "agentrqd/1.0", "task_id": "0t"}
	got := decode(t, buf)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (line %s)", k, got[k], v, buf.String())
		}
	}

	buf = capture(t)
	FailureFromContext(ctx, WorkspaceCreate, "limit_reached").Msg("task refused")
	if got := decode(t, buf); got["level"] != "warn" || got["reason"] != "limit_reached" || got["actor"] != "agent" || got["ip"] != "203.0.113.7" {
		t.Errorf("failure line %s", buf.String())
	}
}

// With no client in ctx, the server acted on its own: no user, ip or agent.
func TestALineWithNoClientIsTheSystems(t *testing.T) {
	buf := capture(t)
	SuccessFromContext(context.Background(), WorkspaceDelete).Str("user_id", "0owner").Msg("task deleted")
	got := decode(t, buf)
	if got["actor"] != "system" || got["request_source"] != "internal" || got["user_id"] != "0owner" {
		t.Errorf("line %s", buf.String())
	}
	for _, k := range []string{"ip", "user_agent"} {
		if _, ok := got[k]; ok {
			t.Errorf("a system line has %s: %s", k, buf.String())
		}
	}
}

func TestALineFromContextAllocatesNothing(t *testing.T) {
	capture(t)
	log.Logger = zerolog.New(io.Discard)
	ctx := ContextWithClient(context.Background(), Client{Actor: ActorUser, RequestSource: RequestSourceAPI, UserID: "0abc", IP: "203.0.113.7", UserAgent: "x"})
	allocs := testing.AllocsPerRun(1000, func() {
		SuccessFromContext(ctx, WorkspaceCreate).Str("task_id", "0t").Msg("task created")
		FailureFromContext(context.Background(), WorkspaceDelete, "not_found").Msg("task refused")
	})
	if allocs != 0 {
		t.Errorf("a line from ctx allocates %v times, want 0", allocs)
	}
}

// An app's line names it beside the person who let it in.
func TestAnAppsLineNamesIt(t *testing.T) {
	for _, app := range []string{"", "9"} {
		var buf bytes.Buffer
		old := log.Logger
		log.Logger = zerolog.New(&buf)
		SuccessFromContext(ContextWithClient(context.Background(), Client{Actor: ActorUser, UserID: "5", AppID: app}), AuthAccessDecide).Msg("")
		log.Logger = old
		if named := strings.Contains(buf.String(), `"app_id":"9"`); named != (app != "") || !strings.Contains(buf.String(), `"user_id":"5"`) {
			t.Errorf("for the app %q the line is %s", app, buf.String())
		}
	}
}
