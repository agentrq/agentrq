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
	if got := string(FromClusterReleaseToHTTPResponse(482467435371298817, 2, 1)); got != `{"account":"482467435371298817","acpLinks":2,"mcpServers":1}` {
		t.Errorf("release = %s", got)
	}
}

func TestClusterDeliverBody(t *testing.T) {
	if got := string(FromClusterDeliverRequestEntityToHTTPRequest(entity.ClusterDeliverRequest{Account: 9, WorkspaceID: 42, Event: []byte(`{"type":"x"}`)})); got != `{"account":"9","workspaceId":"42","event":{"type":"x"}}` {
		t.Errorf("with a workspace = %s", got)
	}
	if got := string(FromClusterDeliverRequestEntityToHTTPRequest(entity.ClusterDeliverRequest{Account: 9, Event: []byte(`{"type":"x"}`)})); got != `{"account":"9","event":{"type":"x"}}` {
		t.Errorf("without = %s", got)
	}
}

func TestClusterDeliverRequest(t *testing.T) {
	read := func(body string) *entity.ClusterDeliverRequest {
		t.Helper()
		var got *entity.ClusterDeliverRequest
		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			got = FromHTTPRequestToClusterDeliverRequestEntity(c)
			return nil
		})
		if _, err := app.Test(httptest.NewRequest("POST", "/", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read("{\"account\":\"9\",\"workspaceId\":\"42\",\"event\":{ \"type\" :\n \"x\" }}")
	if got == nil || got.Account != 9 || got.WorkspaceID != 42 || string(got.Event) != `{"type":"x"}` {
		t.Errorf("a whole body = %+v", got)
	}
	if got := read(`{"account":"9","event":{"type":"x"}}`); got == nil || got.WorkspaceID != 0 {
		t.Errorf("no workspace = %+v", got)
	}
	for name, body := range map[string]string{
		"no account":       `{"event":{}}`,
		"signed account":   `{"account":"+9","event":{}}`,
		"zero account":     `{"account":"0","event":{}}`,
		"not json":         `{`,
		"bad workspace":    `{"account":"9","workspaceId":"-1","event":{}}`,
		"no event":         `{"account":"9"}`,
		"event not object": `{"account":"9","event":"x"}`,
	} {
		if got := read(body); got != nil {
			t.Errorf("%s = %+v", name, got)
		}
	}
}
