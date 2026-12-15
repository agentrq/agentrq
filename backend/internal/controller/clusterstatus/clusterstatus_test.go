// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusterstatus

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

type fixedLease entity.ClusterNodeLease

func (l fixedLease) Lease() entity.ClusterNodeLease { return entity.ClusterNodeLease(l) }

const errDown err = "down"

var (
	now     = time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	started = now.Add(-time.Hour)
	self    = entity.ClusterSelf{InstanceID: "x1", UpstreamAddr: "10.0.0.1:8080", InternalAddr: "10.0.0.1:9090", StartedAt: started}
	stores  = []entity.ClusterStore{{Name: "artifacts", Storage: "s3"}}
)

// The status is this instance with its lease, the live instances with this
// one marked, and the settings, trusted proxies split and trimmed.
func TestStatus(t *testing.T) {
	read := func(context.Context) (entity.ClusterInstances, error) {
		return entity.ClusterInstances{Now: now, Instances: []entity.ClusterInstance{
			{ID: "x1", UpstreamAddr: "10.0.0.1:8080", LastSeen: now}, {ID: "x2", UpstreamAddr: "10.0.0.2:8080", Draining: true}}}, nil
	}
	in := self
	in.Lease = &entity.ClusterNodeLease{Node: 99}
	c := New(Params{Self: in, Lease: fixedLease{Node: 7, Holder: "x1"}, Instances: read, SecretSet: true,
		TrustedProxies: " 10.0.0.9 ,, 10.1.0.0/16,", Stores: stores})
	got, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantSelf := self
	wantSelf.Lease = &entity.ClusterNodeLease{Node: 7, Holder: "x1"}
	want := &entity.ClusterStatus{Self: wantSelf, Now: now,
		Instances: []entity.ClusterInstanceStatus{
			{ClusterInstance: entity.ClusterInstance{ID: "x1", UpstreamAddr: "10.0.0.1:8080", LastSeen: now}, Self: true},
			{ClusterInstance: entity.ClusterInstance{ID: "x2", UpstreamAddr: "10.0.0.2:8080", Draining: true}}},
		Settings: entity.ClusterSettings{SecretSet: true, TrustedProxies: []string{"10.0.0.9", "10.1.0.0/16"}, Stores: stores}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// With no lease and no live list, the status is this instance and the
// settings alone.
func TestStatusWithoutLeaseOrList(t *testing.T) {
	got, err := New(Params{Self: self, SecretPreviousSet: true}).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := &entity.ClusterStatus{Self: self, Settings: entity.ClusterSettings{SecretPreviousSet: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

// A failed read of the live instances fails the status, naming it.
func TestStatusFailsWithTheRead(t *testing.T) {
	read := func(context.Context) (entity.ClusterInstances, error) { return entity.ClusterInstances{}, errDown }
	_, err := New(Params{Self: self, Instances: read}).Status(context.Background())
	if !errors.Is(err, ErrInstances) || !errors.Is(err, errDown) || err.Error() != "cluster: the live instances: down" {
		t.Errorf("%v", err)
	}
}
