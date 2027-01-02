// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromWorkspaceModelToWorkspaceEntity(m model.Workspace) entity.Workspace {
	res := entity.Workspace{
		ID:                    m.ID,
		CreatedAt:             m.CreatedAt,
		UpdatedAt:             m.UpdatedAt,
		UserID:                m.UserID,
		Name:                  m.Name,
		Description:           m.Description,
		Icon:                  m.Icon,
		ArchivedAt:            m.ArchivedAt,
		AutoAllowedTools:      make([]string, 0),
		AllowAllCommands:      m.AllowAllCommands,
		ClearContextDefault:   m.ClearContextDefault,
		SelfLearningLoopNote:  m.SelfLearningLoopNote,
		InputSendDelaySeconds: m.InputSendDelaySeconds,
		WorkingDirectory:      m.WorkingDirectory,
		MadeFromDirectory:     m.MadeFromDirectory,
		ForkOfID:              m.ForkOfID,
	}
	if len(m.AutoAllowedTools) > 0 {
		_ = json.Unmarshal(m.AutoAllowedTools, &res.AutoAllowedTools)
	}
	if len(m.NotificationSettings) > 0 {
		var ns entity.NotificationSettings
		if err := json.Unmarshal(m.NotificationSettings, &ns); err == nil {
			res.NotificationSettings = &ns
		}
	}
	return res
}
