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
		Merges: fromWorkspaceMergeEntitiesToModels(req.Merges),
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
		Merged: FromWorkspaceMergeModelsToWorkspaceMergeEntities(m.Merged),
	}
}

func fromWorkspaceMergeEntitiesToModels(merges []entity.WorkspaceMerge) []model.WorkspaceMerge {
	out := make([]model.WorkspaceMerge, len(merges))
	for i, m := range merges {
		out[i] = model.WorkspaceMerge(m)
	}
	return out
}

func FromWorkspaceMergeModelsToWorkspaceMergeEntities(merges []model.WorkspaceMerge) []entity.WorkspaceMerge {
	out := make([]entity.WorkspaceMerge, len(merges))
	for i, m := range merges {
		out[i] = entity.WorkspaceMerge(m)
	}
	return out
}

func FromMergedWorkspaceModelsToAccountExport(merged []model.MergedWorkspace) []entity.AccountExportMergedWorkspace {
	out := make([]entity.AccountExportMergedWorkspace, len(merged))
	for i, m := range merged {
		out[i] = entity.AccountExportMergedWorkspace{
			ID: m.OtherID, WorkspaceID: m.WorkspaceID, Name: m.Name, MergedAt: m.MergedAt,
			Description: m.Description, OtherDescription: m.OtherDescription, Taken: m.Taken,
		}
	}
	return out
}
