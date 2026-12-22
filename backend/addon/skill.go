// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"

	"gorm.io/gorm"
)

// SkillRules are the checks the server makes on a skill an account keeps,
// under its skills.* settings: what it and its files may be called, how
// large and how many they may be, and what its SKILL.md must declare. Each
// refusal's text is for the person or agent that wrote the skill.
type SkillRules struct {
	// FileName is the one file every skill has, SKILL.md.
	FileName string
	// MaxNameLength is the longest name a skill may have, in characters.
	MaxNameLength int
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

// WorkspaceSkills are skills a workspace's agent reaches besides the
// account's own, as a team workspace's skills are its members' workspaces',
// through the workspace's skills tool. Each sits in a group, such as a team
// workspace, that names where it is. Of an account skill and one of these
// with one name, the account's wins. userID is the workspace owner's id, as
// the server's REST API names it.
type WorkspaceSkills struct {
	// Search is the skills the workspace's agent sees, those the workspace
	// is on for, whose name or description contains q, ignoring case; an
	// empty q is every one.
	Search func(ctx context.Context, userID string, workspaceID int64, q string) ([]GroupSkill, error)
	// Find is the skill of that name the workspace reaches, on for it or
	// not, with its files' paths; ErrNotFound when there is none.
	Find func(ctx context.Context, userID string, workspaceID int64, name string) (GroupSkill, error)
	// LoadFile is a file of a skill the workspace is on for, and its
	// version; ErrNotFound when there is none.
	LoadFile func(ctx context.Context, userID string, workspaceID int64, name, path string) (content string, version int64, err error)
	// SaveFile writes a file of a skill in groupID on version, the one the
	// agent read; nil names none. It answers the file's new version.
	SaveFile func(ctx context.Context, userID string, workspaceID, groupID int64, name, path, content string, version *int64) (int64, error)
	// DeleteFile deletes a file of a skill the workspace is on for;
	// ErrNotFound when there is none.
	DeleteFile func(ctx context.Context, userID string, workspaceID int64, name, path string) error
	// Delete takes a skill out of the workspace; gone says it was deleted
	// whole, no workspace being on for it any more.
	Delete func(ctx context.Context, userID string, workspaceID int64, name string) (gone bool, err error)
	// Home is the group a new skill goes to, from the save's SaveFields as
	// the agent sent them, by name; 0 keeps it the account's.
	Home func(ctx context.Context, userID string, workspaceID int64, name string, fields map[string]any) (groupID int64, group string, err error)
	// SaveFields are fields the skills tool's save takes besides its own,
	// for Home, after them in its help.
	SaveFields []SkillField
	// Texts are what the skills tool says of a skill in a group.
	Texts SkillTexts
}

// GroupSkill is a skill in a group a workspace reaches.
type GroupSkill struct {
	Name        string
	Description string
	GroupID     int64
	Group       string
	// On says the workspace is on for it, so its agent sees it.
	On    bool
	Files []string
}

// SkillField is a field of the skills tool's save, a boolean or a string,
// optional, with the help it shows.
type SkillField struct {
	Name        string
	Bool        bool
	Description string
}

// SkillTexts are what the skills tool says of a skill in a group: Listed
// follows its name in a search; Loaded ends a file read, with its version;
// Saved answers a save; Left answers a delete, gone when the skill was
// deleted whole; Hidden refuses a skill the workspace is not on for. Save
// goes on from save's help saying a new skill belongs to the account and is
// turned on in this workspace, from the punctuation that ends that clause:
// ", except ... ." and any sentences after it. Version, when set, is the
// help of save's version field in place of the server's own.
type SkillTexts struct {
	Listed  func(group string) string
	Loaded  func(group string, version int64) string
	Saved   func(uri string, size int, group string, version int64) string
	Left    func(uri, group string, gone bool) string
	Hidden  func(name, group string) string
	Save    string
	Version string
}

// AccountSkills are an account's own skills, for an add-on that moves
// skills in and out of accounts, as Teams does on Give to team and when
// someone leaves. A write goes in two steps, as the server's own: the files
// first, outside any lock, with Write; then the rows, in the add-on's own
// transaction (one that runs AfterCommit work only once it commits), with
// Create, TurnOn or Delete. When the transaction fails, the add-on purges
// the files it wrote; after it commits, the files Delete answered.
type AccountSkills struct {
	// Get is userID's own skill of that name with its files; ErrNotFound
	// when the account has none.
	Get func(ctx context.Context, userID int64, name string) (AccountSkill, error)
	// Write writes the files of a new skill for userID, to Create.
	Write func(ctx context.Context, userID int64, s NewAccountSkill) (WrittenSkill, error)
	// Sums is what Get's Sums is for userID's skill of that name now, read
	// in tx; "" when the account has none.
	Sums func(tx *gorm.DB, userID int64, name string) (string, error)
	// FileSums is what Sums answers for an account skill of these files.
	FileSums func(files []SkillFile) string
	// Create creates a skill Write wrote; ErrSkillNameTaken when the
	// account has its name already.
	Create func(tx *gorm.DB, w WrittenSkill) error
	// TurnOn turns userID's skill on in one of their workspaces; on there
	// already, it stays.
	TurnOn func(tx *gorm.DB, userID, skillID, workspaceID int64) error
	// Delete deletes userID's own skill, and answers its files' keys, to
	// Purge once tx commits; ErrNotFound when it is not theirs.
	Delete func(tx *gorm.DB, userID, skillID int64) ([]string, error)
	// Purge deletes the files of keys, which nothing points at any more.
	Purge func(keys []string)
	// On is the names of userID's own skills on in their workspace
	// workspaceID, which its agent sees.
	On func(ctx context.Context, userID, workspaceID int64) (map[string]bool, error)
}

// ErrSkillNameTaken is what AccountSkills.Create answers for a skill whose
// name the account has already.
const ErrSkillNameTaken err = "the account has a skill of that name"

// AccountSkill is an account's own skill, with its files.
type AccountSkill struct {
	ID          int64
	Name        string
	Description string
	Source      SkillSource
	// Linked is a link to a teammate's skill, from before team workspaces
	// owned skills; it has no files of its own.
	Linked bool
	// Sums is its files by path and content in one string, as Sums reads
	// it: two skills are the same when theirs are equal.
	Sums  string
	Files []SkillFile
}

// SkillSource is where a skill was imported from; Type is "manual" for one
// written by hand.
type SkillSource struct {
	Type, Repo, Ref, Commit, Path string
	// LocallyModified says the skill changed after its import.
	LocallyModified bool
}

// NewAccountSkill is a skill to create in an account.
type NewAccountSkill struct {
	Name        string
	Description string
	Source      SkillSource
	Files       []SkillFile
}

// WrittenSkill is a new skill whose files Write wrote: its id, the keys of
// its files, to purge if it is never created, and the server's own record
// of it, which Create reads.
type WrittenSkill struct {
	ID   int64
	Keys []string
	Rows any
}
