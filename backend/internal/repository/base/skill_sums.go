// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"sort"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// SkillFileSums is a skill's files by path and content, in one string: two
// skills are the same when theirs are equal. An add-on that keeps copies of
// its skills as account skills compares them by these sums.
func SkillFileSums(files []model.SkillFile) string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = f.Path + "\x00" + f.SHA256
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// OwnSkillSums is an account skill's SkillFileSums, told apart from a name
// the account does not have; a link to a teammate's skill has no files, and
// so is never the same as an add-on's skill.
func OwnSkillSums(s model.Skill, files []model.SkillFile) string {
	if s.LinkedSkillID != 0 {
		return "link"
	}
	return "+" + SkillFileSums(files)
}
