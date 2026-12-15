// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromClusterMemberEntityToClusterInstanceRowModel is the row member's beat
// writes, draining or not.
func FromClusterMemberEntityToClusterInstanceRowModel(m entity.ClusterMember, draining bool) model.ClusterInstanceRow {
	return model.ClusterInstanceRow{InstanceID: m.ID, UpstreamAddr: m.UpstreamAddr, InternalAddr: m.InternalAddr, Draining: draining}
}

// FromClusterMemberListsModelToClusterMembersEntity is a read of the lists
// as the controller judges it.
func FromClusterMemberListsModelToClusterMembersEntity(v model.ClusterMemberLists) entity.ClusterMembers {
	return entity.ClusterMembers{
		Now:     v.Now,
		Current: FromClusterMemberListRowModelToClusterMemberListEntity(v.Current),
		Next:    FromClusterMemberListRowModelToClusterMemberListEntity(v.Next),
	}
}

// FromClusterMemberListRowModelToClusterMemberListEntity is nil for no
// list. A list of no members has nil Members, as it always had.
func FromClusterMemberListRowModelToClusterMemberListEntity(r *model.ClusterMemberListRow) *entity.ClusterMemberList {
	if r == nil {
		return nil
	}
	return &entity.ClusterMemberList{Epoch: r.Epoch, EffectiveAt: r.EffectiveAt, Members: FromClusterStoredMembersModelToClusterMembersEntity(r.Members)}
}

// FromClusterStoredMembersModelToClusterMembersEntity is a list's members as
// the controller compares them; nil for none.
func FromClusterStoredMembersModelToClusterMembersEntity(ms []model.ClusterStoredMember) []entity.ClusterMember {
	var out []entity.ClusterMember
	for _, m := range ms {
		out = append(out, entity.ClusterMember(m))
	}
	return out
}
