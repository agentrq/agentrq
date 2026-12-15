// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestClusterCRUDBody(t *testing.T) {
	ev := entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: 42, UserID: 9, ResourceType: entity.ResourceTask, ResourceID: 77, Actor: entity.ActorHuman}
	if got := string(FromClusterCRUDRequestEntityToHTTPRequest(entity.ClusterCRUDRequest{Origin: "agentrq-1", Event: ev})); got != `{"account":"9","origin":"agentrq-1","action":23,"workspaceId":"42","resourceType":3,"resourceId":"77"}` {
		t.Errorf("with a workspace = %s", got)
	}
	ev.WorkspaceID = 0
	if got := string(FromClusterCRUDRequestEntityToHTTPRequest(entity.ClusterCRUDRequest{Origin: "agentrq-1", Event: ev})); got != `{"account":"9","origin":"agentrq-1","action":23,"resourceType":3,"resourceId":"77"}` {
		t.Errorf("without = %s", got)
	}
}

func TestClusterCRUDRequest(t *testing.T) {
	read := func(body string) *entity.ClusterCRUDRequest {
		t.Helper()
		var got *entity.ClusterCRUDRequest
		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			got = FromHTTPRequestToClusterCRUDRequestEntity(c)
			return nil
		})
		if _, err := app.Test(httptest.NewRequest("POST", "/", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read(`{"account":"9","origin":"agentrq-1","action":23,"workspaceId":"42","resourceType":3,"resourceId":"77"}`)
	want := entity.ClusterCRUDRequest{Origin: "agentrq-1", Event: entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: 42, UserID: 9, ResourceType: entity.ResourceTask, ResourceID: 77}}
	if got == nil || *got != want {
		t.Errorf("a whole body = %+v", got)
	}
	if got := read(`{"account":"9","origin":"a","action":1,"resourceType":3,"resourceId":"77"}`); got == nil || got.Event.WorkspaceID != 0 {
		t.Errorf("no workspace = %+v", got)
	}
	for name, body := range map[string]string{
		"not json":          `{`,
		"no account":        `{"origin":"a","action":1,"resourceType":3,"resourceId":"77"}`,
		"no origin":         `{"account":"9","action":1,"resourceType":3,"resourceId":"77"}`,
		"no action":         `{"account":"9","origin":"a","resourceType":3,"resourceId":"77"}`,
		"no resource type":  `{"account":"9","origin":"a","action":1,"resourceId":"77"}`,
		"no resource":       `{"account":"9","origin":"a","action":1,"resourceType":3}`,
		"bad workspace":     `{"account":"9","origin":"a","action":1,"workspaceId":"x","resourceType":3,"resourceId":"77"}`,
		"negative resource": `{"account":"9","origin":"a","action":1,"resourceType":3,"resourceId":"-77"}`,
	} {
		if got := read(body); got != nil {
			t.Errorf("%s = %+v", name, got)
		}
	}
}

func TestClusterSlackAccount(t *testing.T) {
	read := func(body string) *entity.ClusterSlackAccountRequest {
		t.Helper()
		var got *entity.ClusterSlackAccountRequest
		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			got = FromHTTPRequestToClusterSlackAccountRequestEntity(c)
			return nil
		})
		if _, err := app.Test(httptest.NewRequest("POST", "/", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read(`{"path":"/slack/commands","contentType":"application/x-www-form-urlencoded","timestamp":"1700000000","signature":"v0=ab","body":"Y29tbWFuZD0lMkZ0"}`)
	want := &entity.ClusterSlackAccountRequest{Path: "/slack/commands", ContentType: "application/x-www-form-urlencoded", Timestamp: "1700000000", Signature: "v0=ab", Body: []byte("command=%2Ft")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a whole body = %+v", got)
	}
	if got := read(`{`); got != nil {
		t.Errorf("not JSON = %+v", got)
	}
	if got := read(`{"body":"not base64!"}`); got != nil {
		t.Errorf("not base64 = %+v", got)
	}
	if got := string(FromClusterSlackAccountToHTTPResponse(482467435371298817)); got != `{"account":"482467435371298817"}` {
		t.Errorf("an account = %s", got)
	}
	if got := string(FromClusterSlackAccountToHTTPResponse(0)); got != `{"account":""}` {
		t.Errorf("no account = %s", got)
	}
}

func TestFromClusterMembersToHTTPResponse(t *testing.T) {
	at := time.Date(2026, 12, 14, 22, 0, 0, 5, time.FixedZone("x", -3600))
	got := string(FromClusterMembersToHTTPResponse(entity.ClusterMembers{
		Now:     at,
		Current: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: at, Members: []entity.ClusterMember{{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}}},
	}))
	want := `{"now":"2026-12-14T23:00:00.000000005Z","current":{"epoch":2,"effectiveAt":"2026-12-14T23:00:00.000000005Z","members":[{"id":"a","upstreamAddr":"a:1","internalAddr":"a:2"}]},"next":null}`
	if got != want {
		t.Errorf("got %s", got)
	}
}
