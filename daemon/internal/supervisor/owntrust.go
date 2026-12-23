// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import "path/filepath"

// The registry's ids of the agents that trust by folder and cannot ask over ACP.
const (
	agentCursor = "cursor"
	agentGemini = "gemini"
)

// trustOwnFolder trusts dir in the agent being started when dir is a folder
// AgentRQ gave the workspace, which nobody has had a chance to trust. Any
// other folder is the person's to trust. Best effort, like [passOnTrust].
func (s *Supervisor) trustOwnFolder(sess *Session, dir, agent string) {
	home, err := s.home()
	if err != nil || !isOwnFolder(home, dir) {
		return
	}
	name, trusted := "", false
	switch agent {
	case agentCursor:
		name = "Cursor"
		trusted, err = grantCursorTrust(gitEnv(), home, realPath(dir))
	case agentGemini:
		name = "Gemini"
		trusted, err = grantGeminiTrust(gitEnv(), home, realPath(dir))
	}
	if trusted {
		sess.addNotice("trusted " + dir + " in " + name + ", as AgentRQ made it for the workspace.")
	}
	if err != nil {
		sess.addNotice("could not trust " + dir + " in " + name + ": " + err.Error())
	}
}

// isOwnFolder reports whether dir is ~/.agentrq/<workspace id>. By its real
// path: a link there leads to a folder somebody else made.
func isOwnFolder(home, dir string) bool {
	dir = realPath(dir)
	return filepath.Dir(dir) == realPath(filepath.Join(home, ".agentrq")) &&
		workspaceID.MatchString(filepath.Base(dir))
}

func grantCursorTrust(env []string, home, dir string) (bool, error) {
	if err := refuseDotDot(dir); err != nil {
		return false, err
	}
	projects := cursorProjects(env, home)
	if cursorTrusts(projects, realPath(home), dir) {
		return false, nil
	}
	// What Cursor writes itself when it is started with --trust.
	if err := writeCursorMarker(projects, dir, map[string]string{"trustMethod": "cli-flag"}); err != nil {
		return false, err
	}
	return true, nil
}

func grantGeminiTrust(env []string, home, dir string) (bool, error) {
	path := geminiList(env, home)
	trustMu.Lock()
	defer trustMu.Unlock()
	rules, err := readGeminiRules(path)
	if err != nil {
		return false, err
	}
	return addGeminiRule(path, rules, dir)
}
