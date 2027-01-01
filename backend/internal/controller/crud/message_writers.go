// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// MessageWriters names the agent, model and reasoning level behind each of
// msgs that records an agent, by message ID. A message no agent is recorded on
// is left out.
func (c *controller) MessageWriters(ctx context.Context, msgs []model.Message) (map[int64]entity.TaskAgent, error) {
	ids := make(map[int64]entity.TaskAgent, len(msgs))
	for _, m := range msgs {
		if m.AgentID != 0 {
			ids[m.ID] = entity.TaskAgent{ID: m.AgentID, ModelID: m.AgentModelID, EffortID: m.AgentEffortID}
		}
	}
	return c.nameAgents(ctx, ids)
}

// nameAgents turns the IDs of each agent into its names, with one lookup per
// table for all of them. An agent with no name is left out, and the namer is
// not asked when there is none.
func (c *controller) nameAgents(ctx context.Context, byKey map[int64]entity.TaskAgent) (map[int64]entity.TaskAgent, error) {
	if c.taskAgents == nil || len(byKey) == 0 {
		return nil, nil
	}
	agents, models, efforts := make(map[int64]struct{}), make(map[int64]struct{}), make(map[int64]struct{})
	for _, a := range byKey {
		agents[a.ID] = struct{}{}
		models[a.ModelID] = struct{}{}
		efforts[a.EffortID] = struct{}{}
	}
	agentNames, modelNames, err := c.taskAgents.Names(ctx, keysOf(agents), keysOf(models))
	if err != nil {
		return nil, err
	}
	effortNames, err := c.taskAgents.Efforts(ctx, keysOf(efforts))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]entity.TaskAgent, len(byKey))
	for key, a := range byKey {
		if name := agentNames[a.ID]; name != "" {
			out[key] = entity.TaskAgent{Name: name, Model: modelNames[a.ModelID], Effort: effortNames[a.EffortID]}
		}
	}
	return out, nil
}

// nameMessageWriters puts on each message the names MessageWriters found.
func nameMessageWriters(msgs []entity.Message, writers map[int64]entity.TaskAgent) {
	for i := range msgs {
		if w, ok := writers[msgs[i].ID]; ok {
			msgs[i].Agent, msgs[i].AgentModel, msgs[i].AgentEffort = w.Name, w.Model, w.Effort
		}
	}
}
