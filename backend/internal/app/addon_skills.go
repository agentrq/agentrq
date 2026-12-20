// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

// addOnSkillRules are the skill rules an account's skill is held to, for an
// add-on: the skill package's own checks, read at each call so the limits
// are those skills.* set at start.
func addOnSkillRules() addon.SkillRules {
	return addon.SkillRules{
		FileName:      skill.FileName,
		MaxFiles:      func() int { return skill.MaxFiles },
		CanonicalName: skill.CanonicalName,
		CleanPath:     skill.CleanPath,
		CheckContent:  skill.CheckContent,
		Parse: func(content []byte, dirName string) (addon.SkillFrontmatter, error) {
			fm, err := skill.ParseSkillFile(content, dirName)
			return addon.SkillFrontmatter{Name: fm.Name, Description: fm.Description}, err
		},
		WithName: skill.WithName,
		URI:      skill.URI,
		ParseURI: skill.ParseURI,
	}
}
