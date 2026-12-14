// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
)

func TestClusterResponses(t *testing.T) {
	if got := string(FromClusterPingToHTTPResponse("agentrq-0", "1")); got != `{"instanceId":"agentrq-0","protocol":"1"}` {
		t.Errorf("ping = %s", got)
	}
	if got := string(FromClusterErrorToHTTPResponse("cluster_protocol_unsupported")); got != `{"error":"cluster_protocol_unsupported"}` {
		t.Errorf("error = %s", got)
	}
}

func TestClusterDeliverBody(t *testing.T) {
	if got := string(FromClusterDeliverRequestEntityToHTTPRequest(entity.ClusterDeliverRequest{Account: 9, WorkspaceID: 42, Event: []byte(`{"type":"x"}`)})); got != `{"workspaceId":"42","event":{"type":"x"}}` {
		t.Errorf("with a workspace = %s", got)
	}
	if got := string(FromClusterDeliverRequestEntityToHTTPRequest(entity.ClusterDeliverRequest{Account: 9, Event: []byte(`{"type":"x"}`)})); got != `{"event":{"type":"x"}}` {
		t.Errorf("without = %s", got)
	}
}

func TestClusterDeliverRequest(t *testing.T) {
	read := func(account, body string) *entity.ClusterDeliverRequest {
		t.Helper()
		var got *entity.ClusterDeliverRequest
		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			got = FromHTTPRequestToClusterDeliverRequestEntity(c)
			return nil
		})
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		if account != "" {
			req.Header.Set("X-AgentRQ-Account", account)
		}
		if _, err := app.Test(req); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read("9", "{\"workspaceId\":\"42\",\"event\":{ \"type\" :\n \"x\" }}")
	if got == nil || got.Account != 9 || got.WorkspaceID != 42 || string(got.Event) != `{"type":"x"}` {
		t.Errorf("a whole body = %+v", got)
	}
	if got := read("9", `{"event":{"type":"x"}}`); got == nil || got.WorkspaceID != 0 {
		t.Errorf("no workspace = %+v", got)
	}
	for name, c := range map[string][2]string{
		"no account":       {"", `{"event":{}}`},
		"signed account":   {"+9", `{"event":{}}`},
		"zero account":     {"0", `{"event":{}}`},
		"not json":         {"9", `{`},
		"bad workspace":    {"9", `{"workspaceId":"-1","event":{}}`},
		"no event":         {"9", `{}`},
		"event not object": {"9", `{"event":"x"}`},
	} {
		if got := read(c[0], c[1]); got != nil {
			t.Errorf("%s = %+v", name, got)
		}
	}
}
