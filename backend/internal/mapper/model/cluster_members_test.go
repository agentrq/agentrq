// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestFromClusterMemberEntityToClusterInstanceRowModel(t *testing.T) {
	got := FromClusterMemberEntityToClusterInstanceRowModel(entity.ClusterMember{ID: "x1", UpstreamAddr: "u:1", InternalAddr: "i:1"}, true)
	if got != (model.ClusterInstanceRow{InstanceID: "x1", UpstreamAddr: "u:1", InternalAddr: "i:1", Draining: true}) {
		t.Errorf("%+v", got)
	}
}

func TestFromClusterBeatModelToClusterBeatEntity(t *testing.T) {
	started := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	got := FromClusterBeatModelToClusterBeatEntity(model.ClusterBeat{Changed: true, StartedAt: started, SeenAt: started.Add(time.Second)})
	if got != (entity.ClusterBeat{Changed: true, StartedAt: started, SeenAt: started.Add(time.Second)}) {
		t.Errorf("%+v", got)
	}
}

// No list is nil, and a list of no members has nil Members.
func TestFromClusterMemberListsModelToClusterMembersEntity(t *testing.T) {
	now := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	got := FromClusterMemberListsModelToClusterMembersEntity(model.ClusterMemberLists{Now: now,
		Current: &model.ClusterMemberListRow{Epoch: 2, EffectiveAt: now, Members: []model.ClusterStoredMember{}}})
	want := entity.ClusterMembers{Now: now, Current: &entity.ClusterMemberList{Epoch: 2, EffectiveAt: now}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	got = FromClusterMemberListsModelToClusterMembersEntity(model.ClusterMemberLists{Now: now,
		Next: &model.ClusterMemberListRow{Epoch: 3, Members: []model.ClusterStoredMember{{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}}}})
	if got.Current != nil || got.Next == nil || !reflect.DeepEqual(got.Next.Members, []entity.ClusterMember{{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}}) {
		t.Errorf("%+v", got)
	}
}

// Members map one for one, in order; none is nil, as a list read compares.
func TestFromClusterStoredMembersModelToClusterMembersEntity(t *testing.T) {
	got := FromClusterStoredMembersModelToClusterMembersEntity([]model.ClusterStoredMember{{ID: "b", UpstreamAddr: "b:1", InternalAddr: "b:2"}, {ID: "a"}})
	if !reflect.DeepEqual(got, []entity.ClusterMember{{ID: "b", UpstreamAddr: "b:1", InternalAddr: "b:2"}, {ID: "a"}}) {
		t.Errorf("%+v", got)
	}
	if got := FromClusterStoredMembersModelToClusterMembersEntity([]model.ClusterStoredMember{}); got != nil {
		t.Errorf("no members = %#v", got)
	}
}

// Instances map one for one, in order; none is nil.
func TestFromClusterInstancesSeenModelToClusterInstancesEntity(t *testing.T) {
	now := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	got := FromClusterInstancesSeenModelToClusterInstancesEntity(model.ClusterInstancesSeen{Now: now, Instances: []model.ClusterInstanceSeen{
		{InstanceID: "x1", UpstreamAddr: "x1:8080", StartedAt: now.Add(-time.Hour), LastSeen: now, Draining: true}, {InstanceID: "x2"}}})
	want := entity.ClusterInstances{Now: now, Instances: []entity.ClusterInstance{
		{ID: "x1", UpstreamAddr: "x1:8080", StartedAt: now.Add(-time.Hour), LastSeen: now, Draining: true}, {ID: "x2"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if got := FromClusterInstancesSeenModelToClusterInstancesEntity(model.ClusterInstancesSeen{Now: now}); got.Instances != nil || !got.Now.Equal(now) {
		t.Errorf("none = %#v", got)
	}
}
