// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

// SkillRules are the checks the server makes on a skill an account keeps,
// under its skills.* settings: what it and its files may be called, how
// large and how many they may be, and what its SKILL.md must declare. Each
// refusal's text is for the person or agent that wrote the skill.
type SkillRules struct {
	// FileName is the one file every skill has, SKILL.md.
	FileName string
	// MaxFiles is how many files one skill may hold, FileName among them,
	// as skills.maxFiles sets it.
	MaxFiles func() int
	// CanonicalName is the one spelling a skill's name is kept under, or
	// why the name is not usable.
	CanonicalName func(name string) (string, error)
	// CleanPath is a file's path in a skill, unchanged, or why it is not
	// usable: refused rather than repaired.
	CleanPath func(path string) (string, error)
	// CheckContent refuses a file too large for its place in the skill, as
	// skills.maxFileSize sets SKILL.md's limit, or that is not text.
	CheckContent func(path string, content []byte) error
	// Parse reads and checks a SKILL.md's frontmatter; dirName is what the
	// skill is called when it names nothing.
	Parse func(content []byte, dirName string) (SkillFrontmatter, error)
	// WithName is a SKILL.md whose frontmatter names the skill name, all
	// else as it was.
	WithName func(content []byte, name string) ([]byte, error)
	// URI is how an agent names a file in a skill, skill://<name>/<path>,
	// and ParseURI reads one back as agents write it; a bare
	// skill://<name> has path "".
	URI      func(name, path string) string
	ParseURI func(raw string) (name, path string, err error)
}

// SkillFrontmatter is what a SKILL.md declares about its skill.
type SkillFrontmatter struct {
	Name        string
	Description string
}

// SkillImportRequest is an import of skills from a GitHub or GitLab link.
type SkillImportRequest struct {
	URL string
	// Skills, when not empty, are the directories of the skills wanted,
	// as Candidates name them.
	Skills []string
	// List offers the skills to choose from, as Candidates, and reads them
	// no further.
	List bool
}

// SkillImport is what an import found, each skill already held to the
// server's SkillRules, nothing of it stored.
type SkillImport struct {
	// Host is "github" or "gitlab".
	Host       string
	Repo       string
	Ref        string
	Commit     string
	Skills     []ImportedSkill
	Skipped    []SkillImportSkip
	Candidates []SkillImportCandidate
	// TooLarge says the repository cannot be imported whole: an import of
	// it must name its skills.
	TooLarge bool
}

// ImportedSkill is a skill an import found, with its files' paths relative
// to Dir, its directory in the repository.
type ImportedSkill struct {
	Name        string
	Description string
	Dir         string
	Files       []SkillFile
}

// SkillFile is a file of a skill.
type SkillFile struct {
	Path    string
	Content []byte
}

// SkillImportSkip is something an import left out, and why.
type SkillImportSkip struct {
	Name   string
	Path   string
	Reason string
}

// SkillImportCandidate is a skill a repository offers, found before its
// files are read; Reason says why it cannot be imported, when that is
// already known.
type SkillImportCandidate struct {
	Name       string
	Path       string
	SkillBytes int64
	Reason     string
}
