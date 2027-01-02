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
// carries it out. apart says what not to merge, and nextID makes ids.
func FromMoveAccountRequestEntityToAccountMoveRequestModel(req entity.MoveAccountRequest, holder string, apart model.MergesApart, nextID func() int64) model.AccountMoveRequest {
	return model.AccountMoveRequest{
		UserID: req.UserID, ToUserID: req.ToUserID, OnePerson: req.OnePerson, Holder: holder, SupervisorName: req.SupervisorName,
		Merges: fromWorkspaceMergeEntitiesToModels(req.Merges), Apart: apart, NextID: nextID,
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
		Merged: FromWorkspaceMergeModelsToWorkspaceMergeEntities(m.Merged), Forks: m.Forks,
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

// FromMergesApartOfEntitiesToMergesApartModel is apart as the repository asks it.
func FromMergesApartOfEntitiesToMergesApartModel[Tx any](apart func(Tx, []entity.WorkspaceMerge) ([]int64, error)) func(Tx, []model.WorkspaceMerge) ([]int64, error) {
	return func(tx Tx, merges []model.WorkspaceMerge) ([]int64, error) {
		return apart(tx, FromWorkspaceMergeModelsToWorkspaceMergeEntities(merges))
	}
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

func FromMovedSkillModelsToMovedSkillEntities(moved []model.MovedSkill) []entity.MovedSkill {
	out := make([]entity.MovedSkill, len(moved))
	for i, m := range moved {
		out[i] = entity.MovedSkill{SkillID: m.SkillID, UserID: m.UserID, Name: m.Name, FormerName: m.FormerName}
	}
	return out
}

func FromSkillFileModelToMovedSkillFileEntity(f model.SkillFile) entity.MovedSkillFile {
	return entity.MovedSkillFile{ID: f.ID, SkillID: f.SkillID, Version: f.Version, Path: f.Path, StorageID: f.StorageID, SHA256: f.SHA256, SizeBytes: f.SizeBytes}
}

func FromMovedSkillFileEntityToSkillFileModel(f entity.MovedSkillFile) model.SkillFile {
	return model.SkillFile{ID: f.ID, SkillID: f.SkillID, Version: f.Version, Path: f.Path, StorageID: f.StorageID, SHA256: f.SHA256, SizeBytes: f.SizeBytes}
}
