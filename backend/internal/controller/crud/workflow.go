// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	"github.com/agentrq/agentrq/backend/audit"
)

// WorkflowController defines workflow operations (experimental).
type WorkflowController interface {
	CreateWorkflow(ctx context.Context, req entity.CreateWorkflowRequest) (*entity.CreateWorkflowResponse, error)
	GetWorkflow(ctx context.Context, req entity.GetWorkflowRequest) (*entity.GetWorkflowResponse, error)
	ListWorkflows(ctx context.Context, req entity.ListWorkflowsRequest) (*entity.ListWorkflowsResponse, error)
	UpdateWorkflow(ctx context.Context, req entity.UpdateWorkflowRequest) (*entity.UpdateWorkflowResponse, error)
	DeleteWorkflow(ctx context.Context, req entity.DeleteWorkflowRequest) error
}

// WorkflowStepController defines workflow step (graph edge) operations.
type WorkflowStepController interface {
	CreateWorkflowStep(ctx context.Context, req entity.CreateWorkflowStepRequest) (*entity.CreateWorkflowStepResponse, error)
	ListWorkflowSteps(ctx context.Context, req entity.ListWorkflowStepsRequest) (*entity.ListWorkflowStepsResponse, error)
	DeleteWorkflowStep(ctx context.Context, req entity.DeleteWorkflowStepRequest) error
	UpdateWorkflowStep(ctx context.Context, req entity.UpdateWorkflowStepRequest) (*entity.UpdateWorkflowStepResponse, error)
	ListTasksFromWorkflow(ctx context.Context, req entity.ListTasksFromWorkflowRequest) (*entity.ListTasksFromWorkflowResponse, error)
}

// ErrWorkflowCycle is returned when a step would close a loop in the workflow
// graph. A cycle is rejected at setup rather than guarded at runtime because a
// looping graph spawns tasks forever, and the editor can show the problem while
// the user is still looking at the canvas.
var ErrWorkflowCycle = fmt.Errorf("this step would create a cycle in the workflow")

// ErrInvalidWorkflowName is returned when a workflow name breaks the shared
// identifier convention. Exported so the handler can answer 422 with the rule
// itself rather than a generic failure.
var ErrInvalidWorkflowName = fmt.Errorf("invalid workflow name: must match ^[a-z][a-z0-9_]{0,128}$")

// ── Workflows ─────────────────────────────────────────────────────────────────

func (c *controller) CreateWorkflow(ctx context.Context, req entity.CreateWorkflowRequest) (*entity.CreateWorkflowResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	// Workflows share the event naming convention: both are referenced by name
	// from the text format, where a space or colon would be ambiguous to parse.
	if !isValidResourceName(req.Name) {
		return nil, ErrInvalidWorkflowName
	}

	// A start event is optional at create time so the editor can open an empty
	// canvas, but a supplied one must exist and belong to this user.
	if req.StartEventID != 0 {
		if _, err := c.repository.GetEvent(ctx, req.StartEventID, uid); err != nil {
			return nil, notFoundAs("start event", err)
		}
	}

	now := time.Now()
	m := model.Workflow{
		ID:           c.idgen.NextID(),
		CreatedAt:    now,
		UpdatedAt:    now,
		UserID:       uid,
		Name:         req.Name,
		Description:  req.Description,
		StartEventID: req.StartEventID,
	}

	created, err := c.repository.CreateWorkflow(ctx, m)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateName, req.Name)
		}
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowCreate, uid).Str("workflow_id", monoflake.ID(created.ID).String()).Msg("workflow created")
	return &entity.CreateWorkflowResponse{Workflow: modelMapper.FromWorkflowModelToWorkflowEntity(created)}, nil
}

func (c *controller) GetWorkflow(ctx context.Context, req entity.GetWorkflowRequest) (*entity.GetWorkflowResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	w, err := c.repository.GetWorkflow(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}
	return &entity.GetWorkflowResponse{Workflow: modelMapper.FromWorkflowModelToWorkflowEntity(w)}, nil
}

func (c *controller) ListWorkflows(ctx context.Context, req entity.ListWorkflowsRequest) (*entity.ListWorkflowsResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListWorkflowsByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	workflows := make([]entity.Workflow, len(models))
	for i, m := range models {
		workflows[i] = modelMapper.FromWorkflowModelToWorkflowEntity(m)
	}
	steps, err := c.repository.ListWorkflowStepLinksByUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	return &entity.ListWorkflowsResponse{Workflows: workflows, Shapes: workflowShapes(steps)}, nil
}

// workflowShapes counts, by workflow, its steps and the workspaces they make
// tasks in, each workspace once.
func workflowShapes(steps []model.WorkflowStep) map[int64]entity.WorkflowShape {
	shapes := map[int64]entity.WorkflowShape{}
	type pair struct{ workflow, workspace int64 }
	seen := map[pair]bool{}
	for _, s := range steps {
		shape := shapes[s.WorkflowID]
		shape.Steps++
		if p := (pair{s.WorkflowID, s.WorkspaceID}); !seen[p] {
			seen[p] = true
			shape.Workspaces++
		}
		shapes[s.WorkflowID] = shape
	}
	return shapes
}

func (c *controller) UpdateWorkflow(ctx context.Context, req entity.UpdateWorkflowRequest) (*entity.UpdateWorkflowResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	existing, err := c.repository.GetWorkflow(ctx, req.ID, uid)
	if err != nil {
		return nil, err
	}

	var changed []string
	if req.Name != nil {
		if !isValidResourceName(*req.Name) {
			return nil, ErrInvalidWorkflowName
		}
		existing.Name = *req.Name
		changed = append(changed, "Name")
	}
	if req.Description != nil {
		existing.Description = *req.Description
		changed = append(changed, "Description")
	}
	if req.StartEventID != nil {
		if *req.StartEventID != 0 {
			if _, err := c.repository.GetEvent(ctx, *req.StartEventID, uid); err != nil {
				return nil, notFoundAs("start event", err)
			}
		}
		existing.StartEventID = *req.StartEventID
		changed = append(changed, "StartEventID")
	}
	if req.Layout != nil {
		// Layout is opaque to the backend, but it is stored in a JSON column
		// and echoed back inside a JSON response — so it has to parse.
		if *req.Layout != "" && !json.Valid([]byte(*req.Layout)) {
			return nil, fmt.Errorf("layout must be valid JSON")
		}
		existing.Layout = datatypes.JSON(*req.Layout)
		changed = append(changed, "Layout")
	}

	updated, err := c.repository.UpdateWorkflow(ctx, existing, changed...)
	if err != nil {
		// A rename onto another workflow's name, refused as create refuses it.
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateName, existing.Name)
		}
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowUpdate, uid).Str("workflow_id", monoflake.ID(req.ID).String()).Msg("workflow changed")
	return &entity.UpdateWorkflowResponse{Workflow: modelMapper.FromWorkflowModelToWorkflowEntity(updated)}, nil
}

func (c *controller) DeleteWorkflow(ctx context.Context, req entity.DeleteWorkflowRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if err := c.repository.DeleteWorkflow(ctx, req.ID, uid); err != nil {
		return err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowDelete, uid).Str("workflow_id", monoflake.ID(req.ID).String()).Msg("workflow deleted")
	return nil
}

// ── WorkflowSteps ─────────────────────────────────────────────────────────────

func (c *controller) CreateWorkflowStep(ctx context.Context, req entity.CreateWorkflowStepRequest) (*entity.CreateWorkflowStepResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	if _, err := c.repository.GetWorkflow(ctx, req.WorkflowID, uid); err != nil {
		return nil, notFoundAs("workflow", err)
	}
	if _, err := c.repository.GetEvent(ctx, req.EventID, uid); err != nil {
		return nil, notFoundAs("event", err)
	}

	if err := c.checkActionWorkspace(ctx, req.WorkspaceID, uid); err != nil {
		return nil, err
	}
	if req.AllowAllCommands {
		if err := c.refuseAllowAll(ctx, req.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}

	if req.Title == "" {
		return nil, fmt.Errorf("title is required")
	}

	if req.EmitEventID != 0 {
		if _, err := c.repository.GetEvent(ctx, req.EmitEventID, uid); err != nil {
			return nil, notFoundAs("emit event", err)
		}
	}

	now := time.Now()
	m := model.WorkflowStep{
		ID:               c.idgen.NextID(),
		CreatedAt:        now,
		UpdatedAt:        now,
		WorkflowID:       req.WorkflowID,
		UserID:           uid,
		EventID:          req.EventID,
		WorkspaceID:      req.WorkspaceID,
		EmitEventID:      req.EmitEventID,
		Title:            req.Title,
		Body:             req.Body,
		Assignee:         req.Assignee,
		AllowAllCommands: req.AllowAllCommands,
	}

	created, err := c.repository.CreateWorkflowStep(ctx, m, func(steps []model.WorkflowStep) error {
		// Against the steps as they are now: two saves at once would each
		// pass against ones read before.
		if wouldCreateCycle(steps, m.EventID, m.EmitEventID) {
			return ErrWorkflowCycle
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowStepCreate, uid).Str("workflow_step_id", monoflake.ID(created.ID).String()).
		Str("workflow_id", monoflake.ID(req.WorkflowID).String()).Bool("allow_all", created.AllowAllCommands).Msg("workflow step created")
	return &entity.CreateWorkflowStepResponse{WorkflowStep: modelMapper.FromWorkflowStepModelToWorkflowStepEntity(created)}, nil
}

func (c *controller) ListWorkflowSteps(ctx context.Context, req entity.ListWorkflowStepsRequest) (*entity.ListWorkflowStepsResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListWorkflowStepsByWorkflow(ctx, req.WorkflowID, uid)
	if err != nil {
		return nil, err
	}
	steps := make([]entity.WorkflowStep, len(models))
	for i, m := range models {
		steps[i] = modelMapper.FromWorkflowStepModelToWorkflowStepEntity(m)
	}
	return &entity.ListWorkflowStepsResponse{WorkflowSteps: steps}, nil
}

func (c *controller) DeleteWorkflowStep(ctx context.Context, req entity.DeleteWorkflowStepRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if err := c.repository.DeleteWorkflowStep(ctx, req.ID, uid); err != nil {
		return err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowStepDelete, uid).Str("workflow_step_id", monoflake.ID(req.ID).String()).Msg("workflow step deleted")
	return nil
}

// UpdateWorkflowStep writes over a step what the request names of it, and
// holds the result to what a new step is held to.
func (c *controller) UpdateWorkflowStep(ctx context.Context, req entity.UpdateWorkflowStepRequest) (*entity.UpdateWorkflowStepResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}

	steps, err := c.repository.ListWorkflowStepsByWorkflow(ctx, req.WorkflowID, uid)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(steps, func(s model.WorkflowStep) bool { return s.ID == req.ID })
	if at < 0 {
		return nil, entity.ErrNotFound
	}
	prev := steps[at]

	s := prev
	setUnless(req.WorkspaceID == nil, &s.WorkspaceID, valueOf(req.WorkspaceID))
	setUnless(req.EmitEventID == nil, &s.EmitEventID, valueOf(req.EmitEventID))
	setUnless(req.Title == nil, &s.Title, valueOf(req.Title))
	setUnless(req.Body == nil, &s.Body, valueOf(req.Body))
	setUnless(req.Assignee == nil, &s.Assignee, valueOf(req.Assignee))
	moved := s.WorkspaceID != prev.WorkspaceID
	// Allow-all was given for a workspace and an agent's task.
	setUnless(req.AllowAllCommands == nil && !moved && s.Assignee == prev.Assignee, &s.AllowAllCommands, valueOf(req.AllowAllCommands))

	if s.Title == "" {
		return nil, entity.ErrTitleRequired
	}
	if req.Assignee != nil && !agenttask.ValidAssignee(s.Assignee) {
		return nil, entity.ErrInvalidAssignee
	}
	if moved {
		if err := c.checkActionWorkspace(ctx, s.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}
	// One the person turned on there stays on through an edit of the rest.
	if s.AllowAllCommands && (!prev.AllowAllCommands || moved) {
		if err := c.refuseAllowAll(ctx, s.WorkspaceID, uid); err != nil {
			return nil, err
		}
	}
	fires := s.EmitEventID != prev.EmitEventID && s.EmitEventID != 0
	if fires {
		if _, err := c.repository.GetEvent(ctx, s.EmitEventID, uid); err != nil {
			return nil, notFoundAs("emit event", err)
		}
	}

	updated, err := c.repository.UpdateWorkflowStep(ctx, s, func(now model.WorkflowStep, others []model.WorkflowStep) ([]string, error) {
		// Against the others as they are now: two changes at once would
		// each pass against the ones read before.
		if fires && wouldCreateCycle(others, s.EventID, s.EmitEventID) {
			return nil, ErrWorkflowCycle
		}
		columns := changedStep(prev, s)
		// Moved from where it is now, not only from where it was read, it
		// takes no allow-all along.
		if slices.Contains(columns, "WorkspaceID") && now.WorkspaceID != s.WorkspaceID && !slices.Contains(columns, "AllowAllCommands") {
			columns = append(columns, "AllowAllCommands")
		}
		// Handed over from whoever has it now, not only from whoever had it
		// when read, it takes no allow-all along.
		if slices.Contains(columns, "Assignee") && now.Assignee != s.Assignee && !slices.Contains(columns, "AllowAllCommands") {
			columns = append(columns, "AllowAllCommands")
		}
		// Turned on, it is for the workspace and assignee it was turned on for.
		if s.AllowAllCommands && !prev.AllowAllCommands {
			for _, column := range []string{"WorkspaceID", "Assignee"} {
				if !slices.Contains(columns, column) {
					columns = append(columns, column)
				}
			}
		}
		return columns, nil
	})
	if err != nil {
		return nil, err
	}
	auditOwnedWrite(ctx, audit.AccountWorkflowStepUpdate, uid).Str("workflow_step_id", monoflake.ID(req.ID).String()).
		Str("workflow_id", monoflake.ID(req.WorkflowID).String()).Bool("allow_all", updated.AllowAllCommands).Msg("workflow step changed")
	return &entity.UpdateWorkflowStepResponse{WorkflowStep: modelMapper.FromWorkflowStepModelToWorkflowStepEntity(updated)}, nil
}

// valueOf is what p points at, or nothing.
func valueOf[T any](p *T) T {
	var v T
	if p != nil {
		v = *p
	}
	return v
}

// changedStep names what differs between a step as stored and as asked for:
// the only fields an update writes.
func changedStep(before, after model.WorkflowStep) []string {
	var changed []string
	for _, f := range []struct {
		column  string
		changed bool
	}{
		{"WorkspaceID", before.WorkspaceID != after.WorkspaceID},
		{"EmitEventID", before.EmitEventID != after.EmitEventID},
		{"Title", before.Title != after.Title},
		{"Body", before.Body != after.Body},
		{"Assignee", before.Assignee != after.Assignee},
		{"AllowAllCommands", before.AllowAllCommands != after.AllowAllCommands},
	} {
		if f.changed {
			changed = append(changed, f.column)
		}
	}
	return changed
}

func (c *controller) ListTasksFromWorkflow(ctx context.Context, req entity.ListTasksFromWorkflowRequest) (*entity.ListTasksFromWorkflowResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	models, err := c.repository.ListTasksByWorkflowID(ctx, req.WorkflowID, uid)
	if err != nil {
		return nil, err
	}
	tasks := make([]entity.Task, len(models))
	for i, m := range models {
		tasks[i] = modelMapper.FromTaskModelToTaskEntity(m)
	}
	return &entity.ListTasksFromWorkflowResponse{Tasks: tasks}, nil
}

// ── Cycle detection ───────────────────────────────────────────────────────────

// wouldCreateCycle reports whether adding an edge from fromEventID to
// emitEventID closes a loop in the workflow's event graph.
//
// Only the event-to-event shape matters: a step is an edge
// event → workspace → event, and the workspace is a pass-through, so a run
// loops exactly when the events do. A step with no emit event is a leaf and can
// never close a loop.
//
// Two steps may legitimately share a source event (fan-out) or a target event
// (fan-in); neither is a cycle. What is rejected is emitEventID being able to
// reach fromEventID through edges that already exist.
func wouldCreateCycle(steps []model.WorkflowStep, fromEventID int64, emitEventID int64) bool {
	if emitEventID == 0 {
		return false
	}
	if emitEventID == fromEventID {
		return true
	}

	// Adjacency over existing edges only; the candidate edge is represented by
	// starting the walk at its target and looking for its source.
	adjacency := make(map[int64][]int64, len(steps))
	for _, s := range steps {
		if s.EmitEventID != 0 {
			adjacency[s.EventID] = append(adjacency[s.EventID], s.EmitEventID)
		}
	}

	visited := make(map[int64]bool, len(adjacency))
	stack := []int64{emitEventID}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == fromEventID {
			return true
		}
		if visited[current] {
			continue
		}
		visited[current] = true
		stack = append(stack, adjacency[current]...)
	}
	return false
}
