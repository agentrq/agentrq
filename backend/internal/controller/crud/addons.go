// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// AddOns are the parts of the add-ons that are on which the controller runs.
// Their zero value runs none.
type AddOns struct {
	// Messages hears each message saved on a task; nil hears none.
	Messages func(ctx context.Context, m addon.Message)
	// Triggers are the add-ons' trigger targets, in the order they
	// registered, each of its own kind.
	Triggers []*addon.TriggerTarget
	// ReservedSeats are the addresses holding a seat with no account yet,
	// as Parts.ReservedSeats answers them, from every add-on; nil, none.
	ReservedSeats func(ctx context.Context, now time.Time) ([]string, error)
	// ConsentLabels are what the add-ons write beside workspaces on the OAuth
	// consent page, in the order they registered.
	ConsentLabels []addon.ConsentLabels
	// WorkspaceTexts are the missions and notes the add-ons give a
	// workspace's agent, as Parts.WorkspaceTexts answers them; nil, none.
	WorkspaceTexts func(ctx context.Context, workspaceID int64) ([]addon.WorkspaceText, error)
	// AccountData are the add-ons' sections of an account's data, in the
	// order they registered.
	AccountData []AccountDataSection
	// DataFiles are the add-ons' own kinds of files, each kind once.
	DataFiles []addon.DataFile
	// ExportNotes are the add-ons', of an account's export.
	ExportNotes []ExportNotes
}

// seatsTaken counts the seats a license's user limit holds apart from
// email's own, lowercase: the accounts, and the addresses add-ons reserve,
// each once, that have no account yet.
func (c *controller) seatsTaken(ctx context.Context, email string, now time.Time) (int64, error) {
	users, err := c.repository.CountUsers(ctx)
	if err != nil {
		return 0, err
	}
	if c.addOns.ReservedSeats == nil {
		return users, nil
	}
	reserved, err := c.addOns.ReservedSeats(ctx, now)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{email: true}
	var others []string
	for _, a := range reserved {
		a = foldEmail(a)
		if a != "" && !seen[a] {
			seen[a] = true
			others = append(others, a)
		}
	}
	if len(others) == 0 {
		return users, nil
	}
	known, err := c.repository.CountAccountsWithEmails(ctx, others)
	if err != nil {
		return 0, err
	}
	return users + int64(len(others)) - known, nil
}

// holdsSeat is whether an add-on reserves a seat for email, as for one with an
// open invitation.
func (c *controller) holdsSeat(ctx context.Context, email string, now time.Time) (bool, error) {
	if c.addOns.ReservedSeats == nil {
		return false, nil
	}
	reserved, err := c.addOns.ReservedSeats(ctx, now)
	return slices.ContainsFunc(reserved, func(a string) bool { return foldEmail(a) == foldEmail(email) }), err
}

// foldEmail is an address as two are compared here.
func foldEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// heardMessage tells the add-ons of a message saved on task t.
func (c *controller) heardMessage(ctx context.Context, t model.Task, m model.Message) {
	if c.addOns.Messages != nil {
		c.addOns.Messages(ctx, modelMapper.FromMessageModelToAddOnMessage(ctx, t, m))
	}
}

// TriggerTarget is the add-on's target of kind, nil when no add-on that is
// on has it.
func (a AddOns) TriggerTarget(kind string) *addon.TriggerTarget {
	for _, t := range a.Triggers {
		if t.Kind == kind {
			return t
		}
	}
	return nil
}

// checkTriggerTarget checks what a trigger makes its work in: a workspace of
// the user's, or an add-on's target, never both. A target trigger is the
// add-on's to check, and takes no event to emit, which only a task has.
func (c *controller) checkTriggerTarget(ctx context.Context, t model.EventTrigger) error {
	if t.TargetKind == "" {
		if t.WorkspaceID == 0 {
			return &entity.TriggerError{Message: "a trigger names the workspace it creates a task in, or a targetKind and targetId"}
		}
		return c.checkActionWorkspace(ctx, t.WorkspaceID, t.UserID)
	}
	target := c.addOns.TriggerTarget(t.TargetKind)
	switch {
	case t.WorkspaceID != 0:
		return &entity.TriggerError{Message: "a trigger names a workspace or a target, not both"}
	case target == nil:
		return &entity.TriggerError{Message: fmt.Sprintf("there is no trigger target %q", t.TargetKind)}
	case t.TargetID == 0:
		return &entity.TriggerError{Message: "a trigger into a target names its targetId"}
	case t.EmitEventID != 0:
		return &entity.TriggerError{Message: "a trigger into a target takes no emitEventId: only a task emits one"}
	}
	err := target.Check(ctx, addon.Trigger{ID: t.ID, UserID: t.UserID, EventID: t.EventID, TargetID: t.TargetID, Title: t.Title, Body: t.Body})
	if errors.Is(err, addon.ErrNotFound) {
		return entity.ErrNotFound
	}
	if err != nil {
		return &entity.TriggerError{Message: err.Error()}
	}
	return nil
}

// targetTrigger clears what only a task takes from a trigger into a target:
// its assignee, schedule and command rule.
func targetTrigger(t model.EventTrigger) model.EventTrigger {
	if t.TargetKind != "" {
		t.Assignee, t.CronSchedule, t.AllowAllCommands = "", "", false
	}
	return t
}

// listedTriggers are the triggers the server fires: those into a workspace,
// and those into a target an add-on that is on has.
func (c *controller) listedTriggers(ts []model.EventTrigger) []model.EventTrigger {
	out := ts[:0:0]
	for _, t := range ts {
		if t.TargetKind == "" || c.addOns.TriggerTarget(t.TargetKind) != nil {
			out = append(out, t)
		}
	}
	return out
}

// madeOfEvent is what the add-ons' triggers made of an event, by each
// target's key; nil when none lists any. An add-on that fails to say is
// logged and left out: the event's tasks still list.
func (c *controller) madeOfEvent(ctx context.Context, userID, eventID int64) map[string]any {
	var made map[string]any
	for _, t := range c.addOns.Triggers {
		if t.Made == nil {
			continue
		}
		v, err := t.Made(ctx, userID, eventID)
		if err != nil {
			zlog.Warn().Err(err).Str("target", t.Kind).Int64("event", eventID).Msg("[addons] list what an event's triggers made")
			continue
		}
		if made == nil {
			made = map[string]any{}
		}
		made[t.Key] = v
	}
	return made
}

// TaskStore saves an add-on's rows of a new task, in the transaction that
// writes it.
type TaskStore func(tx *gorm.DB, t model.Task) error
