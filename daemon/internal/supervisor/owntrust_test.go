// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const ownID = "0o6SE0Q3K9e"

// gatewayLaunch starts agent through the gateway in dir.
func gatewayLaunch(t *testing.T, s *Supervisor, id uint64, dir, agent string) *Session {
	t.Helper()
	req := claudeRequest(t, id)
	req.Kind, req.Dir = KindACPGateway, dir
	req.Params = Params{Agent: agent, ServerName: req.Params.ServerName}
	sess, err := s.Start(t.Context(), "work", req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return sess
}

func ownTrustSupervisor(t *testing.T) *Supervisor {
	t.Helper()
	s := New((&recordingStarter{}).start, 0, 0)
	s.Home = trustHome(t)
	return s
}

func TestAWorkspacesOwnFolderIsTrustedInCursor(t *testing.T) {
	s := ownTrustSupervisor(t)
	sess := gatewayLaunch(t, s, 1, "~/.agentrq/"+ownID, "cursor")
	dir := filepath.Join(s.Home, ".agentrq", ownID)
	if noticeWith(sess, "trusted "+dir+" in Cursor") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	projects := filepath.Join(s.Home, ".cursor", "projects")
	var marker map[string]string
	if err := json.Unmarshal([]byte(readFile(t, cursorMarker(projects, dir))), &marker); err != nil {
		t.Fatal(err)
	}
	if marker["workspacePath"] != dir || marker["trustMethod"] != "cli-flag" || marker["trustedAt"] == "" {
		t.Errorf("marker = %v", marker)
	}
	if isFile(cursorMarker(projects, filepath.Dir(dir))) {
		t.Error("every workspace was trusted, not this one")
	}
	if _, err := os.Stat(filepath.Join(s.Home, ".gemini")); err == nil {
		t.Error("made a Gemini folder for a Cursor launch")
	}

	// A folder that is already there, and trusted, has nothing left to do.
	if sess := gatewayLaunch(t, s, 2, dir, "cursor"); noticeWith(sess, "trust") != "" {
		t.Errorf("again: %q", sess.Notices())
	}
}

func TestAWorkspacesOwnFolderIsTrustedInGemini(t *testing.T) {
	s := ownTrustSupervisor(t)
	dir := filepath.Join(s.Home, ".agentrq", ownID)
	sess := gatewayLaunch(t, s, 1, dir, "gemini")
	if noticeWith(sess, "trusted "+dir+" in Gemini") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	list := filepath.Join(s.Home, ".gemini", "trustedFolders.json")
	if rules := geminiRules(t, list); len(rules) != 1 || rules[dir] != geminiTrustFolder {
		t.Errorf("rules = %v", rules)
	}
	if _, err := os.Stat(filepath.Join(s.Home, ".cursor")); err == nil {
		t.Error("made a Cursor folder for a Gemini launch")
	}

	// The person's own rule stays.
	trustInGemini(t, s.Home, map[string]string{dir: "DO_NOT_TRUST"})
	if sess := gatewayLaunch(t, s, 2, dir, "gemini"); noticeWith(sess, "trust") != "" {
		t.Errorf("a refused folder: %q", sess.Notices())
	}
	if rules := geminiRules(t, list); rules[dir] != "DO_NOT_TRUST" {
		t.Errorf("rules = %v", rules)
	}

	// A list holding only null is an empty one.
	writeFile(t, list, "null")
	if sess := gatewayLaunch(t, s, 3, dir, "gemini"); noticeWith(sess, "in Gemini") == "" {
		t.Errorf("a null list: %q", sess.Notices())
	}
}

func TestAFolderAPersonChoseIsNotTrusted(t *testing.T) {
	s := ownTrustSupervisor(t)
	root := filepath.Join(s.Home, ".agentrq")
	dirs := []string{
		filepath.Join(s.Home, "code", "app"),
		filepath.Join(s.Home, "code", ownID),
		root,
		filepath.Join(root, "forks"),
		filepath.Join(root, "forks", ownID),
		filepath.Join(root, ownID, "repo"),
	}
	if runtime.GOOS != "windows" {
		mkdirs(t, dirs...)
		link := filepath.Join(root, "0nAbCdEfGhI")
		if err := os.Symlink(dirs[0], link); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, link)
	}
	id := uint64(0)
	for _, dir := range dirs {
		for _, agent := range []string{"cursor", "gemini"} {
			id++
			if sess := gatewayLaunch(t, s, id, dir, agent); noticeWith(sess, "trust") != "" {
				t.Errorf("%s in %s: %q", agent, dir, sess.Notices())
			}
		}
	}
	for _, made := range []string{".cursor", ".gemini"} {
		if _, err := os.Stat(filepath.Join(s.Home, made)); err == nil {
			t.Errorf("%s was written", made)
		}
	}
}

func TestOtherAgentsGetNoTrust(t *testing.T) {
	s := ownTrustSupervisor(t)
	dir := filepath.Join(s.Home, ".agentrq", ownID)
	if sess := gatewayLaunch(t, s, 1, dir, "codex-acp"); noticeWith(sess, "trust") != "" {
		t.Errorf("notices = %q", sess.Notices())
	}
}

// The parent may never have been started, so its folder is trusted first.
func TestAForkOfAnOwnFolderIsTrusted(t *testing.T) {
	s := ownTrustSupervisor(t)
	from := filepath.Join(s.Home, ".agentrq", ownID)
	mkdirs(t, from)
	sess, err := s.Start(t.Context(), "work", gatewayFork(t, 1, from))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if noticeWith(sess, "trusted this fork's folder in Cursor") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	if !isFile(cursorMarker(filepath.Join(s.Home, ".cursor", "projects"), sess.Dir)) {
		t.Error("the fork's folder is not trusted")
	}
}

func TestAnAgentStartsWhenItsFolderCannotBeTrusted(t *testing.T) {
	s := ownTrustSupervisor(t)
	dir := filepath.Join(s.Home, ".agentrq", ownID)
	// A file where each agent keeps its own folder.
	writeFile(t, filepath.Join(s.Home, ".cursor"), "")
	if sess := gatewayLaunch(t, s, 1, dir, "cursor"); noticeWith(sess, "could not trust "+dir+" in Cursor") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}
	list := trustInGemini(t, s.Home, nil)
	writeFile(t, list, "// mine\n{}")
	if sess := gatewayLaunch(t, s, 2, dir, "gemini"); noticeWith(sess, "could not trust "+dir+" in Gemini") == "" {
		t.Errorf("notices = %q", sess.Notices())
	}

	// No place to make the list in.
	t.Setenv("GEMINI_CLI_TRUSTED_FOLDERS_PATH", filepath.Join(s.Home, ".cursor", "sub", "list.json"))
	if _, err := addGeminiRule(geminiList(gitEnv(), s.Home), map[string]string{}, dir); err == nil {
		t.Error("a list under a file: no error")
	}
}

func TestADotDotPathIsNotTrusted(t *testing.T) {
	home := trustHome(t)
	if trusted, err := grantCursorTrust(nil, home, dotDotDir(t)); trusted || !errors.Is(err, ErrBadParameter) {
		t.Errorf("grantCursorTrust = %v, %v", trusted, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor")); err == nil {
		t.Error("a record was written")
	}
}
