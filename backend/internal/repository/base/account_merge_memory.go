// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/column"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	// memoryIndex is the memory every agent reads first.
	memoryIndex = "memory.md"
	// indexMaxBytes is what an index may have for a save of it not to be
	// refused: the limit a server starts with.
	indexMaxBytes = 16 << 10
)

// memoryLink is a link to another memory, its name with or without the ending.
var memoryLink = regexp.MustCompile(`memory://([A-Za-z0-9-]+)(\.md)?`)

// mergeMemories gives w the memories of other, each under its name or, where w
// has one of that name, under one that says it was merged, and saves what the
// settings of other said. memory.md then has both indexes, or a link to the
// second where both are too long for one. A fork's memories are its parent's.
func mergeMemories(tx *gorm.DB, w, other model.Workspace, nextID func() int64, now time.Time) ([]model.MergedMemory, error) {
	content := w.ContentID()
	var mine, theirs []model.Memory
	if err := tx.Where("workspace_id = ?", content).Find(&mine).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", other.ID).Order("name").Find(&theirs).Error; err != nil {
		return nil, err
	}
	names, held := map[string]bool{}, map[string]bool{}
	index := model.Memory{UserID: w.UserID, WorkspaceID: content, Name: memoryIndex}
	for _, m := range mine {
		names[m.Name], held[m.Name] = true, true
		if m.Name == memoryIndex {
			index = m
		}
	}
	for _, m := range theirs {
		names[m.Name] = true
	}
	free := func(name string) string {
		to := name
		for n := 1; names[to]; n++ {
			suffix := "-merged.md"
			if n > 1 {
				suffix = fmt.Sprintf("-merged-%d.md", n)
			}
			to = strings.TrimRight(column.Fit(strings.TrimSuffix(name, ".md"), 32-len(suffix)), "-") + suffix
		}
		names[to] = true
		return to
	}
	renamed := map[string]string{}
	for _, m := range theirs {
		// The index is joined to w's if it can be: a link to it is one to both.
		if held[m.Name] && m.Name != memoryIndex {
			renamed[m.Name] = free(m.Name)
		}
	}
	relink := func(text string) string {
		return memoryLink.ReplaceAllStringFunc(text, func(link string) string {
			if to := renamed[strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(link, "memory://"), ".md"))+".md"]; to != "" {
				return "memory://" + to
			}
			return link
		})
	}
	out, add := []model.MergedMemory{}, ""
	for _, m := range theirs {
		if m.Name != memoryIndex || !held[memoryIndex] {
			continue
		}
		heading := "\n\n## From the workspace merged into this one\n\n"
		if text := relink(m.Content); len(index.Content)+len(heading)+len(text) <= indexMaxBytes {
			add = heading + text
			continue
		}
		renamed[memoryIndex] = free(memoryIndex)
		add = "\n\n- [Index of the workspace merged into this one](memory://" + renamed[memoryIndex] + ")\n"
	}
	for _, m := range theirs {
		to, text := m.Name, relink(m.Content)
		if renamed[to] != "" {
			to = renamed[to]
		}
		out = append(out, model.MergedMemory{From: m.Name, To: to})
		if to == memoryIndex && held[memoryIndex] {
			if err := tx.Where("id = ?", m.ID).Delete(&model.Memory{}).Error; err != nil {
				return nil, err
			}
			continue
		}
		set := map[string]any{"workspace_id": content, "name": to}
		if text != m.Content {
			set["content"], set["version"] = text, gorm.Expr("version + 1")
		}
		if to == memoryIndex {
			index = m
			index.WorkspaceID, index.Content = content, text
			if text != m.Content {
				index.Version++
			}
		}
		if err := tx.Model(&model.Memory{}).Where("id = ?", m.ID).UpdateColumns(set).Error; err != nil {
			return nil, err
		}
	}
	if text := settingsLost(w, other, now); text != "" {
		name := free("settings-merged.md")
		if err := tx.Create(&model.Memory{ID: nextID(), CreatedAt: now, UpdatedAt: now, UserID: w.UserID, WorkspaceID: content, Name: name, Content: text, Version: 1}).Error; err != nil {
			return nil, err
		}
		add += "\n- [Settings of the workspace merged into this one](memory://" + name + ")\n"
	}
	if add == "" {
		return out, nil
	}
	index.Content = strings.TrimLeft(index.Content+add, "\n")
	index.UpdatedAt = now
	if index.ID == 0 {
		index.ID, index.CreatedAt = nextID(), now
	}
	_, err := saveMemory(tx, index)
	return out, err
}

// settingsLost is what the settings of other said that those of w do not, "" for
// nothing. A fork's note is its parent's.
func settingsLost(w, other model.Workspace, now time.Time) string {
	var b strings.Builder
	part := func(title, text, mine string) {
		if strings.TrimSpace(text) != "" && text != mine {
			fmt.Fprintf(&b, "\n## %s\n\n%s\n", title, text)
		}
	}
	part("Description", other.Description, w.Description)
	if other.ForkOfID == 0 {
		part("Self-learning note", other.SelfLearningLoopNote, w.SelfLearningLoopNote)
	}
	part("Folder on its machine", other.WorkingDirectory, w.WorkingDirectory)
	if b.Len() == 0 {
		return ""
	}
	return column.Fit(fmt.Sprintf("# Settings of a merged workspace\n\nThe workspace %s (%s) was merged into this one on %s. This one kept its own settings; these were the other's.\n%s",
		other.Name, monoflake.ID(other.ID).String(), now.Format(time.DateOnly), b.String()), model.MaxMemoryContentBytes/4)
}
