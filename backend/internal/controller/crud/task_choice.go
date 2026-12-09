// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// fileTaskChoice files the names of the agent, model, reasoning level and
// session mode t is to run on, and puts their IDs, and the names as filed,
// on t. A model, level or mode is one of the agent's own: with no agent
// named, there is no choice.
func (c *controller) fileTaskChoice(ctx context.Context, t *entity.Task) {
	var named entity.TaskAgent
	if c.taskAgents != nil {
		named = c.taskAgents.Register(ctx, entity.TaskAgent{Name: t.ChosenAgent, Model: t.ChosenModel})
	}
	if named.ID == 0 {
		t.ChosenAgent, t.ChosenModel, t.ChosenEffort, t.ChosenMode = "", "", "", ""
		t.ChosenAgentID, t.ChosenModelID, t.ChosenEffortID, t.ChosenModeID = 0, 0, 0, 0
		return
	}
	t.ChosenAgent, t.ChosenAgentID = named.Name, named.ID
	t.ChosenModel, t.ChosenModelID = named.Model, named.ModelID
	t.ChosenEffortID = c.taskAgents.RegisterEffort(ctx, t.ChosenEffort)
	if t.ChosenEffortID == 0 {
		t.ChosenEffort = ""
	}
	t.ChosenMode = strings.TrimSpace(t.ChosenMode)
	if t.ChosenModeID = c.taskAgents.RegisterMode(ctx, t.ChosenMode); t.ChosenModeID == 0 {
		t.ChosenMode = ""
	}
}

// putTaskChoice writes the IDs of t's choice on the row m.
func putTaskChoice(m *model.Task, t entity.Task) {
	m.AgentID, m.AgentModelID, m.AgentEffortID, m.AgentModeID = t.ChosenAgentID, t.ChosenModelID, t.ChosenEffortID, t.ChosenModeID
}

// takeTaskChoice puts the names of filed's choice on t, which was read from
// the row filed's were written to.
func takeTaskChoice(t *entity.Task, filed entity.Task) {
	t.ChosenAgent, t.ChosenModel, t.ChosenEffort, t.ChosenMode = filed.ChosenAgent, filed.ChosenModel, filed.ChosenEffort, filed.ChosenMode
}

// nameTaskChoices names the agent, model, reasoning level and mode each task was
// created to run on, with one lookup per table for all of them, which reaches
// the database only for a name never seen.
func (c *controller) nameTaskChoices(ctx context.Context, tasks []entity.Task) error {
	if c.taskAgents == nil {
		return nil
	}
	agents, models, efforts, modes := make(map[int64]struct{}), make(map[int64]struct{}), make(map[int64]struct{}), make(map[int64]struct{})
	for _, t := range tasks {
		if t.ChosenAgentID != 0 {
			agents[t.ChosenAgentID] = struct{}{}
			models[t.ChosenModelID] = struct{}{}
			efforts[t.ChosenEffortID] = struct{}{}
			modes[t.ChosenModeID] = struct{}{}
		}
	}
	if len(agents) == 0 {
		return nil
	}
	agentNames, modelNames, err := c.taskAgents.Names(ctx, keysOf(agents), keysOf(models))
	if err != nil {
		return err
	}
	effortNames, err := c.taskAgents.Efforts(ctx, keysOf(efforts))
	if err != nil {
		return err
	}
	modeNames, err := c.taskAgents.Modes(ctx, keysOf(modes))
	if err != nil {
		return err
	}
	for i := range tasks {
		tasks[i].ChosenAgent = agentNames[tasks[i].ChosenAgentID]
		tasks[i].ChosenModel = modelNames[tasks[i].ChosenModelID]
		tasks[i].ChosenEffort = effortNames[tasks[i].ChosenEffortID]
		tasks[i].ChosenMode = modeNames[tasks[i].ChosenModeID]
	}
	return nil
}

// keysOf is a set's members, in no order.
func keysOf(set map[int64]struct{}) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}
