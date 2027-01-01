// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	handlercoremcp "github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/repository/base"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// lowerName is a tool's or a trigger target's name: lower case letters.
var lowerName = regexp.MustCompile(`^[a-z]{1,32}$`)

// dataFileKind is a data file's kind.
var dataFileKind = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)

// checkAddOnParts refuses the parts of add-on name that would clash with the
// server's own, or with those of the add-ons built before it: a tool's name
// on each server, and a trigger target's kind.
func checkAddOnParts(name string, p addon.Parts, before []builtAddOn) error {
	if err := checkAddOnTools(name, "workspace", p.WorkspaceTools, before); err != nil {
		return err
	}
	if err := checkAddOnTools(name, "supervisor", p.SupervisorTools, before); err != nil {
		return err
	}
	if err := checkAddOnClosed(name, p.ClosedAccounts, before); err != nil {
		return err
	}
	if err := checkAddOnNews(name, p.News, before); err != nil {
		return err
	}
	for _, b := range before {
		if p.Accounts != nil && b.parts.Accounts != nil {
			return fmt.Errorf("add-on %s: %s keeps the accounts already", name, b.name)
		}
	}
	if d := p.AccountData; d != nil && (d.Version < 1 || d.Export == nil || d.Check == nil || d.Write == nil) {
		return fmt.Errorf("add-on %s: AccountData needs a Version from 1, Export, Check and Write", name)
	}
	if err := checkDataFiles(name, p.DataFiles, before); err != nil {
		return err
	}
	t := p.Triggers
	if t == nil {
		return nil
	}
	switch {
	case !lowerName.MatchString(t.Kind):
		return fmt.Errorf("add-on %s: trigger target %q is not a kind: lower case letters", name, t.Kind)
	case t.Check == nil || t.Fire == nil:
		return fmt.Errorf("add-on %s: trigger target %s needs Check and Fire", name, t.Kind)
	case (t.Made == nil) != (t.Key == ""):
		return fmt.Errorf("add-on %s: trigger target %s names Made and Key together, or neither", name, t.Kind)
	}
	for _, b := range before {
		if b.parts.Triggers != nil && b.parts.Triggers.Kind == t.Kind {
			return fmt.Errorf("add-on %s: %s already has the trigger target %s", name, b.name, t.Kind)
		}
	}
	return nil
}

// checkDataFiles refuses an add-on's kinds of files that lack something, or
// whose kind is the server's or taken.
func checkDataFiles(name string, files []addon.DataFile, before []builtAddOn) error {
	taken := map[string]bool{addon.AccountFileKind: true}
	for _, b := range before {
		for _, d := range b.parts.DataFiles {
			taken[d.Kind] = true
		}
	}
	for _, d := range files {
		switch {
		case !dataFileKind.MatchString(d.Kind):
			return fmt.Errorf("add-on %s: data file %q is not a kind: lower case letters and digits", name, d.Kind)
		case taken[d.Kind]:
			return fmt.Errorf("add-on %s: there is a data file %s already", name, d.Kind)
		case d.Version < 1 || d.PerDay < 1 || d.Name == "" || d.Where == "":
			return fmt.Errorf("add-on %s: data file %s needs a Version and PerDay from 1, Name and Where", name, d.Kind)
		case d.MayExport == nil || d.Export == nil || d.MayImport == nil || d.Check == nil || d.Write == nil:
			return fmt.Errorf("add-on %s: data file %s needs MayExport, Export, MayImport, Check and Write", name, d.Kind)
		case (d.Store == nil) != (d.Drop == nil):
			return fmt.Errorf("add-on %s: data file %s needs both Store and Drop, or neither", name, d.Kind)
		}
		taken[d.Kind] = true
	}
	return nil
}

// checkAddOnTools refuses an add-on's tools on server that are not valid,
// or whose name a tool of either server's own has, or another add-on's:
// telemetry counts a call by the tool's name alone.
func checkAddOnTools(name, server string, tools []addon.Tool, before []builtAddOn) error {
	others := map[string]string{}
	for _, b := range before {
		for _, t := range slices.Concat(b.parts.WorkspaceTools, b.parts.SupervisorTools) {
			others[t.Name] = b.name
		}
	}
	seen := map[string]bool{}
	for _, t := range tools {
		switch {
		case !lowerName.MatchString(t.Name):
			return fmt.Errorf("add-on %s: %s tool %q is not a name: lower case letters", name, server, t.Name)
		case mcp.ToolNameTaken(t.Name):
			return fmt.Errorf("add-on %s: the workspace server has its own %s tool", name, t.Name)
		case handlercoremcp.ToolNameTaken(t.Name):
			return fmt.Errorf("add-on %s: the supervisor server has its own %s tool", name, t.Name)
		case others[t.Name] != "":
			return fmt.Errorf("add-on %s: %s already has a tool %s", name, others[t.Name], t.Name)
		case seen[t.Name]:
			return fmt.Errorf("add-on %s: it has the %s tool %s twice", name, server, t.Name)
		case len(t.Actions) == 0:
			return fmt.Errorf("add-on %s: %s tool %s has no actions", name, server, t.Name)
		}
		seen[t.Name] = true
		actions := map[string]bool{}
		for _, a := range t.Actions {
			if a.Name == "" || a.Payload() == nil || actions[a.Name] {
				return fmt.Errorf("add-on %s: %s tool %s's action %q is not made by NewToolAction, or is there twice", name, server, t.Name, a.Name)
			}
			actions[a.Name] = true
		}
	}
	return nil
}

// addOnToolLabels are the labels telemetry counts the add-ons' tools under,
// by the tool's name: <add-on>.<tool>.
func addOnToolLabels(built []builtAddOn) map[string]string {
	labels := map[string]string{}
	for _, b := range built {
		for _, t := range slices.Concat(b.parts.WorkspaceTools, b.parts.SupervisorTools) {
			labels[t.Name] = b.name + "." + t.Name
		}
	}
	return labels
}

// addOnHooks are the hooks of every add-on registered, on or off, in the
// order they registered: an add-on's tables are there while it is off, and
// its rows must follow the server's then too.
func addOnHooks(all []addon.AddOn) []addon.Hooks {
	hooks := make([]addon.Hooks, len(all))
	for i, a := range all {
		hooks[i] = a.Hooks
	}
	return hooks
}

// migrationHooks are the add-ons' hooks as a migration runs them: an add-on
// whose tables name accounts but that has no AccountIDReset is named in the
// log, as its rows stay under the former id until a version that has it reads
// Host.AccountIDResets.
func migrationHooks(all []addon.AddOn) []addon.Hooks {
	hooks := addOnHooks(all)
	for i, a := range all {
		if a.Hooks.AccountIDReset != nil {
			continue
		}
		hooks[i].AccountIDReset = func(tx *gorm.DB, oldID, newID int64) error {
			names, err := base.NamesAccounts(tx, a.Models)
			if names {
				zlog.Warn().Str("addon", a.Name).Int64("from", oldID).Int64("to", newID).
					Msg("migrate: the add-on has no AccountIDReset hook: its rows of the account stay under the former id until it is updated")
			}
			return err
		}
	}
	return hooks
}

// addOnAccounts is the store of the add-on that keeps the accounts; nil when
// none does.
func addOnAccounts(built []builtAddOn) addon.Accounts {
	for _, b := range built {
		if b.parts.Accounts != nil {
			return b.parts.Accounts
		}
	}
	return nil
}

// addOnTriggers are the add-ons' trigger targets.
func addOnTriggers(built []builtAddOn) []*addon.TriggerTarget {
	var targets []*addon.TriggerTarget
	for _, b := range built {
		if b.parts.Triggers != nil {
			targets = append(targets, b.parts.Triggers)
		}
	}
	return targets
}

// addOnCrud are the add-ons' parts the controller runs: every add-on hears
// each message, in turn.
func addOnCrud(built []builtAddOn) crud.AddOns {
	var hear []func(context.Context, addon.Message)
	var reserve []func(context.Context, time.Time) ([]string, error)
	for _, b := range built {
		if b.parts.Messages != nil {
			hear = append(hear, b.parts.Messages)
		}
		if b.parts.ReservedSeats != nil {
			reserve = append(reserve, b.parts.ReservedSeats)
		}
	}
	out := crud.AddOns{Triggers: addOnTriggers(built), WorkspaceTexts: addOnWorkspaceTexts(built)}
	for _, b := range built {
		if l := b.parts.ConsentLabels; l != nil && l.Labels != nil {
			out.ConsentLabels = append(out.ConsentLabels, *l)
		}
		out.DataFiles = append(out.DataFiles, b.parts.DataFiles...)
		if b.parts.ExportNotes != nil {
			out.ExportNotes = append(out.ExportNotes, crud.ExportNotes{Name: b.name, Say: b.parts.ExportNotes})
		}
		if d := b.parts.AccountData; d != nil {
			s := crud.AccountDataSection{Name: b.name, AccountData: *d}
			if t := b.parts.Triggers; t != nil {
				s.TriggerKind = t.Kind
			}
			out.AccountData = append(out.AccountData, s)
		}
	}
	if len(reserve) > 0 {
		out.ReservedSeats = func(ctx context.Context, now time.Time) ([]string, error) {
			var all []string
			for _, f := range reserve {
				addrs, err := f(ctx, now)
				if err != nil {
					return nil, err
				}
				all = append(all, addrs...)
			}
			return all, nil
		}
	}
	if len(hear) > 0 {
		out.Messages = func(ctx context.Context, m addon.Message) {
			for _, f := range hear {
				f(ctx, m)
			}
		}
	}
	return out
}

// addOnGitSync are the add-ons' parts in Git Sync, in the order they
// registered: each one's that gives one.
func addOnGitSync(built []builtAddOn) []crud.GitSyncAddOn {
	var out []crud.GitSyncAddOn
	for _, b := range built {
		if b.parts.GitSync != nil {
			out = append(out, crud.GitSyncAddOn{Name: b.name, GitSync: b.parts.GitSync})
		}
	}
	return out
}

// addOnWorkspaceSkills are the skills a workspace's agent reaches besides
// the account's: the first add-on's, in the order they registered, that
// gives some; nil when none does.
func addOnWorkspaceSkills(built []builtAddOn) *addon.WorkspaceSkills {
	for _, b := range built {
		if b.parts.WorkspaceSkills != nil {
			return b.parts.WorkspaceSkills
		}
	}
	return nil
}

// addOnPanoAccess finds who a Pano doc an account does not own may be read
// as: the first add-on, in the order they registered, that gives access;
// nil when none gives any.
func addOnPanoAccess(built []builtAddOn) crud.PanoAccess {
	var give []func(context.Context, int64, int64) (int64, error)
	for _, b := range built {
		if b.parts.PanoAccess != nil {
			give = append(give, b.parts.PanoAccess)
		}
	}
	if len(give) == 0 {
		return nil
	}
	return func(ctx context.Context, userID, docID int64) (int64, error) {
		for _, f := range give {
			owner, err := f(ctx, userID, docID)
			if !errors.Is(err, addon.ErrNotFound) {
				return owner, err
			}
		}
		return 0, addon.ErrNotFound
	}
}

// addOnWorkspaceMemory is how a workspace's agent reads other workspaces'
// memory beside its own: the first add-on's, in the order they registered,
// that gives one, and its name; nil when none does.
func addOnWorkspaceMemory(built []builtAddOn) (*addon.WorkspaceMemory, string) {
	for _, b := range built {
		if b.parts.WorkspaceMemory != nil {
			return b.parts.WorkspaceMemory, b.name
		}
	}
	return nil, ""
}

// memoryPeers are the workspaces whose memory Git Sync pushes with a
// workspace's, as m gives them; nil when m is.
func memoryPeers(m *addon.WorkspaceMemory) crud.MemoryPeers {
	if m == nil {
		return nil
	}
	return m.Peers
}

// addOnWorkspaceTexts are the missions and notes every add-on gives a
// workspace's agent, in the order they registered; nil when none gives any.
func addOnWorkspaceTexts(built []builtAddOn) func(context.Context, int64) ([]addon.WorkspaceText, error) {
	var give []func(context.Context, int64) ([]addon.WorkspaceText, error)
	for _, b := range built {
		if b.parts.WorkspaceTexts != nil {
			give = append(give, b.parts.WorkspaceTexts)
		}
	}
	if len(give) == 0 {
		return nil
	}
	return func(ctx context.Context, workspaceID int64) ([]addon.WorkspaceText, error) {
		var all []addon.WorkspaceText
		for _, f := range give {
			texts, err := f(ctx, workspaceID)
			if err != nil {
				return nil, err
			}
			all = append(all, texts...)
		}
		return all, nil
	}
}

// addOnWorkspaceParts are the add-ons' parts of a workspace's server.
func addOnWorkspaceParts(built []builtAddOn) ([]addon.Tool, []addon.WorkspaceGet) {
	var tools []addon.Tool
	var gets []addon.WorkspaceGet
	for _, b := range built {
		tools = append(tools, b.parts.WorkspaceTools...)
		if b.parts.WorkspaceGet.Summary != "" || b.parts.WorkspaceGet.Text != nil {
			gets = append(gets, b.parts.WorkspaceGet)
		}
	}
	return tools, gets
}

// addOnSupervisorParts are the add-ons' parts of the supervisor's server,
// the agents it names filed by register.
func addOnSupervisorParts(built []builtAddOn, register func(context.Context, entity.TaskAgent) entity.TaskAgent) handlercoremcp.AddOns {
	out := handlercoremcp.AddOns{RegisterTaskAgent: register}
	for _, b := range built {
		out.Tools = append(out.Tools, b.parts.SupervisorTools...)
		if b.parts.SupervisorInstructions != "" {
			out.Instructions = append(out.Instructions, b.parts.SupervisorInstructions)
		}
		if b.parts.Triggers != nil {
			out.TriggerKinds = append(out.TriggerKinds, b.parts.Triggers.Kind)
		}
	}
	return out
}
