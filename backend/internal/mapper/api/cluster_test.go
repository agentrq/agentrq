// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http/httptest"
	"reflect"
	"strconv"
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

// Streams by base62 user id go out by decimal account key, and two ids of
// one account are summed.
func TestFromClusterConnectionsToHTTPResponse(t *testing.T) {
	got := string(FromClusterConnectionsToHTTPResponse("agentrq-0", map[string]int{"0Zdhll2UkRl": 2, "Zdhll2UkRl": 1, "00000000007": 4}))
	if got != `{"instance":"agentrq-0","byAccount":{"482467435371298817":3,"7":4}}` {
		t.Errorf("connections = %s", got)
	}
	if got := string(FromClusterConnectionsToHTTPResponse("agentrq-0", nil)); got != `{"instance":"agentrq-0","byAccount":{}}` {
		t.Errorf("none = %s", got)
	}
	// A key that is no user id is left out, never sent as account "0".
	if got := string(FromClusterConnectionsToHTTPResponse("agentrq-0", map[string]int{"": 1, "00000000007": 2})); got != `{"instance":"agentrq-0","byAccount":{"7":2}}` {
		t.Errorf("a bad key = %s", got)
	}
}

func TestFromClusterFanoutHTTPResponseToClusterConnectionsEntity(t *testing.T) {
	got := FromClusterFanoutHTTPResponseToClusterConnectionsEntity([]byte(`{"byAccount":{"482467435371298817":3,"7":1},"instances":["a","b"],"missing":["c"]}`))
	if got == nil || !reflect.DeepEqual(*got, entity.ClusterConnections{
		ByUser:    map[string]int{"0Zdhll2UkRl": 3, "00000000007": 1},
		Instances: []string{"a", "b"},
		Missing:   []string{"c"},
		Partial:   true,
	}) {
		t.Errorf("fan-out = %+v", got)
	}
	// A missing list the proxy leaves out is empty, not null; none missing
	// is whole.
	got = FromClusterFanoutHTTPResponseToClusterConnectionsEntity([]byte(`{"byAccount":{},"instances":[]}`))
	if got == nil || got.Partial || got.Instances == nil || got.Missing == nil || len(got.ByUser) != 0 {
		t.Errorf("empty fan-out = %+v", got)
	}
	// What is not a fan-out answer is unreadable, not a whole count of zero.
	for _, body := range []string{`not json`, `{}`, `null`, `{"instances":["a"]}`, `{"byAccount":{}}`, `{"byAccount":{"alice":1},"instances":["a"]}`, `{"byAccount":{"0":1},"instances":["a"]}`, `{"byAccount":{"-7":1},"instances":["a"]}`, `{"byAccount":{"+7":1},"instances":["a"]}`} {
		if got := FromClusterFanoutHTTPResponseToClusterConnectionsEntity([]byte(body)); got != nil {
			t.Errorf("%s = %+v, want nil", body, got)
		}
	}
}

// Each kind of notice goes out with only its own fields, and reads back
// as it was.
func TestClusterNoticeRoundTrip(t *testing.T) {
	for want, body := range map[*entity.ClusterNotice]string{
		{ID: "x1", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeEvent, WorkspaceID: 42, Event: []byte(`{"type":"x"}`)}:                                                                                                        `{"id":"x1","origin":"agentrq-1","account":"9","kind":"event","workspaceId":"42","event":{"type":"x"}}`,
		{ID: "x2", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeEvent, Event: []byte(`{"type":"x"}`)}:                                                                                                                         `{"id":"x2","origin":"agentrq-1","account":"9","kind":"event","event":{"type":"x"}}`,
		{ID: "x3", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeCRUD, CRUD: entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: 42, UserID: 9, ResourceType: entity.ResourceTask, ResourceID: 77}}: `{"id":"x3","origin":"agentrq-1","account":"9","kind":"crud","workspaceId":"42","action":23,"resourceType":3,"resourceId":"77"}`,
		{ID: "x4", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeCRUD, CRUD: entity.CRUDEvent{Action: entity.ActionMessageCreate, UserID: 9, ResourceType: entity.ResourceMessage, ResourceID: 5}}:                             `{"id":"x4","origin":"agentrq-1","account":"9","kind":"crud","action":` + strconv.Itoa(int(entity.ActionMessageCreate)) + `,"resourceType":` + strconv.Itoa(int(entity.ResourceMessage)) + `,"resourceId":"5"}`,
		{ID: "x6", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeFence}:                                                                                                                                                        `{"id":"x6","origin":"agentrq-1","account":"9","kind":"fence"}`,
		{ID: "x5", Origin: "agentrq-1", Account: 9, Kind: entity.ClusterNoticeCRUD, Row: 12}:                                                                                                                                                `{"id":"x5","origin":"agentrq-1","account":"9","kind":"crud","row":"12"}`,
	} {
		if got := string(FromClusterNoticeEntityToJSON(*want)); got != body {
			t.Errorf("%s: sent %s, want %s", want.ID, got, body)
		}
		if got := FromJSONToClusterNoticeEntity([]byte(body)); got == nil || !reflect.DeepEqual(*got, *want) {
			t.Errorf("%s: read %+v", want.ID, got)
		}
	}
	// An event is read compact: it goes out as one SSE data line.
	if got := FromJSONToClusterNoticeEntity([]byte(`{"id":"n","origin":"a","account":"9","kind":"event","event":{ "type" : "x" }}`)); got == nil || string(got.Event) != `{"type":"x"}` {
		t.Errorf("an event with spaces = %+v", got)
	}
}

func TestClusterNoticeRefusesWhatItCannotRead(t *testing.T) {
	for name, body := range map[string]string{
		"not json":          `{`,
		"no id":             `{"origin":"a","account":"9","kind":"event","event":{}}`,
		"no origin":         `{"id":"n","account":"9","kind":"event","event":{}}`,
		"no account":        `{"id":"n","origin":"a","kind":"event","event":{}}`,
		"account zero":      `{"id":"n","origin":"a","account":"0","kind":"event","event":{}}`,
		"signed account":    `{"id":"n","origin":"a","account":"+9","kind":"event","event":{}}`,
		"unknown kind":      `{"id":"n","origin":"a","account":"9","kind":"slack","event":{}}`,
		"bad row":           `{"id":"n","origin":"a","account":"9","kind":"event","row":"x"}`,
		"bad workspace":     `{"id":"n","origin":"a","account":"9","kind":"event","workspaceId":"x","event":{}}`,
		"no event":          `{"id":"n","origin":"a","account":"9","kind":"event"}`,
		"an array event":    `{"id":"n","origin":"a","account":"9","kind":"event","event":[1]}`,
		"no action":         `{"id":"n","origin":"a","account":"9","kind":"crud","resourceType":3,"resourceId":"77"}`,
		"no resource type":  `{"id":"n","origin":"a","account":"9","kind":"crud","action":1,"resourceId":"77"}`,
		"no resource":       `{"id":"n","origin":"a","account":"9","kind":"crud","action":1,"resourceType":3}`,
		"negative resource": `{"id":"n","origin":"a","account":"9","kind":"crud","action":1,"resourceType":3,"resourceId":"-77"}`,
	} {
		if got := FromJSONToClusterNoticeEntity([]byte(body)); got != nil {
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
