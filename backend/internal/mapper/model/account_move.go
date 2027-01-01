// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

// FromMoveAccountRequestEntityToAccountMoveRequestModel is req as the run holder
// carries it out.
func FromMoveAccountRequestEntityToAccountMoveRequestModel(req entity.MoveAccountRequest, holder string) model.AccountMoveRequest {
	return model.AccountMoveRequest{
		UserID: req.UserID, ToUserID: req.ToUserID, OnePerson: req.OnePerson, Holder: holder, SupervisorName: req.SupervisorName,
		EventRenamed: func(body, taskID, name, payloadGuidelines string) string {
			if !eventinstruction.In(body, taskID) {
				return body
			}
			return eventinstruction.Without(body, taskID) + eventinstruction.Build(eventinstruction.Params{EventName: name, TaskID: taskID, PayloadGuidelines: payloadGuidelines})
		},
	}
}

func FromMovedAccountModelToMovedAccountEntity(m model.MovedAccount) entity.MovedAccount {
	return entity.MovedAccount{
		WorkspaceIDs: m.WorkspaceIDs, MachineIDs: m.MachineIDs,
		DeletedWorkspaceID: m.DeletedWorkspaceID, RenamedWorkspaceID: m.RenamedWorkspaceID, Renamed: len(m.Renamed),
	}
}
