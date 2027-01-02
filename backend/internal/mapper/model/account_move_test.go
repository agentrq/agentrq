// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

func TestAMoveRenamesTheEventATaskPublishes(t *testing.T) {
	m := FromMoveAccountRequestEntityToAccountMoveRequestModel(entity.MoveAccountRequest{UserID: 1, ToUserID: 2, SupervisorName: "old", By: "x"}, "run", nil, nil)
	if m.UserID != 1 || m.ToUserID != 2 || m.Holder != "run" || m.SupervisorName != "old" {
		t.Errorf("the request is %+v", m)
	}
	says := func(name string) string {
		return "do it" + eventinstruction.Build(eventinstruction.Params{EventName: name, TaskID: "t1", PayloadGuidelines: "be brief"})
	}
	if got := m.EventRenamed(says("a"), "t1", "a_2", "be brief"); got != says("a_2") {
		t.Errorf("the task says %q", got)
	}
	if got := m.EventRenamed(says("a"), "t2", "a_2", ""); got != says("a") {
		t.Errorf("one that quotes another task's says %q", got)
	}
}

func TestFromMovedAccountModelToMovedAccountEntity(t *testing.T) {
	got := FromMovedAccountModelToMovedAccountEntity(model.MovedAccount{WorkspaceIDs: []int64{1}, MachineIDs: []int64{2}, DeletedWorkspaceID: 3, RenamedWorkspaceID: 4, Renamed: []model.RenamedRow{{}, {}},
		Merged: []model.WorkspaceMerge{{WorkspaceID: 5, OtherID: 6, Name: "site", ForkOfID: 7, AllowsAll: true}}})
	if want := (entity.MovedAccount{WorkspaceIDs: []int64{1}, MachineIDs: []int64{2}, DeletedWorkspaceID: 3, RenamedWorkspaceID: 4, Renamed: 2,
		Merged: []entity.WorkspaceMerge{{WorkspaceID: 5, OtherID: 6, Name: "site", ForkOfID: 7, AllowsAll: true}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
