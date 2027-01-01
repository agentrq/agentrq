// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// agentTexts are the texts the import brings in that agents read without a
// task of the file being started, in the order they are shown: every one is
// named, however long. None is copied. Names beside others are quoted, so that
// none passes for another place.
func (a *accountImport) agentTexts() []entity.AccountImportText {
	names := map[int64]string{}
	var out []entity.AccountImportText
	add := func(kind entity.AccountImportTextKind, title, text string) {
		out = append(out, entity.AccountImportText{Kind: kind, Title: title, Text: text})
	}
	for _, w := range a.rows.Workspaces {
		names[w.ID] = w.Name
		title := fmt.Sprintf("%q", w.Name)
		if w.WorkingDirectory != DefaultWorkingDirectory(w.ID) {
			title += fmt.Sprintf(", working in %q", w.WorkingDirectory)
		}
		if w.ForkOfID != 0 {
			// Its row takes its parent's texts, whatever the file says.
			title += ", a fork"
			w.Description = ""
		}
		add(entity.AccountImportTextWorkspace, title, w.Description)
	}
	for _, w := range a.rows.Workspaces {
		note := strings.TrimSpace(w.SelfLearningLoopNote)
		if w.ForkOfID == 0 && note != "" && note != defaultWorkspaceSelfLearningLoopNote {
			add(entity.AccountImportTextNote, fmt.Sprintf("%q", w.Name), w.SelfLearningLoopNote)
		}
	}
	in := func(workspace int64, name string) string {
		if workspace == 0 {
			return fmt.Sprintf("%q", name)
		}
		if n, comes := names[workspace]; comes {
			return fmt.Sprintf("%q: %q", n, name)
		}
		return fmt.Sprintf("%q, here already: %q", a.accountWorkspaces[workspace].Name, name)
	}
	for _, m := range a.rows.Memories {
		add(entity.AccountImportTextMemory, in(m.WorkspaceID, m.Name), m.Content)
	}
	for _, s := range a.sk.coming {
		for _, f := range s.files {
			add(entity.AccountImportTextSkill, fmt.Sprintf("%q: %q", s.Name, f.Path), f.Content)
		}
	}
	for _, p := range a.rows.Presets {
		add(entity.AccountImportTextPreset, in(p.WorkspaceID, p.Name), p.Body)
	}
	for _, d := range a.rows.PanoDocs {
		add(entity.AccountImportTextPanoDoc, d.Title, d.FileMarkdown)
	}
	for _, e := range a.rows.Events {
		if e.PayloadGuidelines != "" {
			add(entity.AccountImportTextEvent, e.Name, e.PayloadGuidelines)
		}
	}
	for _, w := range a.rows.Workflows {
		if w.Description != "" {
			add(entity.AccountImportTextWorkflow, w.Name, w.Description)
		}
	}
	for _, s := range a.c.addOns.AccountData {
		for _, t := range a.sections[s.Name].Texts {
			add(entity.AccountImportTextKind(t.Label), t.Title, t.Text)
		}
	}
	return out
}

// tooManyNames refuses texts whose titles are more than a check answers: only
// the texts are read apart.
func tooManyNames(texts []entity.AccountImportText) error {
	size := 0
	for _, t := range texts {
		size += entity.ShownSize(t.Title)
	}
	if size > entity.AccountImportMaxNames {
		return &entity.AccountImportRefused{Problems: []string{fmt.Sprintf("it names more texts for your agents than you can be shown: their names alone are more than %d MB", entity.AccountImportMaxNames>>20)}}
	}
	return nil
}
