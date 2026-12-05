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
	"gorm.io/datatypes"
)

func TestFromWorkspaceModelToWorkspaceEntity(t *testing.T) {
	t.Run("every column reaches the entity, its settings decoded", func(t *testing.T) {
		archived := at.Add(time.Hour)
		got := FromWorkspaceModelToWorkspaceEntity(model.Workspace{
			ID: 2, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, Name: "agentrq",
			Description: "the mission", ArchivedAt: &archived, Icon: "rocket",
			NotificationSettings:  datatypes.JSON(`{"TaskCreated":true,"Channels":["email"]}`),
			AutoAllowedTools:      datatypes.JSON(`["Bash","Edit"]`),
			AllowAllCommands:      true,
			ClearContextDefault:   true,
			SelfLearningLoopNote:  "save lessons",
			InputSendDelaySeconds: 5,
			WorkingDirectory:      "/src/agentrq",
			ForkOfID:              1,
		})
		want := entity.Workspace{
			ID: 2, CreatedAt: at, UpdatedAt: at.Add(time.Minute), UserID: 3, Name: "agentrq",
			Description: "the mission", ArchivedAt: &archived, Icon: "rocket",
			NotificationSettings:  &entity.NotificationSettings{TaskCreated: true, Channels: []string{"email"}},
			AutoAllowedTools:      []string{"Bash", "Edit"},
			AllowAllCommands:      true,
			ClearContextDefault:   true,
			SelfLearningLoopNote:  "save lessons",
			InputSendDelaySeconds: 5,
			WorkingDirectory:      "/src/agentrq",
			ForkOfID:              1,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the workspace came out as\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("a workspace with no settings stored has no auto-allowed tools and no notification settings", func(t *testing.T) {
		got := FromWorkspaceModelToWorkspaceEntity(model.Workspace{ID: 2})
		if got.AutoAllowedTools == nil || len(got.AutoAllowedTools) != 0 {
			t.Errorf("auto-allowed tools are %#v, want an empty list", got.AutoAllowedTools)
		}
		if got.NotificationSettings != nil {
			t.Errorf("notification settings are %+v, want none", got.NotificationSettings)
		}
	})

	t.Run("notification settings that are not JSON are left out", func(t *testing.T) {
		got := FromWorkspaceModelToWorkspaceEntity(model.Workspace{NotificationSettings: datatypes.JSON(`{`)})
		if got.NotificationSettings != nil {
			t.Errorf("notification settings are %+v, want none", got.NotificationSettings)
		}
	})
}
