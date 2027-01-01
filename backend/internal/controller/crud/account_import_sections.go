// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

const (
	// ErrAccountSection is a section an add-on answered that is no JSON.
	ErrAccountSection err = "an add-on's section of an account's data is not JSON"
	// ErrAccountSectionPanic is an add-on that panicked over its section, or a
	// file of its own.
	ErrAccountSectionPanic err = "an add-on panicked over a data file"
)

// AccountDataSection is an add-on's section of an account's data.
type AccountDataSection struct {
	// Name is the add-on's, and the section's.
	Name string
	// TriggerKind is the kind of the add-on's trigger target, "" for none.
	TriggerKind string
	addon.AccountData
}

// ExportNotes are what the add-on Name says of an account's export.
type ExportNotes struct {
	Name string
	Say  func(ctx context.Context, accountID, personID int64) ([]addon.DataNote, error)
}

// sections writes the add-ons' sections of the account, one at a time. One
// that fails fails the export: a file short of it would look whole. One the
// server's admin keeps here is left out, and named.
func (x *accountExport) sections(ctx context.Context) error {
	off := addon.ExportWithout(ctx)
	for _, s := range x.c.addOns.AccountData {
		if slices.Contains(off, s.Name) {
			x.notes = append(x.notes, addon.DataNote{Text: fmt.Sprintf("The admin of this server has switched off exports of %s: this file has none of yours, and no trigger that starts work in one.", s.Name)})
			continue
		}
		var data json.RawMessage
		if err := guarded(func() (err error) {
			data, err = s.Export(ctx, x.uid)
			return err
		}); err != nil {
			return fmt.Errorf("export the %s section: %w", s.Name, err)
		}
		if data == nil {
			continue
		}
		if !json.Valid(data) {
			return fmt.Errorf("%w: %s", ErrAccountSection, s.Name)
		}
		if err := x.part(entity.AccountExport{Sections: map[string]entity.AccountExportSection{s.Name: {Version: s.Version, Data: data}}}); err != nil {
			return err
		}
	}
	return nil
}

// guarded runs an add-on's f, a panic in it as an error, so it ends neither
// the server nor the worker.
func guarded(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%w: %v", ErrAccountSectionPanic, p)
		}
	}()
	return f()
}

// checkSections asks each add-on what its section would bring in, and names
// the sections no add-on here reads. A file that then brings in nothing at
// all is refused, once the account has a cutoff. None is asked of a file that
// is taken again.
func (a *accountImport) checkSections(tx base.Tx) error {
	known := map[string]bool{}
	a.sectionCutoffs = map[string]time.Time{}
	if a.state.Last != nil {
		maps.Copy(a.sectionCutoffs, a.state.Last.Sections)
	}
	if a.again {
		if a.nothing() {
			a.refuseNothing()
		}
		return a.refusal()
	}
	before := maps.Clone(a.sectionCutoffs)
	if a.file.HasEvents {
		a.sectionCutoffs[eventsCutoff] = a.exportedAt
		maps.DeleteFunc(a.sectionCutoffs, func(name string, _ time.Time) bool { return strings.HasPrefix(name, olderImport) })
	} else {
		a.sectionCutoffs[olderImport+a.exportedAt.Format(time.RFC3339Nano)] = a.now
	}
	if a.file.HasSkills {
		a.sectionCutoffs[skillsCutoff] = a.exportedAt
	}
	for _, s := range a.c.addOns.AccountData {
		known[s.Name] = true
		in, there := a.file.Sections[s.Name]
		switch {
		case !there:
		case in.TooLarge:
			a.skip("section %q is left out: it is larger than %d MB, the most an import takes of one", s.Name, entity.AccountImportMaxSectionBytes>>20)
		case in.Version < 1 || in.Version > s.Version:
			a.skip("section %q is left out: it is version %d, and this server reads up to version %d", s.Name, in.Version, s.Version)
		}
	}
	for _, name := range sortedKeys(a.file.Sections) {
		if !known[name] {
			a.skip("section %.64q is left out: this server does not have what it is for", name)
		}
	}
	a.giveTargeted(before)
	if err := a.runSections(before, false, func(s AccountDataSection, in addon.AccountDataImport) (addon.AccountDataResult, error) {
		return s.Check(tx, in)
	}); err != nil {
		return err
	}
	for _, s := range a.c.addOns.AccountData {
		r := a.sections[s.Name]
		a.n.Unchanged += r.Unchanged
		a.n.Notes = append(a.n.Notes, r.Notes...)
		for _, why := range r.Skipped {
			a.skip("%s", why)
		}
	}
	a.settleTargeted()
	a.countSections()
	if !a.cutoff.IsZero() && a.nothing() {
		a.refuseNothing()
	}
	return a.refusal()
}

// writeSections has each add-on write its section, checked already.
func (a *accountImport) writeSections(tx base.Tx) error {
	if a.again {
		return nil
	}
	before := maps.Clone(a.sectionCutoffs)
	err := a.runSections(before, true, func(s AccountDataSection, in addon.AccountDataImport) (addon.AccountDataResult, error) {
		return s.Write(tx, in)
	})
	if err != nil {
		return err
	}
	for name := range a.sections {
		a.sectionCutoffs[name] = a.exportedAt
	}
	a.countSections()
	return nil
}

// countSections takes the sections' counts into what the import answers.
func (a *accountImport) countSections() {
	a.n.AddOns = nil
	for _, s := range a.c.addOns.AccountData {
		for _, c := range a.sections[s.Name].Counts {
			a.n.AddOns = append(a.n.AddOns, entity.AccountImportedCount{Label: c.Label, Count: c.N})
		}
	}
}

// section is the file's section of s, and whether this server reads it.
func (a *accountImport) section(s AccountDataSection) (in entity.AccountExportSection, read bool) {
	in, there := a.file.Sections[s.Name]
	return in, there && !in.TooLarge && in.Version >= 1 && in.Version <= s.Version
}

// runSections runs step for each section of the file an add-on here reads, in
// the order the add-ons registered, each given the ids of those before it.
// Writing, each is held to what it said of its triggers when it was checked.
func (a *accountImport) runSections(cutoffs map[string]time.Time, writing bool, step func(AccountDataSection, addon.AccountDataImport) (addon.AccountDataResult, error)) error {
	coming := make(map[int64]bool, len(a.rows.Tasks))
	for _, t := range a.rows.Tasks {
		coming[t.ID] = true
	}
	checked := a.sections
	a.sections = map[string]addon.AccountDataResult{}
	for _, s := range a.c.addOns.AccountData {
		in, read := a.section(s)
		if !read {
			continue
		}
		var out addon.AccountDataResult
		err := guarded(func() (err error) {
			out, err = step(s, addon.AccountDataImport{
				AccountID: a.uid, PersonID: a.person, Version: in.Version, Data: in.Data,
				ExportedAt: a.exportedAt, Cutoff: cutoffs[s.Name],
				Workspaces: maps.Clone(a.dest), Events: maps.Clone(a.ev.events), Triggers: a.triggersOf(s.Name),
				HasTask: func(id int64) bool { return coming[id] || a.state.Tasks[id].Mine },
				NewID: func(section string, id int64) (int64, bool) {
					became, ok := a.sections[section].IDs[id]
					return became, ok
				},
			})
			return err
		})
		if errors.Is(err, entity.ErrNotFound) {
			// What the add-on missed is no account, nor a page, that is gone.
			return fmt.Errorf("the %s section: %v", s.Name, err)
		}
		if err != nil {
			return fmt.Errorf("the %s section: %w", s.Name, err)
		}
		if err := a.holdTargeted(s.Name, checked[s.Name].Triggers, out.Triggers, writing); err != nil {
			return err
		}
		out.Triggers = maps.Clone(out.Triggers) // the add-on may use its own again
		a.sections[s.Name] = out
	}
	return nil
}
