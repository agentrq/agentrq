// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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
	// Lists the proxy leaves out are empty, not null; none missing is whole.
	got = FromClusterFanoutHTTPResponseToClusterConnectionsEntity([]byte(`{"byAccount":{}}`))
	if got == nil || got.Partial || got.Instances == nil || got.Missing == nil || len(got.ByUser) != 0 {
		t.Errorf("empty fan-out = %+v", got)
	}
	for _, body := range []string{`not json`, `{"byAccount":{"alice":1}}`, `{"byAccount":{"0":1}}`, `{"byAccount":{"-7":1}}`} {
		if got := FromClusterFanoutHTTPResponseToClusterConnectionsEntity([]byte(body)); got != nil {
			t.Errorf("%s = %+v, want nil", body, got)
		}
	}
}
