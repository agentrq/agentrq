// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"
	"regexp"
	"slices"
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

// renames are the memories and skills of a merged workspace that got another
// name, as what it says of them is to have it too.
type renames struct{ memories, skills map[string]string }

// renamable is a link to a memory, its name with or without the ending, or a
// skill by its link or as /name.
var renamable = regexp.MustCompile(`memory://[A-Za-z0-9-]+(\.md)?|skill://[A-Za-z0-9-]+|/[a-z0-9-]+`)

// in is text with the new names.
func (r renames) in(text string) string {
	var b strings.Builder
	done := 0
	for _, at := range renamable.FindAllStringIndex(text, -1) {
		found, to := text[at[0]:at[1]], ""
		if name, ok := strings.CutPrefix(found, "memory://"); ok {
			if to = r.memories[strings.ToLower(strings.TrimSuffix(name, ".md"))+".md"]; to != "" {
				to = "memory://" + to
			}
		} else if name, ok := strings.CutPrefix(found, "skill://"); ok {
			if to = r.skills[strings.ToLower(name)]; to != "" {
				to = "skill://" + to
			}
		} else if to = r.skills[found[1:]]; to != "" && aWord(text, at[0], at[1]) {
			to = "/" + to
		} else {
			to = ""
		}
		if to != "" {
			b.WriteString(text[done:at[0]] + to)
			done = at[1]
		}
	}
	return b.String() + text[done:]
}

// aWord is whether text[from:to] stands by itself, so is no part of a path.
func aWord(text string, from, to int) bool {
	after := strings.TrimLeft(text[to:], ".,;:!?)\"'`*")
	return (from == 0 || strings.ContainsRune(" \t\n(\"'`*", rune(text[from-1]))) && (after == "" || strings.ContainsRune(" \t\r\n", rune(after[0])))
}

// inTasks gives the new names to what the workspaces are still to do.
func (r renames) inTasks(tx *gorm.DB, workspaceIDs []int64) error {
	if len(r.memories)+len(r.skills) == 0 {
		return nil
	}
	for _, m := range []any{&model.Task{}, &model.EventTrigger{}, &model.WorkflowStep{}} {
		q := tx.Model(freshModel(m)).Select("id", "title", "body").Where("workspace_id IN ? AND (title LIKE ? OR body LIKE ?)", workspaceIDs, "%/%", "%/%")
		if _, ok := m.(*model.Task); ok {
			q = q.Where("status NOT IN ?", finishedStatuses)
		}
		var rows []struct {
			ID          int64
			Title, Body string
		}
		if err := q.FindInBatches(&rows, 256, func(_ *gorm.DB, _ int) error {
			for _, row := range rows {
				set := map[string]any{}
				if title := r.in(row.Title); title != row.Title {
					set["title"] = column.Fit(title, 255)
				}
				if body := r.in(row.Body); body != row.Body {
					set["body"] = body
				}
				if len(set) > 0 {
					if err := tx.Model(freshModel(m)).Where("id = ?", row.ID).UpdateColumns(set).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error; err != nil {
			return inTable(tx, m, err)
		}
	}
	return nil
}

// mergeMemories gives w the memories of other, each under its name or, where w
// has one of that name, under one that says it was merged, and saves what the
// settings of other said, adding to names what each is called now. memory.md then has both indexes, or a link to the
// second where both are too long for one. A fork's memories are its parent's.
func mergeMemories(tx *gorm.DB, w, other model.Workspace, names renames, nextID func() int64, now time.Time) ([]model.MergedName, error) {
	content := w.ContentID()
	var mine, theirs []model.Memory
	if err := tx.Where("workspace_id = ?", content).Find(&mine).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("workspace_id = ?", other.ID).Order("name").Find(&theirs).Error; err != nil {
		return nil, err
	}
	used, held := map[string]bool{}, map[string]bool{}
	index := model.Memory{UserID: w.UserID, WorkspaceID: content, Name: memoryIndex}
	for _, m := range mine {
		used[m.Name], held[m.Name] = true, true
		if m.Name == memoryIndex {
			index = m
		}
	}
	for _, m := range theirs {
		used[m.Name] = true
	}
	free := func(name string) string {
		to := name
		for n := 1; used[to]; n++ {
			suffix := "-merged.md"
			if n > 1 {
				suffix = fmt.Sprintf("-merged-%d.md", n)
			}
			to = strings.TrimRight(column.Fit(strings.TrimSuffix(name, ".md"), 32-len(suffix)), "-") + suffix
		}
		used[to] = true
		return to
	}
	renamed := names.memories
	for _, m := range theirs {
		// The index is joined to w's if it can be: a link to it is one to both.
		if held[m.Name] && m.Name != memoryIndex {
			renamed[m.Name] = free(m.Name)
		}
	}
	out, add := []model.MergedName{}, ""
	for _, m := range theirs {
		if m.Name != memoryIndex || !held[memoryIndex] {
			continue
		}
		heading := "\n\n## From the workspace merged into this one\n\n"
		if text := names.in(m.Content); len(index.Content)+len(heading)+len(text) <= indexMaxBytes {
			add = heading + text
			continue
		}
		renamed[memoryIndex] = free(memoryIndex)
		add = "\n\n- [Index of the workspace merged into this one](memory://" + renamed[memoryIndex] + ")\n"
	}
	for _, m := range theirs {
		to, text := m.Name, names.in(m.Content)
		if renamed[to] != "" {
			to = renamed[to]
		}
		out = append(out, model.MergedName{From: m.Name, To: to})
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
	if text := settingsLost(w, other, names, now); text != "" {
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
func settingsLost(w, other model.Workspace, names renames, now time.Time) string {
	var b strings.Builder
	part := func(title, text, mine string) {
		if strings.TrimSpace(text) != "" && text != mine {
			fmt.Fprintf(&b, "\n## %s\n\n%s\n", title, names.in(text))
		}
	}
	part("Description", other.Description, w.Description)
	if other.ForkOfID == 0 {
		part("Self-learning note", other.SelfLearningLoopNote, w.SelfLearningLoopNote)
	}
	part("Folder on its machine", other.WorkingDirectory, w.WorkingDirectory)
	var skills []string
	for from, to := range names.skills {
		skills = append(skills, "- "+from+" is "+to+" here\n")
	}
	slices.Sort(skills)
	part("Skills that got another name", strings.Join(skills, ""), "")
	if b.Len() == 0 {
		return ""
	}
	return column.Fit(fmt.Sprintf("# Settings of a merged workspace\n\nThe workspace %s (%s) was merged into this one on %s. This one kept its own settings; these were the other's.\n%s",
		other.Name, monoflake.ID(other.ID).String(), now.Format(time.DateOnly), b.String()), model.MaxMemoryContentBytes/4)
}
