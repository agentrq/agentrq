// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusterconnections

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
)

// fakeProxy answers Get with what it holds, and records the path asked.
type fakeProxy struct {
	clusterclient.Service
	res  *clusterclient.Response
	err  error
	path string
}

func (f *fakeProxy) Get(_ context.Context, path string) (*clusterclient.Response, error) {
	f.path = path
	return f.res, f.err
}

func local() map[string]int { return map[string]int{"00000000007": 2} }

func TestCount(t *testing.T) {
	ownOnly := entity.ClusterConnections{ByUser: local(), Instances: []string{"agentrq-0"}, Missing: []string{}, Partial: true}
	for name, tc := range map[string]struct {
		proxy  fakeProxy
		want   entity.ClusterConnections
		result string
	}{
		"every instance answered": {
			proxy: fakeProxy{res: &clusterclient.Response{Status: 200, Body: []byte(`{"byAccount":{"7":3,"8":1},"instances":["agentrq-0","agentrq-1"],"missing":[]}`)}},
			want: entity.ClusterConnections{
				ByUser:    map[string]int{"00000000007": 3, "00000000008": 1},
				Instances: []string{"agentrq-0", "agentrq-1"},
				Missing:   []string{},
			},
			result: ResultOK,
		},
		"an instance is missing": {
			proxy: fakeProxy{res: &clusterclient.Response{Status: 200, Body: []byte(`{"byAccount":{"7":3},"instances":["agentrq-0"],"missing":["agentrq-1"]}`)}},
			want: entity.ClusterConnections{
				ByUser:    map[string]int{"00000000007": 3},
				Instances: []string{"agentrq-0"},
				Missing:   []string{"agentrq-1"},
				Partial:   true,
			},
			result: ResultPartial,
		},
		"the proxy cannot be reached": {
			proxy:  fakeProxy{err: errors.New("dial tcp: refused")},
			want:   ownOnly,
			result: ResultTransport,
		},
		"the proxy refuses": {
			proxy:  fakeProxy{res: &clusterclient.Response{Status: 503}, err: &clusterclient.StatusError{Status: 503}},
			want:   ownOnly,
			result: ResultRefused,
		},
		"the answer cannot be read": {
			proxy:  fakeProxy{res: &clusterclient.Response{Status: 200, Body: []byte(`<html>`)}},
			want:   ownOnly,
			result: ResultInvalid,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var results []string
			c := New(Params{InstanceID: "agentrq-0", Proxy: &tc.proxy, Local: local, Observe: func(r string, took time.Duration) {
				if took < 0 {
					t.Errorf("took %v", took)
				}
				results = append(results, r)
			}})
			if got := c.Count(context.Background()); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Count = %+v, want %+v", got, tc.want)
			}
			if tc.proxy.path != FanoutPath || !reflect.DeepEqual(results, []string{tc.result}) {
				t.Errorf("asked %q, observed %v", tc.proxy.path, results)
			}
		})
	}
}

// Without Observe, a count is still made.
func TestCountWithoutObserve(t *testing.T) {
	c := New(Params{InstanceID: "agentrq-0", Proxy: &fakeProxy{err: errors.New("down")}, Local: local})
	if got := c.Count(context.Background()); !got.Partial || got.ByUser["00000000007"] != 2 {
		t.Errorf("Count = %+v", got)
	}
}
