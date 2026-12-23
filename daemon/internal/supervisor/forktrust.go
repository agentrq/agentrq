// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Gemini's trust levels, as its trustedFolders.json spells them.
const (
	geminiTrustFolder = "TRUST_FOLDER"
	geminiTrustParent = "TRUST_PARENT"
)

// cursorTrustMarker is the file Cursor keeps in its own folder for a project
// the person trusted.
const cursorTrustMarker = ".workspace-trusted"

// trustMu keeps two forks starting at once from losing each other's entry in
// Gemini's one file.
var trustMu sync.Mutex

// passOnTrust is [inheritTrust] for a launch. Best effort: an agent that needs
// no trust starts without it, so a failure is a notice.
func (s *Supervisor) passOnTrust(sess *Session, fork *wire.ForkSpec, forks string) {
	// Said no more than a parent nobody trusted is.
	if !madeFrom(forks, fork.ID, fork.From) {
		return
	}
	home, err := s.home()
	var agents []string
	if err == nil {
		agents, err = inheritTrust(gitEnv(), home, fork.From, sess.Dir, filepath.Join(forks, fork.ID))
	}
	if len(agents) > 0 {
		sess.addNotice("trusted this fork's folder in " + strings.Join(agents, " and ") + ", as the parent's folder is.")
	}
	if err != nil {
		sess.addNotice("could not pass the parent folder's trust on to this fork's: " + err.Error())
	}
}

// inheritTrust gives a fork's folder the trust its parent's already has, and
// names the agents it did so for. An agent that trusts by path has never seen
// the fork's, and over ACP it cannot ask: Cursor refuses every session, and
// Gemini connects to no MCP server, so it has no workspace tools.
//
// Only ever passed on, never granted: a parent nobody trusted leaves the fork
// as it is. It is written to each agent's own record rather than passed in its
// environment, because a session restored after a restart is no longer known
// to be a fork's.
//
// from is the parent's folder, dir the one the fork's agent starts in and top
// the fork's whole folder, which dir is inside when from is a subfolder of its
// repository.
func inheritTrust(env []string, home, from, dir, top string) (agents []string, err error) {
	// Both agents look a folder up by its real path.
	from, dir, top = realPath(from), realPath(dir), realPath(top)
	// The launch refused ".." as it was sent; a link can still lead to one.
	if strings.Contains(from, "..") || strings.Contains(dir, "..") {
		return nil, fmt.Errorf("%w: from=%q dir=%q contains \"..\"", ErrBadFork, from, dir)
	}
	cursor, cursorErr := inheritCursorTrust(env, home, from, dir, top)
	if cursor {
		agents = append(agents, "Cursor")
	}
	gemini, geminiErr := inheritGeminiTrust(env, home, from, dir)
	if gemini {
		agents = append(agents, "Gemini")
	}
	return agents, errors.Join(cursorErr, geminiErr)
}

// inheritCursorTrust writes the marker Cursor itself writes for a worktree it
// makes of a trusted folder. Every folder from dir up to top is looked at,
// since Cursor also wants the one holding the project's .cursor trusted.
func inheritCursorTrust(env []string, home, from, dir, top string) (bool, error) {
	projects := cursorProjects(env, home)
	home = realPath(home)

	wrote := false
	for ; within(top, dir); from, dir = filepath.Dir(from), filepath.Dir(dir) {
		if cursorTrusts(projects, home, from) && !cursorTrusts(projects, home, dir) {
			if err := writeCursorMarker(projects, dir, map[string]string{
				"trustMethod":         "inherited",
				"sourceWorkspacePath": from,
			}); err != nil {
				return wrote, err
			}
			wrote = true
		}
	}
	return wrote, nil
}

// cursorProjects is the folder Cursor keeps its projects' records in.
func cursorProjects(env []string, home string) string {
	data := strings.TrimSpace(envValue(env, "CURSOR_DATA_DIR"))
	if data == "" {
		data = filepath.Join(home, ".cursor")
	}
	return filepath.Join(data, "projects")
}

// writeCursorMarker trusts dir in Cursor, how saying in Cursor's own words
// where the trust came from.
func writeCursorMarker(projects, dir string, how map[string]string) error {
	marker := cursorMarker(projects, dir)
	how["trustedAt"] = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	how["workspacePath"] = dir
	body, _ := json.MarshalIndent(how, "", "  ") // strings: cannot fail
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		return fmt.Errorf("supervisor: cursor trust: %w", err)
	}
	return writePrivate(filepath.Dir(marker), marker, ".workspace-trusted-*", body)
}

// cursorTrusts is Cursor's own rule: the folder was trusted, or one above it
// that is neither the home folder, nor above that, nor near the root.
func cursorTrusts(projects, home, dir string) bool {
	if isFile(cursorMarker(projects, dir)) {
		return true
	}
	for up := filepath.Dir(dir); up != filepath.Dir(up); up = filepath.Dir(up) {
		depth := len(strings.FieldsFunc(up, func(r rune) bool { return r == filepath.Separator }))
		if depth >= 3 && !within(up, home) && isFile(cursorMarker(projects, up)) {
			return true
		}
	}
	return false
}

var notAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// cursorMarker is where Cursor keeps dir's trust.
func cursorMarker(projects, dir string) string {
	slug := strings.Trim(notAlphanumeric.ReplaceAllString(dir, "-"), "-")
	return filepath.Join(projects, slug, cursorTrustMarker)
}

// inheritGeminiTrust adds dir to Gemini's list of trusted folders when from is
// trusted there. A rule that already covers dir is the person's, either way.
func inheritGeminiTrust(env []string, home, from, dir string) (bool, error) {
	path := geminiList(env, home)

	trustMu.Lock()
	defer trustMu.Unlock()
	rules, err := readGeminiRules(path)
	if err != nil {
		return false, err
	}
	if level := geminiRule(rules, from); level != geminiTrustFolder && level != geminiTrustParent {
		return false, nil
	}
	return addGeminiRule(path, rules, dir)
}

// geminiList is the file Gemini keeps its trusted folders in.
func geminiList(env []string, home string) string {
	path := envValue(env, "GEMINI_CLI_TRUSTED_FOLDERS_PATH")
	if path == "" {
		if custom := envValue(env, "GEMINI_CLI_HOME"); custom != "" {
			home = custom
		}
		path = filepath.Join(home, ".gemini", "trustedFolders.json")
	}
	// A link to a dotfiles folder stays one.
	return realPath(path)
}

// readGeminiRules reads Gemini's list, empty when there is none yet.
func readGeminiRules(path string) (map[string]string, error) {
	rules := map[string]string{}
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return rules, nil
	}
	if err != nil {
		return nil, fmt.Errorf("supervisor: gemini trust: %w", err)
	}
	// One with comments in it is refused here rather than written without them.
	if err := json.Unmarshal(body, &rules); err != nil {
		return nil, fmt.Errorf("supervisor: gemini trust: %s: %w", path, err)
	}
	if rules == nil { // the file says null
		rules = map[string]string{}
	}
	return rules, nil
}

// addGeminiRule trusts dir in Gemini's list, unless a rule already covers it.
func addGeminiRule(path string, rules map[string]string, dir string) (bool, error) {
	if geminiRule(rules, dir) != "" {
		return false, nil
	}
	rules[dir] = geminiTrustFolder
	body, _ := json.MarshalIndent(rules, "", "  ") // strings: cannot fail
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("supervisor: gemini trust: %w", err)
	}
	if err := writePrivate(filepath.Dir(path), path, ".trustedFolders-*.json", body); err != nil {
		return false, err
	}
	return true, nil
}

// geminiRule is the level of the longest rule that covers dir, "" for none.
func geminiRule(rules map[string]string, dir string) string {
	longest, level := -1, ""
	for path, l := range rules {
		covers := path
		if l == geminiTrustParent {
			covers = filepath.Dir(path)
		}
		if len(path) > longest && within(realPath(covers), dir) {
			longest, level = len(path), l
		}
	}
	return level
}

// within reports whether dir is parent or inside it, as the agents compare
// paths: by text, ignoring case where the filesystem usually does.
func within(parent, dir string) bool {
	rel, err := filepath.Rel(foldPath(runtime.GOOS, parent), foldPath(runtime.GOOS, dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func foldPath(goos, path string) string {
	if goos == "darwin" || goos == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// realPath is path with its links resolved, or as it is when it cannot be.
func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// envValue is what name is set to in env, the last one winning as it does for
// the process given it.
func envValue(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			value = v
		}
	}
	return value
}
