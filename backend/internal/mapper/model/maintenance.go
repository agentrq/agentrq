// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromServerMaintenanceModelToEntity is maintenance mode as stored.
func FromServerMaintenanceModelToEntity(m model.ServerMaintenance) entity.Maintenance {
	return entity.Maintenance{Phase: m.Phase, Round: m.Round, Message: m.Message, EndsAt: m.EndsAt, StartedAt: m.StartedAt, OnAt: m.OnAt, Release: m.Release}
}

// FromMaintenanceEntityToServerMaintenanceModel is the row that begins it.
func FromMaintenanceEntityToServerMaintenanceModel(m entity.Maintenance) model.ServerMaintenance {
	return model.ServerMaintenance{Phase: m.Phase, Round: m.Round, Message: m.Message, EndsAt: m.EndsAt, StartedAt: m.StartedAt, OnAt: m.OnAt, Release: m.Release}
}

// FromServerMaintenanceInstanceModelsToEntities are the servers that have
// seen it begin.
func FromServerMaintenanceInstanceModelsToEntities(rows []model.ServerMaintenanceInstance) []entity.MaintenanceServer {
	out := make([]entity.MaintenanceServer, len(rows))
	for i, r := range rows {
		out[i] = entity.MaintenanceServer{Name: r.Name, Drained: r.DrainedAt != nil}
	}
	return out
}

// ToServerMaintenanceInstanceModel is a server that has seen round begin.
func ToServerMaintenanceInstanceModel(id, name string, round int64) model.ServerMaintenanceInstance {
	return model.ServerMaintenanceInstance{ID: id, Name: name, Round: round}
}
