// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Streams by base62 user id are stored by decimal account key, two ids of
// one account summed, and a key that is no user id is left out, never
// stored as account "0".
func TestFromConnectionsByUserToClusterStreamCountModel(t *testing.T) {
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	got := FromConnectionsByUserToClusterStreamCountModel("agentrq-0", map[string]int{"0Zdhll2UkRl": 2, "Zdhll2UkRl": 1, "00000000007": 4, "": 5}, at)
	if want := (model.ClusterStreamCount{InstanceID: "agentrq-0", ByAccount: `{"482467435371298817":3,"7":4}`, UpdatedAt: at}); got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if got := FromConnectionsByUserToClusterStreamCountModel("agentrq-0", nil, at); got.ByAccount != `{}` {
		t.Errorf("none = %s", got.ByAccount)
	}
}

// A row reads back by base62 user id; what is not a count of positive
// decimal accounts is unreadable, not a count of zero.
func TestFromClusterStreamCountModelToConnectionsByUser(t *testing.T) {
	got, ok := FromClusterStreamCountModelToConnectionsByUser(model.ClusterStreamCount{ByAccount: `{"482467435371298817":3,"7":1}`})
	if !ok || !reflect.DeepEqual(got, map[string]int{"0Zdhll2UkRl": 3, "00000000007": 1}) {
		t.Errorf("read = %v, %v", got, ok)
	}
	if got, ok := FromClusterStreamCountModelToConnectionsByUser(model.ClusterStreamCount{ByAccount: `{}`}); !ok || got == nil || len(got) != 0 {
		t.Errorf("empty = %v, %v", got, ok)
	}
	for _, stored := range []string{``, `not json`, `null`, `[]`, `{"alice":1}`, `{"0":1}`, `{"-7":1}`, `{"+7":1}`} {
		if got, ok := FromClusterStreamCountModelToConnectionsByUser(model.ClusterStreamCount{ByAccount: stored}); ok || got != nil {
			t.Errorf("%q = %v, %v; want unreadable", stored, got, ok)
		}
	}
}
