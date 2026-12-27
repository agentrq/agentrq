// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
)

// WorkflowTextController exposes the workflow graph as an editable document.
//
// The text format and the canvas are two views of one graph, so both go through
// the same validation here rather than each enforcing its own rules — that is
// what keeps them from drifting into disagreeing about what is legal.
type WorkflowTextController interface {
	GetWorkflowText(ctx context.Context, req entity.GetWorkflowTextRequest) (*entity.GetWorkflowTextResponse, error)
	ReplaceWorkflowFromText(ctx context.Context, req entity.ReplaceWorkflowFromTextRequest) (*entity.ReplaceWorkflowFromTextResponse, error)
}

// defaultStepBody is used for steps created through text mode, which has no
// syntax for a task template. It forwards the publisher's payload so a
// text-authored workflow still produces a task the agent can act on.
const defaultStepBody = "{{EVENT_PAYLOAD}}"

func (c *controller) GetWorkflowText(ctx context.Context, req entity.GetWorkflowTextRequest) (*entity.GetWorkflowTextResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()

	workflow, err := c.repository.GetWorkflow(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	steps, err := c.repository.ListWorkflowStepsByWorkflow(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}

	eventNames, err := c.eventNamesByID(ctx, uid)
	if err != nil {
		return nil, err
	}
	workspaceNames, err := c.workspaceNamesByID(ctx, uid)
	if err != nil {
		return nil, err
	}

	textSteps := make([]TextStep, 0, len(steps))
	for _, s := range steps {
		// A step naming a deleted event or workspace can no longer be rendered
		// faithfully; skipping it keeps the document valid rather than emitting
		// a line that would fail to parse on the way back in.
		eventName, ok := eventNames[s.EventID]
		if !ok {
			continue
		}
		workspaceName, ok := workspaceNames[s.WorkspaceID]
		if !ok {
			continue
		}
		textSteps = append(textSteps, TextStep{
			EventName:     eventName,
			WorkspaceName: workspaceName,
			EmitEventName: eventNames[s.EmitEventID],
		})
	}

	text := RenderWorkflowText(workflow.Name, eventNames[workflow.StartEventID], textSteps)
	return &entity.GetWorkflowTextResponse{Text: text, Version: workflowVersion(workflow, steps)}, nil
}

// WorkflowChangedError refuses a text save over a workflow that is no longer
// the one the text was edited from, and carries what it now reads.
type WorkflowChangedError struct {
	Text    string
	Version string
}

func (e *WorkflowChangedError) Error() string {
	return "the workflow was changed after this text was opened"
}

const errWorkflowStale err = "workflow text: stale version"

// workflowVersion names what a text save writes over: the workflow's name and
// start event, and every step with all it holds, the parts the text does not
// show included.
func workflowVersion(w model.Workflow, steps []model.WorkflowStep) string {
	type step struct {
		ID, EventID, WorkspaceID, EmitEventID int64
		Title, Body, Assignee                 string
		AllowAllCommands                      bool
	}
	held := make([]step, len(steps))
	for i, s := range steps {
		held[i] = step{s.ID, s.EventID, s.WorkspaceID, s.EmitEventID, s.Title, s.Body, s.Assignee, s.AllowAllCommands}
	}
	slices.SortFunc(held, func(a, b step) int { return cmp.Compare(a.ID, b.ID) })
	// Of numbers, texts and switches alone, which always encode.
	b, _ := json.Marshal([]any{w.Name, w.StartEventID, held})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (c *controller) ReplaceWorkflowFromText(ctx context.Context, req entity.ReplaceWorkflowFromTextRequest) (*entity.ReplaceWorkflowFromTextResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	workflow, err := c.repository.GetWorkflow(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}

	parsed, err := ParseWorkflowText(req.Text)
	if err != nil {
		return nil, err
	}

	eventIDs, err := c.eventIDsByName(ctx, uid)
	if err != nil {
		return nil, err
	}
	workspaces, err := c.workspacesByName(ctx, uid)
	if err != nil {
		return nil, err
	}

	// Resolve every name before writing anything, so an unknown name on the
	// last line cannot leave the graph half-replaced.
	startEventID, ok := eventIDs[parsed.StartEvent]
	if !ok {
		return nil, textErr(0, "unknown event %q; create it first", parsed.StartEvent)
	}
	if err := validateTextNames(parsed.Roots, eventIDs, workspaces); err != nil {
		return nil, err
	}

	textSteps := FlattenWorkflowText(parsed)

	// Re-check cycles here even though the parser produces a tree: the same
	// event may appear in several branches, and those re-joins can close a loop
	// that no single branch reveals.
	var accumulated []model.WorkflowStep
	for _, ts := range textSteps {
		eventID := eventIDs[ts.EventName]
		emitEventID := eventIDs[ts.EmitEventName]
		if wouldCreateCycle(accumulated, eventID, emitEventID) {
			return nil, textErr(0, "%s: %s -> %s closes a loop", ErrWorkflowCycle, ts.EventName, ts.EmitEventName)
		}
		accumulated = append(accumulated, model.WorkflowStep{EventID: eventID, EmitEventID: emitEventID})
	}

	now := time.Now()
	steps := make([]model.WorkflowStep, 0, len(textSteps))
	for _, ts := range textSteps {
		steps = append(steps, model.WorkflowStep{
			ID:          c.idgen.NextID(),
			CreatedAt:   now,
			UpdatedAt:   now,
			WorkflowID:  req.ID,
			UserID:      uid,
			EventID:     eventIDs[ts.EventName],
			WorkspaceID: workspaces[ts.WorkspaceName].ID,
			EmitEventID: eventIDs[ts.EmitEventName],
			// Text mode cannot express a per-step template, so the title names
			// the triggering event and the body forwards its payload.
			Title:    fmt.Sprintf("%s: %s", parsed.Name, ts.EventName),
			Body:     defaultStepBody,
			Assignee: "agent",
		})
	}

	// The document also carries the workflow's own name and start event, so a
	// rename in text mode takes effect too.
	workflow.Name = parsed.Name
	workflow.StartEventID = startEventID
	var check func(model.Workflow, []model.WorkflowStep) error
	if req.Version != "" {
		check = func(now model.Workflow, was []model.WorkflowStep) error {
			if workflowVersion(now, was) != req.Version {
				return errWorkflowStale
			}
			return nil
		}
	}
	updated, err := c.repository.ReplaceWorkflow(ctx, workflow, steps, check)
	if errors.Is(err, errWorkflowStale) {
		// Read after the transaction: the text takes the names of events and
		// workspaces, which only another connection could read within it.
		now, err := c.GetWorkflowText(ctx, entity.GetWorkflowTextRequest{ID: req.ID, UserID: req.UserID})
		if err != nil {
			return nil, err
		}
		return nil, &WorkflowChangedError{Text: now.Text, Version: now.Version}
	}
	if err != nil {
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowReplace, uid).Str("workflow_id", monoflake.ID(req.ID).String()).
		Int("steps", len(steps)).Msg("workflow replaced from text")

	return &entity.ReplaceWorkflowFromTextResponse{
		Workflow:  modelMapper.FromWorkflowModelToWorkflowEntity(updated),
		StepCount: len(steps),
	}, nil
}

// validateTextNames walks the tree reporting the first unknown name, or fork,
// with the line that introduced it, so the editor can mark the exact row.
func validateTextNames(agents []*TextNode, eventIDs map[string]int64, workspaces map[string]model.Workspace) error {
	for _, agent := range agents {
		ws, ok := workspaces[agent.Name]
		if !ok {
			return textErr(agent.Line, "unknown workspace %q", agent.Name)
		}
		if ws.ForkOfID != 0 {
			return textErr(agent.Line, "%s", forkTargetMessage(agent.Name))
		}
		for _, emitted := range agent.Children {
			if _, ok := eventIDs[emitted.Name]; !ok {
				return textErr(emitted.Line, "unknown event %q; create it first", emitted.Name)
			}
			if err := validateTextNames(emitted.Children, eventIDs, workspaces); err != nil {
				return err
			}
		}
	}
	return nil
}

// ── Name/ID lookup tables ─────────────────────────────────────────────────────

func (c *controller) eventNamesByID(ctx context.Context, userID int64) (map[int64]string, error) {
	events, err := c.repository.ListEventsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(events))
	for _, e := range events {
		names[e.ID] = e.Name
	}
	return names, nil
}

func (c *controller) eventIDsByName(ctx context.Context, userID int64) (map[string]int64, error) {
	events, err := c.repository.ListEventsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]int64, len(events))
	for _, e := range events {
		ids[e.Name] = e.ID
	}
	return ids, nil
}

func (c *controller) workspaceNamesByID(ctx context.Context, userID int64) (map[int64]string, error) {
	workspaces, err := c.repository.ListWorkspaces(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(workspaces))
	for _, w := range workspaces {
		names[w.ID] = w.Name
	}
	return names, nil
}

func (c *controller) workspacesByName(ctx context.Context, userID int64) (map[string]model.Workspace, error) {
	workspaces, err := c.repository.ListWorkspaces(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]model.Workspace, len(workspaces))
	for _, w := range workspaces {
		byName[w.Name] = w
	}
	return byName, nil
}
